package confbridgehandler

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"monorepo/bin-call-manager/models/ari"
	"monorepo/bin-call-manager/models/bridge"
	"monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/models/confbridge"
	"monorepo/bin-call-manager/models/externalmedia"
	"monorepo/bin-call-manager/pkg/bridgehandler"
	"monorepo/bin-call-manager/pkg/cachehandler"
	"monorepo/bin-call-manager/pkg/channelhandler"
	"monorepo/bin-call-manager/pkg/dbhandler"
	"monorepo/bin-call-manager/pkg/externalmediahandler"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"
)

func Test_Terminating(t *testing.T) {

	tests := []struct {
		name string

		id uuid.UUID

		responseConfbridge       *confbridge.Confbridge
		responseConfbridgeUpdate *confbridge.Confbridge
	}{
		{
			name: "have no bridge id",

			id: uuid.FromStringOrNil("947d3525-8bda-4a6c-8167-7579680c334c"),

			responseConfbridge: &confbridge.Confbridge{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("947d3525-8bda-4a6c-8167-7579680c334c"),
				},
				Type:     confbridge.TypeConnect,
				Status:   confbridge.StatusProgressing,
				TMDelete: nil,
			},
			responseConfbridgeUpdate: &confbridge.Confbridge{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("947d3525-8bda-4a6c-8167-7579680c334c"),
				},
				Type:     confbridge.TypeConnect,
				Status:   confbridge.StatusTerminating,
				TMDelete: nil},
		},
		{
			name: "have bridge id",

			id: uuid.FromStringOrNil("0e9ad733-f027-4ba3-932f-dede201f3726"),

			responseConfbridge: &confbridge.Confbridge{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("0e9ad733-f027-4ba3-932f-dede201f3726"),
				},
				Type:     confbridge.TypeConnect,
				Status:   confbridge.StatusProgressing,
				BridgeID: "ea17cc48-592d-4054-8424-ead8c3e45a26",
				TMDelete: nil,
			},
			responseConfbridgeUpdate: nil,
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockUtil := utilhandler.NewMockUtilHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockCache := cachehandler.NewMockCacheHandler(mc)
			mockChannel := channelhandler.NewMockChannelHandler(mc)
			mockBridge := bridgehandler.NewMockBridgeHandler(mc)

			h := &confbridgeHandler{
				utilHandler:    mockUtil,
				db:             mockDB,
				reqHandler:     mockReq,
				notifyHandler:  mockNotify,
				cache:          mockCache,
				channelHandler: mockChannel,
				bridgeHandler:  mockBridge,
			}
			ctx := context.Background()

			mockDB.EXPECT().ConfbridgeGet(ctx, tt.id).Return(tt.responseConfbridge, nil)

			mockDB.EXPECT().ConfbridgeSetStatus(ctx, tt.id, confbridge.StatusTerminating).Return(nil)
			mockDB.EXPECT().ConfbridgeGet(ctx, tt.id).Return(tt.responseConfbridge, nil)
			mockDB.EXPECT().ConfbridgeGetFromDB(ctx, tt.id).Return(tt.responseConfbridge, nil)
			mockNotify.EXPECT().PublishEvent(ctx, confbridge.EventTypeConfbridgeTerminating, tt.responseConfbridge)

			if tt.responseConfbridge.BridgeID == "" {
				mockDB.EXPECT().ConfbridgeGetFromDB(ctx, tt.responseConfbridge.ID).Return(tt.responseConfbridgeUpdate, nil)
				mockDB.EXPECT().ConfbridgeSetStatus(ctx, tt.responseConfbridge.ID, confbridge.StatusTerminated).Return(nil)
				mockDB.EXPECT().ConfbridgeGet(ctx, tt.responseConfbridge.ID).Return(tt.responseConfbridge, nil)
				mockNotify.EXPECT().PublishEvent(ctx, confbridge.EventTypeConfbridgeTerminated, tt.responseConfbridge)
			} else {
				mockBridge.EXPECT().Destroy(ctx, tt.responseConfbridge.BridgeID).Return(nil)
			}

			res, err := h.Terminating(ctx, tt.id)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(tt.responseConfbridge, res) {
				t.Errorf("Wrong match. expect: %s\ngot:%s\n", tt.responseConfbridge, res)
			}
		})
	}
}

