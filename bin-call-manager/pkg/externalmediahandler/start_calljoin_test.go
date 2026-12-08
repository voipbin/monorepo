package externalmediahandler

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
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

const (
	testCallJoinCallID     = "a1000000-0000-11f0-8000-000000000001"
	testCallJoinBridgeID   = "call-bridge-1"
	testCallJoinAsterisk   = "42:01:0a:a4:00:05"
	testCallJoinConfbridge = "a1000000-0000-11f0-8000-0000000000c1"
)

func testCallJoinCall() *call.Call {
	return &call.Call{
		Identity:     commonidentity.Identity{ID: uuid.FromStringOrNil(testCallJoinCallID)},
		Status:       call.StatusProgressing,
		BridgeID:     testCallJoinBridgeID,
		ConfbridgeID: uuid.FromStringOrNil(testCallJoinConfbridge),
	}
}

func testCallJoinChannel(id string, chType channel.Type) *channel.Channel {
	return &channel.Channel{ID: id, AsteriskID: testCallJoinAsterisk, Type: chType, BridgeID: testCallJoinBridgeID}
}

// expectJoinLookup expects the bridge read and the read of every given channel by id (a channel id once).
// It never expects channelHandler.List: the lookup must not scan the channel table.
func expectJoinLookup(ctx context.Context, m *covMocks, channelIDs []string, channels map[string]*channel.Channel) {
	m.bridge.EXPECT().Get(ctx, testCallJoinBridgeID).Return(&bridge.Bridge{ID: testCallJoinBridgeID, ChannelIDs: channelIDs}, nil)
	seen := map[string]bool{}
	for _, id := range channelIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		m.channel.EXPECT().Get(ctx, id).Return(channels[id], nil)
	}
}

