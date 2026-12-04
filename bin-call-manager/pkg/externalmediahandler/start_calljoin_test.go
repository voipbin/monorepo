package externalmediahandler

import (
	"context"
	"fmt"
	"strings"
	"testing"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/ari"
	"monorepo/bin-call-manager/models/bridge"
	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/models/externalmedia"
	"monorepo/bin-call-manager/pkg/bridgehandler"
	"monorepo/bin-call-manager/pkg/channelhandler"
	"monorepo/bin-call-manager/pkg/dbhandler"
)

func Test_startReferenceTypeCallJoin_lookupErrors(t *testing.T) {
	callID := uuid.FromStringOrNil("a1000000-0000-11f0-8000-000000000001")
	progressing := func() *call.Call {
		return &call.Call{
			Identity:     commonidentity.Identity{ID: callID},
			Status:       call.StatusProgressing,
			BridgeID:     "bridge-1",
			ConfbridgeID: uuid.FromStringOrNil("a1000000-0000-11f0-8000-0000000000c1"),
		}
	}

	tests := []struct {
		name string

		call    *call.Call
		callErr error

		expectList bool
		joins      []*channel.Channel
		listErr    error

		expectErr string
	}{
		{name: "call get error", callErr: fmt.Errorf("boom"), expectErr: "could not get call info"},
		{
			name: "call not progressing",
			call: func() *call.Call { c := progressing(); c.Status = call.StatusRinging; return c }(),

			expectErr: "not progressing",
		},
		{
			name: "call has no bridge",
			call: func() *call.Call { c := progressing(); c.BridgeID = ""; return c }(),

			expectErr: "has no bridge",
		},
		{
			name: "call has no confbridge",
			call: func() *call.Call { c := progressing(); c.ConfbridgeID = uuid.Nil; return c }(),

			expectErr: "not in a confbridge",
		},
		{
			name: "list error",
			call: progressing(), expectList: true, listErr: fmt.Errorf("db down"),

			expectErr: "could not list the join channels",
		},
		{
			name: "zero join channels (also covers deleted ones, filtered by the query)",
			call: progressing(), expectList: true, joins: []*channel.Channel{},

			expectErr: "no join channel",
		},
		{
			name: "several join channels",
			call: progressing(), expectList: true,
			joins: []*channel.Channel{{ID: "j1"}, {ID: "j2"}},

			expectErr: "more than one join channel",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, m := newCovHandler(t)
			ctx := context.Background()

			m.req.EXPECT().CallV1CallGet(ctx, callID).Return(tt.call, tt.callErr)
			if tt.expectList {
				filters := map[channel.Field]any{
					channel.FieldType:     channel.TypeJoin,
					channel.FieldBridgeID: "bridge-1",
					channel.FieldDeleted:  false,
				}
				m.channel.EXPECT().List(ctx, uint64(2), "", filters).Return(tt.joins, tt.listErr)
			}
			// no bridge, snoop or external media call is expected: gomock fails on any other call.

			res, err := h.Start(ctx, uuid.FromStringOrNil("a1000000-0000-11f0-8000-0000000000e1"), externalmedia.ReferenceTypeCallJoin, callID, "INCOMING", "", "", "", "", "", externalmedia.DirectionNone, externalmedia.DirectionOut)
			if err == nil || !strings.Contains(err.Error(), tt.expectErr) {
				t.Fatalf("expected error containing %q, got: %v", tt.expectErr, err)
			}
			if res != nil {
				t.Errorf("expected nil result, got: %v", res)
			}
		})
	}
}