func Test_Terminate(t *testing.T) {

	tests := []struct {
		name string

		id uuid.UUID

		responseConfbridge *confbridge.Confbridge
	}{
		{
			name: "normal",

			id: uuid.FromStringOrNil("31a7c3b7-65ef-4c3c-bd60-3e0c3a27f58b"),

			responseConfbridge: &confbridge.Confbridge{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("31a7c3b7-65ef-4c3c-bd60-3e0c3a27f58b"),
				},
				Type:   confbridge.TypeConnect,
				Status: confbridge.StatusTerminating,
			},
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockUtil := utilhandler.NewMockUtilHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockCache := cachehandler.NewMockCacheHandler(mc)
			mockChannel := channelhandler.NewMockChannelHandler(mc)
			mockBridge := bridgehandler.NewMockBridgeHandler(mc)

			h := &confbridgeHandler{
				utilHandler:    mockUtil,
				db:             mockDB,
				reqHandler:     mockReq,
				notifyHandler:  mockNotify,
				cache:          mockCache,
				channelHandler: mockChannel,
				bridgeHandler:  mockBridge,
			}
			ctx := context.Background()

			mockDB.EXPECT().ConfbridgeGetFromDB(ctx, tt.id).Return(tt.responseConfbridge, nil)

			mockDB.EXPECT().ConfbridgeSetStatus(ctx, tt.responseConfbridge.ID, confbridge.StatusTerminated).Return(nil)
			mockDB.EXPECT().ConfbridgeGet(ctx, tt.responseConfbridge.ID).Return(tt.responseConfbridge, nil)
			mockNotify.EXPECT().PublishEvent(ctx, confbridge.EventTypeConfbridgeTerminated, tt.responseConfbridge)

			if err := h.Terminate(ctx, tt.id); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_Terminating_stopsExternalMedias(t *testing.T) {
	id := uuid.FromStringOrNil("3f0b8d1a-7c11-4a33-9d3e-0a5b6c7d8e91")
	em1 := uuid.FromStringOrNil("3f0b8d1a-7c11-4a33-9d3e-0a5b6c7d8e92")
	em2 := uuid.FromStringOrNil("3f0b8d1a-7c11-4a33-9d3e-0a5b6c7d8e93")

	tests := []struct {
		name string

		bridgeID string
		stopErr  error
	}{
		{name: "stops every external media before the bridge is destroyed", bridgeID: "bridge-1"},
		{name: "a failing stop does not block the bridge destroy", bridgeID: "bridge-1", stopErr: errors.New("channel not found")},
		{name: "stops the external medias when no bridge is allocated", bridgeID: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockDB := dbhandler.NewMockDBHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockBridge := bridgehandler.NewMockBridgeHandler(mc)
			mockChannel := channelhandler.NewMockChannelHandler(mc)
			mockExternal := externalmediahandler.NewMockExternalMediaHandler(mc)

			h := &confbridgeHandler{
				db:                   mockDB,
				notifyHandler:        mockNotify,
				bridgeHandler:        mockBridge,
				channelHandler:       mockChannel,
				externalMediaHandler: mockExternal,
			}
			ctx := context.Background()

			before := &confbridge.Confbridge{
				Identity: commonidentity.Identity{ID: id},
				Type:     confbridge.TypeConference,
				Status:   confbridge.StatusProgressing,
				BridgeID: tt.bridgeID,
			}
			terminating := &confbridge.Confbridge{
				Identity:         commonidentity.Identity{ID: id},
				Type:             confbridge.TypeConference,
				Status:           confbridge.StatusTerminating,
				BridgeID:         tt.bridgeID,
				ExternalMediaIDs: []uuid.UUID{em1, em2},
			}

			mockDB.EXPECT().ConfbridgeGet(ctx, id).Return(before, nil)
			mockDB.EXPECT().ConfbridgeSetStatus(ctx, id, confbridge.StatusTerminating).Return(nil)
			mockDB.EXPECT().ConfbridgeGet(ctx, id).Return(terminating, nil)
			mockDB.EXPECT().ConfbridgeGetFromDB(ctx, id).Return(terminating, nil)
			mockNotify.EXPECT().PublishEvent(ctx, confbridge.EventTypeConfbridgeTerminating, terminating)

			calls := []any{}
			if tt.bridgeID != "" {
				// the external media channel of em1 is hung up with its own channel id before the stops.
				calls = append(calls,
					mockBridge.EXPECT().Get(ctx, tt.bridgeID).Return(&bridge.Bridge{ChannelIDs: []string{"ch-ext-1"}}, nil),
					mockChannel.EXPECT().Get(ctx, "ch-ext-1").Return(&channel.Channel{
						ID:         "ch-ext-1",
						Type:       channel.TypeExternal,
						StasisData: map[channel.StasisDataType]string{channel.StasisDataTypeExternalMediaID: em1.String()},
					}, nil),
					mockChannel.EXPECT().HangingUp(ctx, "ch-ext-1", ari.ChannelCauseNormalClearing).Return(&channel.Channel{}, nil),
				)
			}
			calls = append(calls,
				mockExternal.EXPECT().Stop(ctx, em1).Return(&externalmedia.ExternalMedia{}, tt.stopErr),
				mockExternal.EXPECT().Stop(ctx, em2).Return(&externalmedia.ExternalMedia{}, tt.stopErr),
			)
			if tt.bridgeID != "" {
				calls = append(calls, mockBridge.EXPECT().Destroy(ctx, tt.bridgeID).Return(nil))
			} else {
				// no bridge: Terminate runs right away.
				mockDB.EXPECT().ConfbridgeGetFromDB(ctx, id).Return(terminating, nil)
				mockDB.EXPECT().ConfbridgeSetStatus(ctx, id, confbridge.StatusTerminated).Return(nil)
				mockDB.EXPECT().ConfbridgeGet(ctx, id).Return(terminating, nil)
				mockNotify.EXPECT().PublishEvent(ctx, confbridge.EventTypeConfbridgeTerminated, terminating)
			}
			gomock.InOrder(calls...)

			if _, err := h.Terminating(ctx, id); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_Terminating_hangupsExternalMediaChannels(t *testing.T) {
	id := uuid.FromStringOrNil("4a1c9e2b-8d33-4b71-a6c4-1f2e3d4c5b01")
	em1 := uuid.FromStringOrNil("4a1c9e2b-8d33-4b71-a6c4-1f2e3d4c5b02")
	em2 := uuid.FromStringOrNil("4a1c9e2b-8d33-4b71-a6c4-1f2e3d4c5b03")
	other := uuid.FromStringOrNil("4a1c9e2b-8d33-4b71-a6c4-1f2e3d4c5b04")

	extChannel := func(chID string, chType channel.Type, emID string) *channel.Channel {
		return &channel.Channel{
			ID:         chID,
			Type:       chType,
			StasisData: map[channel.StasisDataType]string{channel.StasisDataTypeExternalMediaID: emID},
		}
	}

	type chGet struct {
		id  string
		res *channel.Channel
		err error
	}

	tests := []struct {
		name string

		externalMediaIDs []uuid.UUID
		bridgeGetErr     error
		bridgeChannelIDs []string
		channelGets      []chGet // in call order
		hangups          []string
		hangupErr        error // returned for every hangup
	}{
		{
			name:             "hangs up only the external channels of the registered external medias",
			externalMediaIDs: []uuid.UUID{em1, em2},
			bridgeChannelIDs: []string{"leg", "ext-1", "ext-2"},
			channelGets: []chGet{
				{id: "leg", res: &channel.Channel{ID: "leg", Type: channel.TypeConfbridge}},
				{id: "ext-1", res: extChannel("ext-1", channel.TypeExternal, em1.String())},
				{id: "ext-2", res: extChannel("ext-2", channel.TypeExternal, em2.String())},
			},
			hangups: []string{"ext-1", "ext-2"},
		},
		{
			name:             "does not hang up an external channel of an external media that is not registered",
			externalMediaIDs: []uuid.UUID{em1},
			bridgeChannelIDs: []string{"ext-other", "ext-1"},
			channelGets: []chGet{
				{id: "ext-other", res: extChannel("ext-other", channel.TypeExternal, other.String())},
				{id: "ext-1", res: extChannel("ext-1", channel.TypeExternal, em1.String())},
			},
			hangups: []string{"ext-1"},
		},
		{
			name:             "does not hang up a channel that is not an external type",
			externalMediaIDs: []uuid.UUID{em1},
			bridgeChannelIDs: []string{"not-ext"},
			channelGets: []chGet{
				{id: "not-ext", res: extChannel("not-ext", channel.TypeCall, em1.String())},
			},
		},
		{
			name:             "ignores a channel without a valid external media id",
			externalMediaIDs: []uuid.UUID{em1},
			bridgeChannelIDs: []string{"ext-bad", "ext-empty"},
			channelGets: []chGet{
				{id: "ext-bad", res: extChannel("ext-bad", channel.TypeExternal, "not-a-uuid")},
				{id: "ext-empty", res: &channel.Channel{ID: "ext-empty", Type: channel.TypeExternal}},
			},
		},
		{
			name:             "no external channel in the bridge",
			externalMediaIDs: []uuid.UUID{em1},
			bridgeChannelIDs: []string{},
		},
		{
			name:             "a failing channel get does not stop the next channel",
			externalMediaIDs: []uuid.UUID{em1, em2},
			bridgeChannelIDs: []string{"gone", "ext-2"},
			channelGets: []chGet{
				{id: "gone", err: errors.New("not found")},
				{id: "ext-2", res: extChannel("ext-2", channel.TypeExternal, em2.String())},
			},
			hangups: []string{"ext-2"},
		},
		{
			name:             "a failing hangup does not stop the next channel",
			externalMediaIDs: []uuid.UUID{em1, em2},
			bridgeChannelIDs: []string{"ext-1", "ext-2"},
			channelGets: []chGet{
				{id: "ext-1", res: extChannel("ext-1", channel.TypeExternal, em1.String())},
				{id: "ext-2", res: extChannel("ext-2", channel.TypeExternal, em2.String())},
			},
			hangups:   []string{"ext-1", "ext-2"},
			hangupErr: errors.New("hangup failed"),
		},
		{
			name:             "a failing bridge get skips the channel hangups",
			externalMediaIDs: []uuid.UUID{em1},
			bridgeGetErr:     errors.New("bridge not found"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, m := newCov2Handler(t)
			ctx := context.Background()

			before := &confbridge.Confbridge{
				Identity: commonidentity.Identity{ID: id},
				Type:     confbridge.TypeConference,
				Status:   confbridge.StatusProgressing,
				BridgeID: "bridge-1",
			}
			terminating := &confbridge.Confbridge{
				Identity:         commonidentity.Identity{ID: id},
				Type:             confbridge.TypeConference,
				Status:           confbridge.StatusTerminating,
				BridgeID:         "bridge-1",
				ExternalMediaIDs: tt.externalMediaIDs,
			}

			m.db.EXPECT().ConfbridgeGet(ctx, id).Return(before, nil)
			m.db.EXPECT().ConfbridgeSetStatus(ctx, id, confbridge.StatusTerminating).Return(nil)
			m.db.EXPECT().ConfbridgeGet(ctx, id).Return(terminating, nil)
			m.db.EXPECT().ConfbridgeGetFromDB(ctx, id).Return(terminating, nil)
			m.notify.EXPECT().PublishEvent(ctx, confbridge.EventTypeConfbridgeTerminating, terminating)

			// the hangups come first, then every stop, then the bridge destroy.
			calls := []any{}
			if tt.bridgeGetErr != nil {
				calls = append(calls, m.bridge.EXPECT().Get(ctx, "bridge-1").Return(nil, tt.bridgeGetErr))
			} else {
				calls = append(calls, m.bridge.EXPECT().Get(ctx, "bridge-1").Return(&bridge.Bridge{ChannelIDs: tt.bridgeChannelIDs}, nil))
				hangupIdx := 0
				for _, g := range tt.channelGets {
					calls = append(calls, m.channel.EXPECT().Get(ctx, g.id).Return(g.res, g.err))
					if g.res != nil && hangupIdx < len(tt.hangups) && tt.hangups[hangupIdx] == g.id {
						calls = append(calls, m.channel.EXPECT().HangingUp(ctx, g.id, ari.ChannelCauseNormalClearing).Return(&channel.Channel{}, tt.hangupErr))
						hangupIdx++
					}
				}
			}
			for _, emID := range tt.externalMediaIDs {
				calls = append(calls, m.ext.EXPECT().Stop(ctx, emID).Return(&externalmedia.ExternalMedia{}, nil))
			}
			calls = append(calls, m.bridge.EXPECT().Destroy(ctx, "bridge-1").Return(nil))
			gomock.InOrder(calls...)

			if _, err := h.Terminating(ctx, id); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_Terminating_noExternalMediaSkipsBridgeLookup(t *testing.T) {
	id := uuid.FromStringOrNil("4a1c9e2b-8d33-4b71-a6c4-1f2e3d4c5b11")

	h, m := newCov2Handler(t)
	ctx := context.Background()

	before := &confbridge.Confbridge{
		Identity: commonidentity.Identity{ID: id},
		Type:     confbridge.TypeConference,
		Status:   confbridge.StatusProgressing,
		BridgeID: "bridge-1",
	}
	terminating := &confbridge.Confbridge{
		Identity: commonidentity.Identity{ID: id},
		Type:     confbridge.TypeConference,
		Status:   confbridge.StatusTerminating,
		BridgeID: "bridge-1",
	}

	m.db.EXPECT().ConfbridgeGet(ctx, id).Return(before, nil)
	m.db.EXPECT().ConfbridgeSetStatus(ctx, id, confbridge.StatusTerminating).Return(nil)
	m.db.EXPECT().ConfbridgeGet(ctx, id).Return(terminating, nil)
	m.db.EXPECT().ConfbridgeGetFromDB(ctx, id).Return(terminating, nil)
	m.notify.EXPECT().PublishEvent(ctx, confbridge.EventTypeConfbridgeTerminating, terminating)

	// no bridge Get, channel Get or hangup is expected: the mocks fail the test on any such call.
	m.bridge.EXPECT().Destroy(ctx, "bridge-1").Return(nil)

	if _, err := h.Terminating(ctx, id); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}
