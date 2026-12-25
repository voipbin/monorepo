package activeflowhandler

import (
	"context"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	cmconfbridge "monorepo/bin-call-manager/models/confbridge"
	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"
	"monorepo/bin-flow-manager/models/flow"

	"monorepo/bin-interpret-manager/models/interpret"
)

var (
	testInterpretCustomerID   = uuid.FromStringOrNil("b4d3fb66-8795-11ec-997c-7f2786edbef2")
	testInterpretActiveflowID = uuid.FromStringOrNil("cfd0865a-093d-11f0-bdc8-87ff6a57d585")
	testInterpretCallID       = uuid.FromStringOrNil("01f28ffc-0c08-11ec-8b28-0f1dd70b3428")
	testInterpretConfbridgeID = uuid.FromStringOrNil("5d0e6b9c-7a1f-4c3a-9d2e-1f4a6c8b0e11")
	testInterpretRowID        = uuid.FromStringOrNil("7e2c4d6f-1a3b-4c5d-8e9f-0a1b2c3d4e5f")
)

func Test_interpretOptions(t *testing.T) {
	base := action.OptionConnect{
		InterpretOriginLanguage:        "en-US",
		InterpretPeerLanguage:          "es-ES",
		InterpretKeepOriginalAudio:     true,
		InterpretOriginalAttenuationDB: 18,
		InterpretProvider:              "elevenlabs",
		InterpretSTTProvider:           "moonshine",
	}
	with := func(speakers, originVoice, peerVoice string) *action.OptionConnect {
		o := base
		o.InterpretSpeakers = speakers
		o.InterpretOriginVoiceID = originVoice
		o.InterpretPeerVoiceID = peerVoice
		return &o
	}
	want := func(direction interpret.Direction, voiceID, peerVoiceID string) *interpret.Options {
		return &interpret.Options{
			Language: "en-US", PeerLanguage: "es-ES", KeepOriginalAudio: true, OriginalAttenuationDB: 18,
			Provider: "elevenlabs", STTProvider: "moonshine",
			Direction: direction, VoiceID: voiceID, PeerVoiceID: peerVoiceID,
		}
	}

	tests := []struct {
		name string

		opt *action.OptionConnect

		expectOrigin    *interpret.Options
		expectRequested bool
	}{
		{
			name: "no interpretation",
			opt:  &action.OptionConnect{},
		},
		{
			name:            "speakers empty is both with both voices",
			opt:             with("", "voice-a", "voice-b"),
			expectOrigin:    want(interpret.DirectionBoth, "voice-a", "voice-b"),
			expectRequested: true,
		},
		{
			name:            "speakers both with both voices",
			opt:             with(action.InterpretSpeakersBoth, "voice-a", "voice-b"),
			expectOrigin:    want(interpret.DirectionBoth, "voice-a", "voice-b"),
			expectRequested: true,
		},
		{
			name:            "speakers both without voices",
			opt:             with(action.InterpretSpeakersBoth, "", ""),
			expectOrigin:    want(interpret.DirectionBoth, "", ""),
			expectRequested: true,
		},
		{
			name:            "speakers both with the origin voice only",
			opt:             with(action.InterpretSpeakersBoth, "voice-a", ""),
			expectOrigin:    want(interpret.DirectionBoth, "voice-a", ""),
			expectRequested: true,
		},
		{
			name:            "speakers origin is out and sends only the peer voice",
			opt:             with(action.InterpretSpeakersOrigin, "voice-a", "voice-b"),
			expectOrigin:    want(interpret.DirectionOut, "", "voice-b"),
			expectRequested: true,
		},
		{
			name:            "speakers origin with the origin voice only sends no voice",
			opt:             with(action.InterpretSpeakersOrigin, "voice-a", ""),
			expectOrigin:    want(interpret.DirectionOut, "", ""),
			expectRequested: true,
		},
		{
			name:            "speakers peer is in and sends only the origin voice",
			opt:             with(action.InterpretSpeakersPeer, "voice-a", "voice-b"),
			expectOrigin:    want(interpret.DirectionIn, "voice-a", ""),
			expectRequested: true,
		},
		{
			name:            "speakers peer with the peer voice only sends no voice",
			opt:             with(action.InterpretSpeakersPeer, "", "voice-b"),
			expectOrigin:    want(interpret.DirectionIn, "", ""),
			expectRequested: true,
		},
		{
			name:            "unknown speakers is a start failure: a session without languages",
			opt:             with("everyone", "voice-a", "voice-b"),
			expectOrigin:    &interpret.Options{},
			expectRequested: true,
		},
		{
			name: "one language is still a request, the interpret-manager reports it as a failed session",
			opt:  &action.OptionConnect{InterpretPeerLanguage: "es-ES"},
			expectOrigin: &interpret.Options{
				PeerLanguage: "es-ES", Direction: interpret.DirectionBoth,
			},
			expectRequested: true,
		},
		{
			name: "voice only is not a request",
			opt:  &action.OptionConnect{InterpretOriginVoiceID: "voice-a"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			origin, requested := interpretOptions(tt.opt)
			if requested != tt.expectRequested {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectRequested, requested)
			}
			if !reflect.DeepEqual(origin, tt.expectOrigin) {
				t.Errorf("Wrong origin.\nexpect: %v\ngot: %v", tt.expectOrigin, origin)
			}
		})
	}
}