func Test_startReferenceTypeCallJoin_success(t *testing.T) {
	callID := uuid.FromStringOrNil("a1000000-0000-11f0-8000-000000000001")
	emID := uuid.FromStringOrNil("a1000000-0000-11f0-8000-0000000000e1")
	bridgeUUID := uuid.FromStringOrNil("a1000000-0000-11f0-8000-0000000000b1")
	snoopUUID := uuid.FromStringOrNil("a1000000-0000-11f0-8000-0000000000a1")
	extChUUID := uuid.FromStringOrNil("a1000000-0000-11f0-8000-0000000000d1")
	asteriskID := "42:01:0a:a4:00:05"

	h, m := newCovHandler(t)
	ctx := context.Background()

	c := &call.Call{
		Identity:     commonidentity.Identity{ID: callID},
		Status:       call.StatusProgressing,
		BridgeID:     "call-bridge-1",
		ConfbridgeID: uuid.FromStringOrNil("a1000000-0000-11f0-8000-0000000000c1"),
	}
	join := &channel.Channel{ID: "join-channel-1", AsteriskID: asteriskID, Type: channel.TypeJoin}

	m.req.EXPECT().CallV1CallGet(ctx, callID).Return(c, nil)
	m.channel.EXPECT().List(ctx, uint64(2), "", map[channel.Field]any{
		channel.FieldType:     channel.TypeJoin,
		channel.FieldBridgeID: "call-bridge-1",
		channel.FieldDeleted:  false,
	}).Return([]*channel.Channel{join}, nil)

	m.util.EXPECT().UUIDCreate().Return(bridgeUUID)
	m.bridge.EXPECT().Start(ctx, asteriskID, bridgeUUID.String(),
		"reference_type=call-snoop,reference_id="+callID.String(),
		[]bridge.Type{bridge.TypeMixing, bridge.TypeProxyMedia},
	).Return(&bridge.Bridge{ID: bridgeUUID.String()}, nil)

	m.util.EXPECT().UUIDCreate().Return(snoopUUID)
	// the snoop is created on the join channel only, with whisper out and no spy.
	m.channel.EXPECT().StartSnoop(ctx, "join-channel-1", snoopUUID.String(),
		"context_type=call,context=call-externalsnoop,call_id="+callID.String()+",bridge_id="+bridgeUUID.String(),
		channel.SnoopDirectionNone, channel.SnoopDirectionOut,
	).Return(&channel.Channel{ID: snoopUUID.String()}, nil)

	m.util.EXPECT().UUIDCreate().Return(extChUUID)
	expectEM := &externalmedia.ExternalMedia{
		ID:              emID,
		AsteriskID:      asteriskID,
		ChannelID:       extChUUID.String(),
		BridgeID:        bridgeUUID.String(),
		ReferenceType:   externalmedia.ReferenceTypeCallJoin,
		ReferenceID:     callID,
		Status:          externalmedia.StatusRunning,
		ExternalHost:    "INCOMING",
		Encapsulation:   externalmedia.EncapsulationRTP,
		Transport:       externalmedia.TransportUDP,
		ConnectionType:  "client",
		Format:          "ulaw",
		DirectionListen: externalmedia.DirectionNone,
		DirectionSpeak:  externalmedia.DirectionOut,
	}
	m.db.EXPECT().ExternalMediaSet(ctx, expectEM).Return(nil)
	m.db.EXPECT().ExternalMediaGet(ctx, emID).Return(expectEM, nil)
	m.channel.EXPECT().StartExternalMedia(ctx, asteriskID, extChUUID.String(), "INCOMING", "rtp", "udp", "", "client", "ulaw", defaultDirection,
		"context_type=call,context=call-externalmedia,bridge_id="+bridgeUUID.String()+",reference_type=call_join,reference_id="+callID.String()+",external_media_id="+emID.String(),
		gomock.Any(),
	).Return(&channel.Channel{}, nil)
	m.db.EXPECT().ExternalMediaSet(ctx, gomock.Any()).Return(nil)
	m.db.EXPECT().ExternalMediaGet(ctx, emID).Return(expectEM, nil)

	res, err := h.Start(ctx, emID, externalmedia.ReferenceTypeCallJoin, callID, "INCOMING", "", "", "", "", "", externalmedia.DirectionNone, externalmedia.DirectionOut)
	if err != nil {
		t.Fatalf("expected ok, got: %v", err)
	}
	if res.ReferenceType != externalmedia.ReferenceTypeCallJoin || res.ReferenceID != callID {
		t.Errorf("wrong reference. got: %s %s", res.ReferenceType, res.ReferenceID)
	}
}

func Test_startReferenceTypeCallJoin_failureCleanup(t *testing.T) {
	callID := uuid.FromStringOrNil("a1000000-0000-11f0-8000-000000000001")
	bridgeUUID := uuid.FromStringOrNil("a1000000-0000-11f0-8000-0000000000b1")
	snoopUUID := uuid.FromStringOrNil("a1000000-0000-11f0-8000-0000000000a1")
	extChUUID := uuid.FromStringOrNil("a1000000-0000-11f0-8000-0000000000d1")
	asteriskID := "42:01:0a:a4:00:05"

	tests := []struct {
		name string

		bridgeErr error
		snoopErr  error
		emSetErr  error
	}{
		{name: "bridge start fails", bridgeErr: fmt.Errorf("bridge err")},
		{name: "snoop fails destroys the bridge", snoopErr: fmt.Errorf("snoop err")},
		{name: "external media fails hangs up snoop and destroys the bridge", emSetErr: fmt.Errorf("db err")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, m := newCovHandler(t)
			ctx := context.Background()

			c := &call.Call{
				Identity:     commonidentity.Identity{ID: callID},
				Status:       call.StatusProgressing,
				BridgeID:     "call-bridge-1",
				ConfbridgeID: uuid.FromStringOrNil("a1000000-0000-11f0-8000-0000000000c1"),
			}
			m.req.EXPECT().CallV1CallGet(ctx, callID).Return(c, nil)
			m.channel.EXPECT().List(ctx, uint64(2), "", gomock.Any()).Return([]*channel.Channel{{ID: "join-channel-1", AsteriskID: asteriskID}}, nil)

			m.util.EXPECT().UUIDCreate().Return(bridgeUUID)
			if tt.bridgeErr != nil {
				m.bridge.EXPECT().Start(ctx, asteriskID, bridgeUUID.String(), gomock.Any(), gomock.Any()).Return(nil, tt.bridgeErr)
			} else {
				m.bridge.EXPECT().Start(ctx, asteriskID, bridgeUUID.String(), gomock.Any(), gomock.Any()).Return(&bridge.Bridge{ID: bridgeUUID.String()}, nil)

				m.util.EXPECT().UUIDCreate().Return(snoopUUID)
				if tt.snoopErr != nil {
					m.channel.EXPECT().StartSnoop(ctx, "join-channel-1", snoopUUID.String(), gomock.Any(), channel.SnoopDirectionNone, channel.SnoopDirectionOut).Return(nil, tt.snoopErr)
					m.bridge.EXPECT().Destroy(ctx, bridgeUUID.String()).Return(nil)
				} else {
					m.channel.EXPECT().StartSnoop(ctx, "join-channel-1", snoopUUID.String(), gomock.Any(), channel.SnoopDirectionNone, channel.SnoopDirectionOut).Return(&channel.Channel{ID: snoopUUID.String()}, nil)
					m.util.EXPECT().UUIDCreate().Return(extChUUID)
					m.db.EXPECT().ExternalMediaSet(ctx, gomock.Any()).Return(tt.emSetErr)
					m.channel.EXPECT().HangingUp(ctx, snoopUUID.String(), ari.ChannelCauseNormalClearing).Return(&channel.Channel{}, nil)
					m.bridge.EXPECT().Destroy(ctx, bridgeUUID.String()).Return(nil)
				}
			}

			res, err := h.Start(ctx, uuid.FromStringOrNil("a1000000-0000-11f0-8000-0000000000e1"), externalmedia.ReferenceTypeCallJoin, callID, "INCOMING", "", "", "", "", "", externalmedia.DirectionNone, externalmedia.DirectionOut)
			if err == nil {
				t.Fatalf("expected error, got result: %v", res)
			}
		})
	}
}