func Test_startReferenceTypeCallJoin_lookupErrors(t *testing.T) {
	callID := uuid.FromStringOrNil(testCallJoinCallID)
	deleted := time.Now()

	tests := []struct {
		name string

		call    *call.Call
		callErr error

		expectLookup bool
		bridgeIDs    []string
		channels     map[string]*channel.Channel
		bridgeErr    error
		channelErr   error

		expectErr string
	}{
		{name: "call get error", callErr: fmt.Errorf("boom"), expectErr: "could not get call info"},
		{
			name: "call not progressing",
			call: func() *call.Call { c := testCallJoinCall(); c.Status = call.StatusRinging; return c }(),

			expectErr: "not progressing",
		},
		{
			name: "call has no bridge",
			call: func() *call.Call { c := testCallJoinCall(); c.BridgeID = ""; return c }(),

			expectErr: "has no bridge",
		},
		{
			name: "call has no confbridge",
			call: func() *call.Call { c := testCallJoinCall(); c.ConfbridgeID = uuid.Nil; return c }(),

			expectErr: "not in a confbridge",
		},
		{
			name: "bridge get error",
			call: testCallJoinCall(), expectLookup: true, bridgeErr: fmt.Errorf("no bridge"),

			expectErr: "could not get the call bridge",
		},
		{
			name: "channel get error stops the lookup",
			call: testCallJoinCall(), expectLookup: true, bridgeIDs: []string{"c1"}, channelErr: fmt.Errorf("no channel"),

			expectErr: "could not get the channel of the call bridge",
		},
		{
			name: "no channel in the bridge",
			call: testCallJoinCall(), expectLookup: true, bridgeIDs: []string{},

			expectErr: "no join channel",
		},
		{
			name: "only other channel types",
			call: testCallJoinCall(), expectLookup: true, bridgeIDs: []string{"c1", "c2"},
			channels: map[string]*channel.Channel{
				"c1": testCallJoinChannel("c1", channel.TypeCall),
				"c2": testCallJoinChannel("c2", channel.TypeConfbridge),
			},

			expectErr: "no join channel",
		},
		{
			name: "deleted join channel is ignored",
			call: testCallJoinCall(), expectLookup: true, bridgeIDs: []string{"j1"},
			channels: map[string]*channel.Channel{
				"j1": func() *channel.Channel {
					ch := testCallJoinChannel("j1", channel.TypeJoin)
					ch.TMDelete = &deleted
					return ch
				}(),
			},

			expectErr: "no join channel",
		},
		{
			name: "join channel of another bridge is ignored",
			call: testCallJoinCall(), expectLookup: true, bridgeIDs: []string{"j1"},
			channels: map[string]*channel.Channel{
				"j1": func() *channel.Channel {
					ch := testCallJoinChannel("j1", channel.TypeJoin)
					ch.BridgeID = "other-bridge"
					return ch
				}(),
			},

			expectErr: "no join channel",
		},
		{
			name: "several join channels",
			call: testCallJoinCall(), expectLookup: true, bridgeIDs: []string{"j1", "c1", "j2"},
			channels: map[string]*channel.Channel{
				"j1": testCallJoinChannel("j1", channel.TypeJoin),
				"c1": testCallJoinChannel("c1", channel.TypeCall),
				"j2": testCallJoinChannel("j2", channel.TypeJoin),
			},

			expectErr: "more than one join channel",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, m := newCovHandler(t)
			ctx := context.Background()

			m.req.EXPECT().CallV1CallGet(ctx, callID).Return(tt.call, tt.callErr)
			if tt.expectLookup {
				switch {
				case tt.bridgeErr != nil:
					m.bridge.EXPECT().Get(ctx, testCallJoinBridgeID).Return(nil, tt.bridgeErr)
				case tt.channelErr != nil:
					m.bridge.EXPECT().Get(ctx, testCallJoinBridgeID).Return(&bridge.Bridge{ID: testCallJoinBridgeID, ChannelIDs: tt.bridgeIDs}, nil)
					m.channel.EXPECT().Get(ctx, tt.bridgeIDs[0]).Return(nil, tt.channelErr)
				default:
					expectJoinLookup(ctx, m, tt.bridgeIDs, tt.channels)
				}
			}
			// no list query, bridge, snoop or external media creation is expected: gomock fails on any other call.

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

// expectCallJoinCreate expects the creation steps after the lookup: the private bridge, the whisper only snoop
// on the join channel and the external media. It returns the external media the start returns.
// resultAsteriskID, when it is not empty, is the asterisk id of the external media record the start reads back,
// which lets a test tell the external media asterisk from the snoop asterisk.
func expectCallJoinCreate(ctx context.Context, m *covMocks, emSetErr error, resultAsteriskID string) *externalmedia.ExternalMedia {
	return expectCallJoinCreateDirection(ctx, m, emSetErr, resultAsteriskID, externalmedia.DirectionNone, externalmedia.DirectionOut)
}

// expectCallJoinCreateDirection is expectCallJoinCreate for the given directions. The snoop is expected with the
// same directions and the external media record carries them.
func expectCallJoinCreateDirection(ctx context.Context, m *covMocks, emSetErr error, resultAsteriskID string, listen externalmedia.Direction, speak externalmedia.Direction) *externalmedia.ExternalMedia {
	callID := uuid.FromStringOrNil(testCallJoinCallID)
	emID := uuid.FromStringOrNil("a1000000-0000-11f0-8000-0000000000e1")
	bridgeUUID := uuid.FromStringOrNil("a1000000-0000-11f0-8000-0000000000b1")
	snoopUUID := uuid.FromStringOrNil("a1000000-0000-11f0-8000-0000000000a1")
	extChUUID := uuid.FromStringOrNil("a1000000-0000-11f0-8000-0000000000d1")

	m.util.EXPECT().UUIDCreate().Return(bridgeUUID)
	m.bridge.EXPECT().Start(ctx, testCallJoinAsterisk, bridgeUUID.String(),
		"reference_type=call-snoop,reference_id="+callID.String(),
		[]bridge.Type{bridge.TypeMixing, bridge.TypeProxyMedia},
	).Return(&bridge.Bridge{ID: bridgeUUID.String()}, nil)

	m.util.EXPECT().UUIDCreate().Return(snoopUUID)
	// the snoop is created on the join channel only, with the requested directions.
	m.channel.EXPECT().StartSnoop(ctx, "join-channel-1", snoopUUID.String(),
		"context_type=call,context=call-externalsnoop,call_id="+callID.String()+",bridge_id="+bridgeUUID.String(),
		channel.SnoopDirection(listen), channel.SnoopDirection(speak),
	).Return(&channel.Channel{ID: snoopUUID.String()}, nil)

	m.util.EXPECT().UUIDCreate().Return(extChUUID)
	em := &externalmedia.ExternalMedia{
		ID:              emID,
		AsteriskID:      testCallJoinAsterisk,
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
		DirectionListen: listen,
		DirectionSpeak:  speak,
	}
	if emSetErr != nil {
		m.db.EXPECT().ExternalMediaSet(ctx, gomock.Any()).Return(emSetErr)
		return em
	}
	m.db.EXPECT().ExternalMediaSet(ctx, em).Return(nil)
	m.db.EXPECT().ExternalMediaGet(ctx, emID).Return(em, nil)
	m.channel.EXPECT().StartExternalMedia(ctx, testCallJoinAsterisk, extChUUID.String(), "INCOMING", "rtp", "udp", "", "client", "ulaw", defaultDirection,
		"context_type=call,context=call-externalmedia,bridge_id="+bridgeUUID.String()+",reference_type=call_join,reference_id="+callID.String()+",external_media_id="+emID.String(),
		gomock.Any(),
	).Return(&channel.Channel{}, nil)
	m.db.EXPECT().ExternalMediaSet(ctx, gomock.Any()).Return(nil)
	if resultAsteriskID != "" {
		other := *em
		other.AsteriskID = resultAsteriskID
		m.db.EXPECT().ExternalMediaGet(ctx, emID).Return(&other, nil)
		return &other
	}
	m.db.EXPECT().ExternalMediaGet(ctx, emID).Return(em, nil)

	return em
}

func Test_startReferenceTypeCallJoin_success(t *testing.T) {
	callID := uuid.FromStringOrNil(testCallJoinCallID)
	emID := uuid.FromStringOrNil("a1000000-0000-11f0-8000-0000000000e1")

	tests := []struct {
		name      string
		bridgeIDs []string
	}{
		{name: "join channel among others", bridgeIDs: []string{"call-channel-1", "join-channel-1", "peer-1"}},
		{name: "channel id listed twice is read once", bridgeIDs: []string{"join-channel-1", "call-channel-1", "join-channel-1"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, m := newCovHandler(t)
			ctx := context.Background()

			m.req.EXPECT().CallV1CallGet(ctx, callID).Return(testCallJoinCall(), nil)
			expectJoinLookup(ctx, m, tt.bridgeIDs, map[string]*channel.Channel{
				"call-channel-1": testCallJoinChannel("call-channel-1", channel.TypeCall),
				"join-channel-1": testCallJoinChannel("join-channel-1", channel.TypeJoin),
				"peer-1":         testCallJoinChannel("peer-1", channel.TypeConfbridge),
			})
			expectCallJoinCreate(ctx, m, nil, "")

			hook := logtest.NewGlobal()
			t.Cleanup(func() { logrus.StandardLogger().ReplaceHooks(make(logrus.LevelHooks)) })

			res, err := h.Start(ctx, emID, externalmedia.ReferenceTypeCallJoin, callID, "INCOMING", "", "", "", "", "", externalmedia.DirectionNone, externalmedia.DirectionOut)
			if err != nil {
				t.Fatalf("expected ok, got: %v", err)
			}
			if res.ReferenceType != externalmedia.ReferenceTypeCallJoin || res.ReferenceID != callID {
				t.Errorf("wrong reference. got: %s %s", res.ReferenceType, res.ReferenceID)
			}
			if !hasTimingLog(hook, "result: ok") {
				t.Errorf("expected the step timing log with result ok")
			}
		})
	}
}

func Test_startReferenceTypeCallJoin_failureCleanup(t *testing.T) {
	callID := uuid.FromStringOrNil(testCallJoinCallID)
	bridgeUUID := uuid.FromStringOrNil("a1000000-0000-11f0-8000-0000000000b1")
	snoopUUID := uuid.FromStringOrNil("a1000000-0000-11f0-8000-0000000000a1")
	extChUUID := uuid.FromStringOrNil("a1000000-0000-11f0-8000-0000000000d1")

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

			m.req.EXPECT().CallV1CallGet(ctx, callID).Return(testCallJoinCall(), nil)
			expectJoinLookup(ctx, m, []string{"join-channel-1"}, map[string]*channel.Channel{"join-channel-1": testCallJoinChannel("join-channel-1", channel.TypeJoin)})

			m.util.EXPECT().UUIDCreate().Return(bridgeUUID)
			if tt.bridgeErr != nil {
				m.bridge.EXPECT().Start(ctx, testCallJoinAsterisk, bridgeUUID.String(), gomock.Any(), gomock.Any()).Return(nil, tt.bridgeErr)
			} else {
				m.bridge.EXPECT().Start(ctx, testCallJoinAsterisk, bridgeUUID.String(), gomock.Any(), gomock.Any()).Return(&bridge.Bridge{ID: bridgeUUID.String()}, nil)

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

// A start that finishes after its budget is dropped: the caller has given up, so every created resource is
// removed. The cleanup steps run in order, and a failing step does not stop the next ones.
func Test_startReferenceTypeCallJoin_budgetExceededCleanup(t *testing.T) {
	callID := uuid.FromStringOrNil(testCallJoinCallID)
	bridgeUUID := uuid.FromStringOrNil("a1000000-0000-11f0-8000-0000000000b1")
	snoopUUID := uuid.FromStringOrNil("a1000000-0000-11f0-8000-0000000000a1")

	tests := []struct {
		name string

		hangupExtErr error
		deleteErr    error
		hangupErr    error
		destroyErr   error
	}{
		{name: "all steps succeed"},
		{name: "every step fails but all are tried", hangupExtErr: fmt.Errorf("e1"), deleteErr: fmt.Errorf("e2"), hangupErr: fmt.Errorf("e3"), destroyErr: fmt.Errorf("e4")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, m := newCovHandler(t)
			h.callJoinBudget = time.Nanosecond // every start is over the budget
			ctx := context.Background()

			m.req.EXPECT().CallV1CallGet(ctx, callID).Return(testCallJoinCall(), nil)
			expectJoinLookup(ctx, m, []string{"join-channel-1"}, map[string]*channel.Channel{"join-channel-1": testCallJoinChannel("join-channel-1", channel.TypeJoin)})
			em := expectCallJoinCreate(ctx, m, nil, "42:ext:other")

			// the cleanup context is derived (it outlives the request), so it is matched by type only.
			gomock.InOrder(
				m.channel.EXPECT().HangingUpWithAsteriskID(gomock.Any(), "42:ext:other", em.ChannelID, ari.ChannelCauseNormalClearing).Return(tt.hangupExtErr),
				m.db.EXPECT().ExternalMediaDelete(gomock.Any(), em.ID).Return(tt.deleteErr),
				m.channel.EXPECT().HangingUpWithAsteriskID(gomock.Any(), testCallJoinAsterisk, snoopUUID.String(), ari.ChannelCauseNormalClearing).Return(tt.hangupErr),
				m.bridge.EXPECT().Destroy(gomock.Any(), bridgeUUID.String()).Return(tt.destroyErr),
			)

			hook := logtest.NewGlobal()
			t.Cleanup(func() { logrus.StandardLogger().ReplaceHooks(make(logrus.LevelHooks)) })

			res, err := h.Start(ctx, em.ID, externalmedia.ReferenceTypeCallJoin, callID, "INCOMING", "", "", "", "", "", externalmedia.DirectionNone, externalmedia.DirectionOut)
			if err == nil || !strings.Contains(err.Error(), "exceeded the budget") {
				t.Fatalf("expected the budget error, got: %v", err)
			}
			if res != nil {
				t.Errorf("expected nil result, got: %v", res)
			}
			if !hasTimingLog(hook, "result: budget_exceeded") {
				t.Errorf("expected the step timing log with result budget_exceeded")
			}
		})
	}
}

// hasTimingLog reports whether the step timing line of the call_join start was logged with the given result.
func hasTimingLog(hook *logtest.Hook, want string) bool {
	for _, e := range hook.AllEntries() {
		if strings.Contains(e.Message, "The call_join start finished") && strings.Contains(e.Message, want) && strings.Contains(e.Message, "join_lookup_ms:") {
			return true
		}
	}
	return false
}

// The cleanup still runs when the request context is already done.
func Test_cleanupLateCallJoin_requestContextDone(t *testing.T) {
	h, m := newCovHandler(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	em := &externalmedia.ExternalMedia{ID: uuid.FromStringOrNil("a1000000-0000-11f0-8000-0000000000e1"), AsteriskID: testCallJoinAsterisk, ChannelID: "ext-1"}

	notDone := gomock.Cond(func(x any) bool {
		c, ok := x.(context.Context)
		_, hasDeadline := c.Deadline() // every step has its own timeout
		return ok && c.Err() == nil && hasDeadline
	})
	m.channel.EXPECT().HangingUpWithAsteriskID(notDone, testCallJoinAsterisk, "ext-1", ari.ChannelCauseNormalClearing).Return(nil)
	m.db.EXPECT().ExternalMediaDelete(notDone, em.ID).Return(nil)
	m.channel.EXPECT().HangingUpWithAsteriskID(notDone, testCallJoinAsterisk, "snoop-1", ari.ChannelCauseNormalClearing).Return(nil)
	m.bridge.EXPECT().Destroy(notDone, "snoop-bridge-1").Return(nil)

	h.cleanupLateCallJoin(ctx, em, testCallJoinAsterisk, "snoop-1", "snoop-bridge-1")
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

// Only (listen none, speak out) and (listen in, speak none) are accepted. Any other combination is rejected
// before anything is read or created: gomock fails on any call, because no call is expected.
func Test_startReferenceTypeCallJoin_rejectsOtherDirections(t *testing.T) {
	callID := uuid.FromStringOrNil("a1000000-0000-11f0-8000-000000000001")

	tests := []struct {
		name   string
		listen externalmedia.Direction
		speak  externalmedia.Direction
	}{
		{"listen in and speak out", externalmedia.DirectionIn, externalmedia.DirectionOut},
		{"listen out", externalmedia.DirectionOut, externalmedia.DirectionOut},
		{"listen out and speak none", externalmedia.DirectionOut, externalmedia.DirectionNone},
		{"listen both", externalmedia.DirectionBoth, externalmedia.DirectionOut},
		{"listen both and speak none", externalmedia.DirectionBoth, externalmedia.DirectionNone},
		{"none and none", externalmedia.DirectionNone, externalmedia.DirectionNone},
		{"speak in", externalmedia.DirectionNone, externalmedia.DirectionIn},
		{"speak both", externalmedia.DirectionNone, externalmedia.DirectionBoth},
		{"listen in and speak both", externalmedia.DirectionIn, externalmedia.DirectionBoth},
		{"both and both", externalmedia.DirectionBoth, externalmedia.DirectionBoth},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, _ := newCovHandler(t)

			res, err := h.Start(context.Background(), uuid.FromStringOrNil("a1000000-0000-11f0-8000-0000000000e1"), externalmedia.ReferenceTypeCallJoin, callID, "INCOMING", "", "", "", "", "", tt.listen, tt.speak)
			if err == nil || !strings.Contains(err.Error(), "supports only (listen none, speak out) and (listen in, speak none)") {
				t.Fatalf("expected the direction error, got: %v", err)
			}
			if res != nil {
				t.Errorf("expected nil result, got: %v", res)
			}
		})
	}
}

// The spy in start creates the snoop with spy in and whisper none, and the stored record has the same directions.
func Test_startReferenceTypeCallJoin_spyIn(t *testing.T) {
	callID := uuid.FromStringOrNil(testCallJoinCallID)
	emID := uuid.FromStringOrNil("a1000000-0000-11f0-8000-0000000000e1")

	h, m := newCovHandler(t)
	ctx := context.Background()

	m.req.EXPECT().CallV1CallGet(ctx, callID).Return(testCallJoinCall(), nil)
	expectJoinLookup(ctx, m, []string{"call-channel-1", "join-channel-1"}, map[string]*channel.Channel{
		"call-channel-1": testCallJoinChannel("call-channel-1", channel.TypeCall),
		"join-channel-1": testCallJoinChannel("join-channel-1", channel.TypeJoin),
	})
	expectCallJoinCreateDirection(ctx, m, nil, "", externalmedia.DirectionIn, externalmedia.DirectionNone)

	res, err := h.Start(ctx, emID, externalmedia.ReferenceTypeCallJoin, callID, "INCOMING", "", "", "", "", "", externalmedia.DirectionIn, externalmedia.DirectionNone)
	if err != nil {
		t.Fatalf("expected ok, got: %v", err)
	}
	if res.DirectionListen != externalmedia.DirectionIn || res.DirectionSpeak != externalmedia.DirectionNone {
		t.Errorf("wrong stored directions. listen: %q, speak: %q", res.DirectionListen, res.DirectionSpeak)
	}
}

// FindJoinChannel is the lookup the volume handler uses: it returns the join channel and reports the missing
// join channel with the ErrJoinChannelNotFound sentinel.
func Test_FindJoinChannel(t *testing.T) {
	h, m := newCovHandler(t)
	ctx := context.Background()

	expectJoinLookup(ctx, m, []string{"call-channel-1", "join-channel-1"}, map[string]*channel.Channel{
		"call-channel-1": testCallJoinChannel("call-channel-1", channel.TypeCall),
		"join-channel-1": testCallJoinChannel("join-channel-1", channel.TypeJoin),
	})
	ch, err := h.FindJoinChannel(ctx, testCallJoinCall())
	if err != nil || ch.ID != "join-channel-1" {
		t.Fatalf("expected the join channel, got: %v, err: %v", ch, err)
	}

	expectJoinLookup(ctx, m, []string{"call-channel-1"}, map[string]*channel.Channel{
		"call-channel-1": testCallJoinChannel("call-channel-1", channel.TypeCall),
	})
	if _, err := h.FindJoinChannel(ctx, testCallJoinCall()); !errors.Is(err, ErrJoinChannelNotFound) {
		t.Errorf("expected ErrJoinChannelNotFound, got: %v", err)
	}
}