func Test_actionHandleInterpretStart(t *testing.T) {
	tests := []struct {
		name string

		af *activeflow.Activeflow

		responseErr error
		responseRow *interpret.Interpret

		expectCall    bool
		expectOptions interpret.Options
		expectStopID  uuid.UUID
		expectError   bool
	}{
		{
			name: "normal",
			af: &activeflow.Activeflow{
				Identity:      commonidentity.Identity{ID: testInterpretActiveflowID, CustomerID: testInterpretCustomerID},
				ReferenceType: activeflow.ReferenceTypeCall,
				ReferenceID:   testInterpretCallID,
				CurrentAction: action.Action{
					Type: action.TypeInterpretStart,
					Option: map[string]any{
						"language":                "en-US",
						"peer_language":           "es-ES",
						"keep_original_audio":     true,
						"original_attenuation_db": 20,
						"provider":                "gcp",
						"peer_voice_id":           "es-ES-Neural2-B",
					},
				},
			},
			expectCall: true,
			expectOptions: interpret.Options{
				Language: "en-US", PeerLanguage: "es-ES", KeepOriginalAudio: true, OriginalAttenuationDB: 20,
				Provider: "gcp", PeerVoiceID: "es-ES-Neural2-B",
			},
		},
		{
			name: "direction in and voice id are passed and the matching row is kept",
			af: &activeflow.Activeflow{
				Identity:      commonidentity.Identity{ID: testInterpretActiveflowID, CustomerID: testInterpretCustomerID},
				ReferenceType: activeflow.ReferenceTypeCall,
				ReferenceID:   testInterpretCallID,
				CurrentAction: action.Action{
					Type:   action.TypeInterpretStart,
					Option: map[string]any{"language": "en-US", "peer_language": "es-ES", "direction": "in", "voice_id": "voice-a"},
				},
			},
			responseRow: &interpret.Interpret{Direction: interpret.DirectionIn},
			expectCall:  true,
			expectOptions: interpret.Options{
				Language: "en-US", PeerLanguage: "es-ES", Direction: interpret.DirectionIn, VoiceID: "voice-a",
			},
		},
		{
			name: "no direction requested and an empty row direction match as out",
			af: &activeflow.Activeflow{
				Identity:      commonidentity.Identity{ID: testInterpretActiveflowID, CustomerID: testInterpretCustomerID},
				ReferenceType: activeflow.ReferenceTypeCall,
				ReferenceID:   testInterpretCallID,
				CurrentAction: action.Action{
					Type:   action.TypeInterpretStart,
					Option: map[string]any{"language": "en-US", "peer_language": "es-ES"},
				},
			},
			responseRow:   &interpret.Interpret{Direction: interpret.DirectionOut},
			expectCall:    true,
			expectOptions: interpret.Options{Language: "en-US", PeerLanguage: "es-ES"},
		},
		{
			name: "a row with another direction is stopped and the action fails",
			af: &activeflow.Activeflow{
				Identity:      commonidentity.Identity{ID: testInterpretActiveflowID, CustomerID: testInterpretCustomerID},
				ReferenceType: activeflow.ReferenceTypeCall,
				ReferenceID:   testInterpretCallID,
				CurrentAction: action.Action{
					Type:   action.TypeInterpretStart,
					Option: map[string]any{"language": "en-US", "peer_language": "es-ES", "direction": "both"},
				},
			},
			responseRow: &interpret.Interpret{
				Identity:  commonidentity.Identity{ID: testInterpretRowID},
				Direction: interpret.DirectionOut,
			},
			expectCall:    true,
			expectOptions: interpret.Options{Language: "en-US", PeerLanguage: "es-ES", Direction: interpret.DirectionBoth},
			expectStopID:  testInterpretRowID,
			expectError:   true,
		},
		{
			name: "not a call activeflow",
			af: &activeflow.Activeflow{
				Identity:      commonidentity.Identity{ID: testInterpretActiveflowID, CustomerID: testInterpretCustomerID},
				ReferenceType: activeflow.ReferenceTypeNone,
				CurrentAction: action.Action{Type: action.TypeInterpretStart},
			},
		},
		{
			name: "request error is returned to the caller",
			af: &activeflow.Activeflow{
				Identity:      commonidentity.Identity{ID: testInterpretActiveflowID, CustomerID: testInterpretCustomerID},
				ReferenceType: activeflow.ReferenceTypeCall,
				ReferenceID:   testInterpretCallID,
				CurrentAction: action.Action{
					Type:   action.TypeInterpretStart,
					Option: map[string]any{"language": "en-US", "peer_language": "es-ES"},
				},
			},
			responseErr:   fmt.Errorf("start failed"),
			expectCall:    true,
			expectOptions: interpret.Options{Language: "en-US", PeerLanguage: "es-ES"},
			expectError:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &activeflowHandler{reqHandler: mockReq}
			ctx := context.Background()

			if tt.expectCall {
				row := tt.responseRow
				if row == nil {
					row = &interpret.Interpret{}
				}
				mockReq.EXPECT().InterpretV1InterpretCreate(ctx, tt.af.CustomerID, tt.af.ID, tt.af.ReferenceID, tt.expectOptions).Return(row, tt.responseErr)
			}
			if tt.expectStopID != uuid.Nil {
				mockReq.EXPECT().InterpretV1InterpretStop(ctx, tt.expectStopID).Return(&interpret.Interpret{}, nil)
			}

			err := h.actionHandleInterpretStart(ctx, tt.af)
			if (err != nil) != tt.expectError {
				t.Errorf("Wrong match. expect error: %v, got: %v", tt.expectError, err)
			}
		})
	}
}

