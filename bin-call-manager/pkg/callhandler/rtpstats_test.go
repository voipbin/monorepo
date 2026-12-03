package callhandler

import (
	"context"
	"fmt"
	cerrors "monorepo/bin-common-handler/models/errors"
	"reflect"
	"testing"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	commonidentity "monorepo/bin-common-handler/models/identity"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/models/rtpstat"
	"monorepo/bin-call-manager/pkg/dbhandler"
)

func rtpStream(packets interface{}, extra map[string]interface{}) map[string]interface{} {
	// the shape of an RTPEngine NG query stream: "stats" holds packets, bytes and errors
	s := map[string]interface{}{"stats": map[string]interface{}{"packets": packets, "bytes": float64(160), "errors": float64(0)}}
	for k, v := range extra {
		s[k] = v
	}
	return s
}

func rtpTag(streams ...interface{}) map[string]interface{} {
	return map[string]interface{}{"medias": []interface{}{map[string]interface{}{"streams": streams}}}
}

func Test_extractRTPStats(t *testing.T) {
	tests := []struct {
		name    string
		res     map[string]interface{}
		fromTag string
		expect  *rtpstat.Stats
	}{
		{
			name: "stats on both sides",
			res: map[string]interface{}{"tags": map[string]interface{}{
				"ft": rtpTag(rtpStream(float64(20), nil)),
				"tt": rtpTag(rtpStream(float64(10), map[string]interface{}{"codec": "PCMU"})),
			}},
			fromTag: "ft",
			expect:  &rtpstat.Stats{Available: true, InboundPackets: 10, OutboundPackets: 20, Codec: "PCMU"},
		},
		{
			name: "RTCP streams are not summed",
			res: map[string]interface{}{"tags": map[string]interface{}{
				"ft": rtpTag(rtpStream(float64(20), nil), rtpStream(float64(5), map[string]interface{}{"flags": []interface{}{"RTCP"}})),
				"tt": rtpTag(rtpStream(float64(10), nil), rtpStream(float64(7), map[string]interface{}{"rtcp": true}), rtpStream(int64(3), nil)),
			}},
			fromTag: "ft",
			expect:  &rtpstat.Stats{Available: true, InboundPackets: 13, OutboundPackets: 20},
		},
		{
			name: "no statistics",
			res: map[string]interface{}{"tags": map[string]interface{}{
				"ft": rtpTag(map[string]interface{}{"codec": "PCMU"}),
				"tt": rtpTag(map[string]interface{}{"stats": "bad"}, rtpStream("x", nil)),
			}},
			fromTag: "ft",
			expect:  &rtpstat.Stats{},
		},
		{
			name: "the key statistics is not the counter key of RTPEngine",
			res: map[string]interface{}{"tags": map[string]interface{}{
				"ft": rtpTag(map[string]interface{}{"statistics": map[string]interface{}{"packets": float64(9)}}),
			}},
			fromTag: "ft",
			expect:  &rtpstat.Stats{},
		},
		{
			name:    "no tags",
			res:     map[string]interface{}{"result": "ok"},
			fromTag: "ft",
			expect:  &rtpstat.Stats{},
		},
		{
			name: "no from tag: the sides can not be told apart, no statistics",
			res: map[string]interface{}{"tags": map[string]interface{}{
				"tt": rtpTag(rtpStream(int(4), nil)),
			}},
			expect: &rtpstat.Stats{},
		},
		{
			name: "malformed shapes are skipped",
			res: map[string]interface{}{"tags": map[string]interface{}{
				"a": "string",
				"b": map[string]interface{}{"medias": "x"},
				"c": map[string]interface{}{"medias": []interface{}{"x", map[string]interface{}{"streams": "y"}, map[string]interface{}{"streams": []interface{}{"z"}}}},
				"d": map[string]interface{}{},
			}},
			fromTag: "ft",
			expect:  &rtpstat.Stats{},
		},
		{
			name:   "tags of a wrong type",
			res:    map[string]interface{}{"tags": []interface{}{}},
			expect: &rtpstat.Stats{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := extractRTPStats(tt.res, tt.fromTag)
			if !reflect.DeepEqual(res, tt.expect) {
				t.Errorf("Wrong match.\nexpect: %+v\ngot: %+v", tt.expect, res)
			}
		})
	}
}