func Test_Stop_callJoin(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockUtil := utilhandler.NewMockUtilHandler(mc)
	mockReq := requesthandler.NewMockRequestHandler(mc)
	mockDB := dbhandler.NewMockDBHandler(mc)
	mockChannel := channelhandler.NewMockChannelHandler(mc)
	mockBridge := bridgehandler.NewMockBridgeHandler(mc)

	h := &externalMediaHandler{utilHandler: mockUtil, reqHandler: mockReq, db: mockDB, channelHandler: mockChannel, bridgeHandler: mockBridge}
	ctx := context.Background()

	id := uuid.FromStringOrNil("a1000000-0000-11f0-8000-0000000000e1")
	em := &externalmedia.ExternalMedia{
		ID:            id,
		AsteriskID:    "42:01:0a:a4:00:05",
		ChannelID:     "ext-channel-1",
		ReferenceType: externalmedia.ReferenceTypeCallJoin,
		ReferenceID:   uuid.FromStringOrNil("a1000000-0000-11f0-8000-000000000001"),
	}

	mockDB.EXPECT().ExternalMediaGet(ctx, id).Return(em, nil)
	mockDB.EXPECT().ExternalMediaSet(ctx, gomock.Any()).Return(nil)
	mockDB.EXPECT().ExternalMediaGet(ctx, id).Return(em, nil)
	// only the external media channel is hung up here; the snoop channel and the snoop bridge are
	// cleaned by the channel-left-bridge handler. No CallRemoveExternalMediaID is expected, because
	// a call_join external media is never added to call.ExternalMediaIDs.
	mockChannel.EXPECT().HangingUpWithAsteriskID(ctx, em.AsteriskID, em.ChannelID, ari.ChannelCauseNormalClearing).Return(nil)
	mockDB.EXPECT().ExternalMediaDelete(ctx, id).Return(nil)

	if _, err := h.Stop(ctx, id); err != nil {
		t.Errorf("expected ok, got: %v", err)
	}
}

// The call_join path always snoops with spy none and whisper out. Any other direction is rejected before
// anything is read or created: gomock fails on any call, because no call is expected.
func Test_startReferenceTypeCallJoin_rejectsOtherDirections(t *testing.T) {
	callID := uuid.FromStringOrNil("a1000000-0000-11f0-8000-000000000001")

	tests := []struct {
		name   string
		listen externalmedia.Direction
		speak  externalmedia.Direction
	}{
		{"listen in", externalmedia.DirectionIn, externalmedia.DirectionOut},
		{"listen out", externalmedia.DirectionOut, externalmedia.DirectionOut},
		{"listen both", externalmedia.DirectionBoth, externalmedia.DirectionOut},
		{"speak none", externalmedia.DirectionNone, externalmedia.DirectionNone},
		{"speak in", externalmedia.DirectionNone, externalmedia.DirectionIn},
		{"speak both", externalmedia.DirectionNone, externalmedia.DirectionBoth},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, _ := newCovHandler(t)

			res, err := h.Start(context.Background(), uuid.FromStringOrNil("a1000000-0000-11f0-8000-0000000000e1"), externalmedia.ReferenceTypeCallJoin, callID, "INCOMING", "", "", "", "", "", tt.listen, tt.speak)
			if err == nil || !strings.Contains(err.Error(), "supports only listen none and speak out") {
				t.Fatalf("expected the direction error, got: %v", err)
			}
			if res != nil {
				t.Errorf("expected nil result, got: %v", res)
			}
		})
	}
}