func Test_actionHandleInterpretStop(t *testing.T) {
	tests := []struct {
		name string

		referenceType activeflow.ReferenceType
		responseErr   error

		expectCall  bool
		expectError bool
	}{
		{name: "normal", referenceType: activeflow.ReferenceTypeCall, expectCall: true},
		{name: "not a call activeflow", referenceType: activeflow.ReferenceTypeNone},
		{name: "request error", referenceType: activeflow.ReferenceTypeCall, responseErr: fmt.Errorf("not found"), expectCall: true, expectError: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &activeflowHandler{reqHandler: mockReq}
			ctx := context.Background()

			af := &activeflow.Activeflow{
				Identity:      commonidentity.Identity{ID: testInterpretActiveflowID, CustomerID: testInterpretCustomerID},
				ReferenceType: tt.referenceType,
				ReferenceID:   testInterpretCallID,
			}
			if tt.expectCall {
				mockReq.EXPECT().InterpretV1InterpretStopByCall(ctx, testInterpretCallID).Return(&interpret.Interpret{}, tt.responseErr)
			}

			err := h.actionHandleInterpretStop(ctx, af)
			if (err != nil) != tt.expectError {
				t.Errorf("Wrong match. expect error: %v, got: %v", tt.expectError, err)
			}
		})
	}
}