func Test_RTPStats(t *testing.T) {
	callID := uuid.FromStringOrNil("5d1c8a3e-0000-4000-8000-0000000000d1")
	newCall := func(channelID string) *call.Call {
		return &call.Call{Identity: commonidentity.Identity{ID: callID}, ChannelID: channelID, Direction: call.DirectionOutgoing}
	}
	cn := &channel.Channel{
		SIPCallID: "sip-1",
		SIPData:   map[string]string{channel.SIPDataKeyRTPEngineAddress: "rtp-1", "from_tag": "ft"},
	}
	query := map[string]interface{}{"type": "ng", "command": "query", "call-id": "sip-1"}

	tests := []struct {
		name  string
		setup func(m *cov2bMocks)

		expect    *rtpstat.Stats
		expectErr bool
	}{
		{
			name: "call not found",
			setup: func(m *cov2bMocks) {
				m.db.EXPECT().CallGet(gomock.Any(), callID).Return(nil, dbhandler.ErrNotFound)
			},
			expectErr: true,
		},
		{
			name: "incoming call: from_tag is the provider side, no statistics",
			setup: func(m *cov2bMocks) {
				c := newCall("ch-1")
				c.Direction = call.DirectionIncoming
				m.db.EXPECT().CallGet(gomock.Any(), callID).Return(c, nil)
			},
			expect: &rtpstat.Stats{},
		},
		{
			name: "call without a channel",
			setup: func(m *cov2bMocks) {
				m.db.EXPECT().CallGet(gomock.Any(), callID).Return(newCall(""), nil)
			},
			expect: &rtpstat.Stats{},
		},
		{
			name: "channel gone",
			setup: func(m *cov2bMocks) {
				m.db.EXPECT().CallGet(gomock.Any(), callID).Return(newCall("ch-1"), nil)
				m.channel.EXPECT().Get(gomock.Any(), "ch-1").Return(nil, dbhandler.ErrNotFound)
			},
			expect: &rtpstat.Stats{},
		},
		{
			name: "channel gone, as the channel handler reports it",
			setup: func(m *cov2bMocks) {
				m.db.EXPECT().CallGet(gomock.Any(), callID).Return(newCall("ch-1"), nil)
				m.channel.EXPECT().Get(gomock.Any(), "ch-1").Return(nil, cerrors.NotFound("call-manager", "CHANNEL_NOT_FOUND", "The channel was not found."))
			},
			expect: &rtpstat.Stats{},
		},
		{
			name: "channel error",
			setup: func(m *cov2bMocks) {
				m.db.EXPECT().CallGet(gomock.Any(), callID).Return(newCall("ch-1"), nil)
				m.channel.EXPECT().Get(gomock.Any(), "ch-1").Return(nil, fmt.Errorf("db down"))
			},
			expectErr: true,
		},
		{
			name: "no rtpengine address",
			setup: func(m *cov2bMocks) {
				m.db.EXPECT().CallGet(gomock.Any(), callID).Return(newCall("ch-1"), nil)
				m.channel.EXPECT().Get(gomock.Any(), "ch-1").Return(&channel.Channel{SIPCallID: "sip-1"}, nil)
			},
			expect: &rtpstat.Stats{},
		},
		{
			name: "query error is not available",
			setup: func(m *cov2bMocks) {
				m.db.EXPECT().CallGet(gomock.Any(), callID).Return(newCall("ch-1"), nil)
				m.channel.EXPECT().Get(gomock.Any(), "ch-1").Return(cn, nil)
				m.req.EXPECT().RTPEngineV1CommandsSend(gomock.Any(), "rtp-1", query).Return(nil, fmt.Errorf("timeout"))
			},
			expect: &rtpstat.Stats{},
		},
		{
			name: "success",
			setup: func(m *cov2bMocks) {
				m.db.EXPECT().CallGet(gomock.Any(), callID).Return(newCall("ch-1"), nil)
				m.channel.EXPECT().Get(gomock.Any(), "ch-1").Return(cn, nil)
				m.req.EXPECT().RTPEngineV1CommandsSend(gomock.Any(), "rtp-1", query).Return(map[string]interface{}{
					"tags": map[string]interface{}{
						"ft": rtpTag(rtpStream(float64(8), nil)),
						"tt": rtpTag(rtpStream(float64(6), map[string]interface{}{"codec": "PCMA"})),
					},
				}, nil)
			},
			expect: &rtpstat.Stats{Available: true, InboundPackets: 6, OutboundPackets: 8, Codec: "PCMA"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, m := newCov2bHandler(t)
			tt.setup(m)

			res, err := h.RTPStats(context.Background(), callID)
			if (err != nil) != tt.expectErr {
				t.Fatalf("Wrong error. expect err: %v, got: %v", tt.expectErr, err)
			}
			if !reflect.DeepEqual(res, tt.expect) {
				t.Errorf("Wrong match.\nexpect: %+v\ngot: %+v", tt.expect, res)
			}
		})
	}
}