// Test_actionHandleConnect_interpretAborted pins the connect contract: the interpretation is created
// right after the confbridge, and a connect that fails later stops it.
func Test_actionHandleConnect_interpretAborted(t *testing.T) {
	origRun := runInterpretAsync
	runInterpretAsync = func(fn func()) { fn() }
	defer func() { runInterpretAsync = origRun }()

	mc := gomock.NewController(t)
	defer mc.Finish()

	mockReq := requesthandler.NewMockRequestHandler(mc)
	mockUtil := utilhandler.NewMockUtilHandler(mc)
	h := &activeflowHandler{reqHandler: mockReq, utilHandler: mockUtil}
	ctx := context.Background()

	af := &activeflow.Activeflow{
		Identity:      commonidentity.Identity{ID: testInterpretActiveflowID, CustomerID: testInterpretCustomerID},
		ReferenceType: activeflow.ReferenceTypeCall,
		ReferenceID:   testInterpretCallID,
		CurrentAction: action.Action{
			ID:   uuid.FromStringOrNil("0737bd5c-0c08-11ec-9ba8-3bc700c21fd4"),
			Type: action.TypeConnect,
			Option: map[string]any{
				"destinations":              []map[string]any{{"type": commonaddress.TypeTel, "target": "+821100000001"}},
				"interpret_origin_language": "en-US",
				"interpret_peer_language":   "es-ES",
			},
		},
	}
	originOpts := &interpret.Options{Language: "en-US", PeerLanguage: "es-ES", Direction: interpret.DirectionBoth}
	flowResp := &flow.Flow{Identity: commonidentity.Identity{ID: uuid.FromStringOrNil("6a1b3c4d-0000-4000-8000-000000000001"), CustomerID: testInterpretCustomerID}}

	mockReq.EXPECT().CallV1ConfbridgeCreate(ctx, af.CustomerID, af.ID, cmconfbridge.ReferenceTypeCall, af.ReferenceID, cmconfbridge.TypeConnect).Return(&cmconfbridge.Confbridge{Identity: commonidentity.Identity{ID: testInterpretConfbridgeID}}, nil)
	mockReq.EXPECT().InterpretV1InterpretCreateForConfbridge(gomock.Any(), af.CustomerID, af.ID, testInterpretConfbridgeID, af.ReferenceID, originOpts, nil).Return([]*interpret.Interpret{{CallID: af.ReferenceID, Direction: interpret.DirectionBoth}}, nil)
	mockReq.EXPECT().FlowV1FlowCreate(ctx, af.CustomerID, flow.TypeFlow, gomock.Any(), gomock.Any(), gomock.Any(), uuid.Nil, false).Return(flowResp, nil)
	mockReq.EXPECT().CallV1CallsCreate(ctx, flowResp.CustomerID, flowResp.ID, af.ReferenceID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), nil, nil, 0).Return(nil, nil, fmt.Errorf("could not create"))
	mockReq.EXPECT().InterpretV1InterpretStopByConfbridge(ctx, testInterpretConfbridgeID).Return([]*interpret.Interpret{{}}, nil)

	if err := h.actionHandleConnect(ctx, af); err == nil {
		t.Errorf("Wrong match. expect: error, got: nil")
	}
}

// Test_connectInterpretStart_createError verifies that a failed interpretation request is only logged.
func Test_connectInterpretStart_createError(t *testing.T) {
	origRun := runInterpretAsync
	runInterpretAsync = func(fn func()) { fn() }
	defer func() { runInterpretAsync = origRun }()

	mc := gomock.NewController(t)
	defer mc.Finish()

	mockReq := requesthandler.NewMockRequestHandler(mc)
	h := &activeflowHandler{reqHandler: mockReq}

	af := &activeflow.Activeflow{Identity: commonidentity.Identity{ID: testInterpretActiveflowID, CustomerID: testInterpretCustomerID}, ReferenceID: testInterpretCallID}
	opt := &action.OptionConnect{InterpretOriginLanguage: "en-US", InterpretPeerLanguage: "es-ES"}

	mockReq.EXPECT().InterpretV1InterpretCreateForConfbridge(gomock.Any(), af.CustomerID, af.ID, testInterpretConfbridgeID, af.ReferenceID, gomock.Any(), nil).Return(nil, fmt.Errorf("rpc timeout"))

	if created := h.connectInterpretStart(context.Background(), af, testInterpretConfbridgeID, opt); created == nil {
		t.Errorf("Wrong match. expect: true, got: false")
	}

	// no request without a language
	if created := h.connectInterpretStart(context.Background(), af, testInterpretConfbridgeID, &action.OptionConnect{}); created != nil {
		t.Errorf("Wrong match. expect: false, got: true")
	}
}

// Test_connectInterpretAbort_waitsForCreate verifies that the stop of a failed connect is sent after the
// creation that is still running, so that the created session is not left on the failed connect.
func Test_connectInterpretAbort_waitsForCreate(t *testing.T) {
	origRun := runInterpretAsync
	runInterpretAsync = func(fn func()) { go fn() }
	defer func() { runInterpretAsync = origRun }()

	mc := gomock.NewController(t)
	defer mc.Finish()

	mockReq := requesthandler.NewMockRequestHandler(mc)
	h := &activeflowHandler{reqHandler: mockReq}

	af := &activeflow.Activeflow{Identity: commonidentity.Identity{ID: testInterpretActiveflowID, CustomerID: testInterpretCustomerID}, ReferenceID: testInterpretCallID}
	opt := &action.OptionConnect{InterpretOriginLanguage: "en-US", InterpretPeerLanguage: "es-ES"}

	release := make(chan struct{})
	var order []string
	var mu sync.Mutex
	record := func(v string) {
		mu.Lock()
		defer mu.Unlock()
		order = append(order, v)
	}

	mockReq.EXPECT().InterpretV1InterpretCreateForConfbridge(gomock.Any(), af.CustomerID, af.ID, testInterpretConfbridgeID, af.ReferenceID, gomock.Any(), nil).
		DoAndReturn(func(_ context.Context, _, _, _, _ uuid.UUID, _, _ *interpret.Options) ([]*interpret.Interpret, error) {
			<-release
			record("create")
			return []*interpret.Interpret{{CallID: af.ReferenceID, Direction: interpret.DirectionBoth}}, nil
		})
	mockReq.EXPECT().InterpretV1InterpretStopByConfbridge(gomock.Any(), testInterpretConfbridgeID).
		DoAndReturn(func(_ context.Context, _ uuid.UUID) ([]*interpret.Interpret, error) {
			record("stop")
			return []*interpret.Interpret{{}}, nil
		})

	created := h.connectInterpretStart(context.Background(), af, testInterpretConfbridgeID, opt)
	if created == nil {
		t.Fatalf("Wrong match. expect: a channel, got: nil")
	}

	finished := make(chan struct{})
	go func() {
		h.connectInterpretAbort(context.Background(), testInterpretConfbridgeID, created)
		close(finished)
	}()

	time.Sleep(50 * time.Millisecond)
	close(release)
	<-finished

	if len(order) != 2 || order[0] != "create" || order[1] != "stop" {
		t.Errorf("Wrong match. expect: [create stop], got: %v", order)
	}
}

// Test_connectInterpretStart_postCheck verifies the fail closed check of the created row: a row with another
// direction or call than requested is stopped by the confbridge, a matching row is left alone.
func Test_connectInterpretStart_postCheck(t *testing.T) {
	otherCallID := uuid.FromStringOrNil("9a8b7c6d-5e4f-4a3b-8c2d-1e0f9a8b7c6d")

	tests := []struct {
		name string

		speakers string
		rows     []*interpret.Interpret

		expectDirection interpret.Direction
		expectStop      bool
	}{
		{
			name:            "both and a both row",
			speakers:        "both",
			rows:            []*interpret.Interpret{{CallID: testInterpretCallID, Direction: interpret.DirectionBoth}},
			expectDirection: interpret.DirectionBoth,
		},
		{
			name:            "origin and an out row",
			speakers:        "origin",
			rows:            []*interpret.Interpret{{CallID: testInterpretCallID, Direction: interpret.DirectionOut}},
			expectDirection: interpret.DirectionOut,
		},
		{
			name:            "origin and a row of the previous image with an empty direction",
			speakers:        "origin",
			rows:            []*interpret.Interpret{{CallID: testInterpretCallID}},
			expectDirection: interpret.DirectionOut,
		},
		{
			name:            "peer and an in row",
			speakers:        "peer",
			rows:            []*interpret.Interpret{{CallID: testInterpretCallID, Direction: interpret.DirectionIn}},
			expectDirection: interpret.DirectionIn,
		},
		{
			name:            "peer and an out row from a stale interpret-manager is stopped",
			speakers:        "peer",
			rows:            []*interpret.Interpret{{CallID: testInterpretCallID, Direction: interpret.DirectionOut}},
			expectDirection: interpret.DirectionIn,
			expectStop:      true,
		},
		{
			name:            "both and an empty direction row is stopped",
			speakers:        "both",
			rows:            []*interpret.Interpret{{CallID: testInterpretCallID}},
			expectDirection: interpret.DirectionBoth,
			expectStop:      true,
		},
		{
			name:            "a row of another call is stopped",
			speakers:        "origin",
			rows:            []*interpret.Interpret{{CallID: otherCallID, Direction: interpret.DirectionOut}},
			expectDirection: interpret.DirectionOut,
			expectStop:      true,
		},
		{
			name:            "two rows from an old input are stopped",
			speakers:        "both",
			rows:            []*interpret.Interpret{{CallID: testInterpretCallID, Direction: interpret.DirectionOut}, {CallID: otherCallID, Direction: interpret.DirectionOut}},
			expectDirection: interpret.DirectionBoth,
			expectStop:      true,
		},
		{
			name:            "no row is nothing to stop",
			speakers:        "both",
			expectDirection: interpret.DirectionBoth,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			origRun := runInterpretAsync
			runInterpretAsync = func(fn func()) { fn() }
			defer func() { runInterpretAsync = origRun }()

			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &activeflowHandler{reqHandler: mockReq}

			af := &activeflow.Activeflow{Identity: commonidentity.Identity{ID: testInterpretActiveflowID, CustomerID: testInterpretCustomerID}, ReferenceID: testInterpretCallID}
			opt := &action.OptionConnect{InterpretOriginLanguage: "en-US", InterpretPeerLanguage: "es-ES", InterpretSpeakers: tt.speakers}

			mockReq.EXPECT().InterpretV1InterpretCreateForConfbridge(gomock.Any(), af.CustomerID, af.ID, testInterpretConfbridgeID, af.ReferenceID,
				gomock.Cond(func(x any) bool {
					o, ok := x.(*interpret.Options)
					return ok && o.Direction == tt.expectDirection
				}), nil).Return(tt.rows, nil)
			if tt.expectStop {
				mockReq.EXPECT().InterpretV1InterpretStopByConfbridge(gomock.Any(), testInterpretConfbridgeID).Return(tt.rows, nil)
			}

			if created := h.connectInterpretStart(context.Background(), af, testInterpretConfbridgeID, opt); created == nil {
				t.Fatalf("Wrong match. expect: a channel, got: nil")
			}
		})
	}
}
