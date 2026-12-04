package activeflowhandler

import (
	"context"
	"fmt"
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
)

func Test_interpretOptions(t *testing.T) {
	tests := []struct {
		name string

		opt *action.OptionConnect

		expectOptions   interpret.Options
		expectRequested bool
	}{
		{
			name:            "no interpretation",
			opt:             &action.OptionConnect{},
			expectOptions:   interpret.Options{},
			expectRequested: false,
		},
		{
			name: "both languages",
			opt: &action.OptionConnect{
				InterpretOriginLanguage:        "en-US",
				InterpretPeerLanguage:          "es-ES",
				InterpretKeepOriginalAudio:     true,
				InterpretOriginalAttenuationDB: 18,
				InterpretProvider:              "elevenlabs",
				InterpretOriginVoiceID:         "voice-a",
				InterpretPeerVoiceID:           "voice-b",
			},
			expectOptions: interpret.Options{
				OriginLanguage: "en-US", PeerLanguage: "es-ES", KeepOriginalAudio: true, OriginalAttenuationDB: 18,
				Provider: "elevenlabs", OriginVoiceID: "voice-a", PeerVoiceID: "voice-b",
			},
			expectRequested: true,
		},
		{
			name:            "one language is still a request, the interpret-manager reports it as a failed session",
			opt:             &action.OptionConnect{InterpretPeerLanguage: "es-ES"},
			expectOptions:   interpret.Options{PeerLanguage: "es-ES"},
			expectRequested: true,
		},
		{
			name:            "voice only is not a request",
			opt:             &action.OptionConnect{InterpretOriginVoiceID: "voice-a"},
			expectOptions:   interpret.Options{OriginVoiceID: "voice-a"},
			expectRequested: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, requested := interpretOptions(tt.opt)
			if requested != tt.expectRequested {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectRequested, requested)
			}
			if res != tt.expectOptions {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectOptions, res)
			}
		})
	}
}

func Test_actionHandleInterpretStart(t *testing.T) {
	tests := []struct {
		name string

		af *activeflow.Activeflow

		responseErr error

		expectCall    bool
		expectOptions interpret.Options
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
						"origin_language":         "en-US",
						"peer_language":           "es-ES",
						"keep_original_audio":     true,
						"original_attenuation_db": 20,
						"provider":                "gcp",
						"origin_voice_id":         "en-US-Neural2-A",
						"peer_voice_id":           "es-ES-Neural2-B",
					},
				},
			},
			expectCall: true,
			expectOptions: interpret.Options{
				OriginLanguage: "en-US", PeerLanguage: "es-ES", KeepOriginalAudio: true, OriginalAttenuationDB: 20,
				Provider: "gcp", OriginVoiceID: "en-US-Neural2-A", PeerVoiceID: "es-ES-Neural2-B",
			},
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
					Option: map[string]any{"origin_language": "en-US", "peer_language": "es-ES"},
				},
			},
			responseErr:   fmt.Errorf("start failed"),
			expectCall:    true,
			expectOptions: interpret.Options{OriginLanguage: "en-US", PeerLanguage: "es-ES"},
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
				mockReq.EXPECT().InterpretV1InterpretCreate(ctx, tt.af.CustomerID, tt.af.ID, tt.af.ReferenceID, tt.expectOptions).Return(&interpret.Interpret{}, tt.responseErr)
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
	opts := interpret.Options{OriginLanguage: "en-US", PeerLanguage: "es-ES"}
	flowResp := &flow.Flow{Identity: commonidentity.Identity{ID: uuid.FromStringOrNil("6a1b3c4d-0000-4000-8000-000000000001"), CustomerID: testInterpretCustomerID}}

	mockReq.EXPECT().CallV1ConfbridgeCreate(ctx, af.CustomerID, af.ID, cmconfbridge.ReferenceTypeCall, af.ReferenceID, cmconfbridge.TypeConnect).Return(&cmconfbridge.Confbridge{Identity: commonidentity.Identity{ID: testInterpretConfbridgeID}}, nil)
	mockReq.EXPECT().InterpretV1InterpretCreateForConfbridge(gomock.Any(), af.CustomerID, af.ID, testInterpretConfbridgeID, af.ReferenceID, opts).Return(&interpret.Interpret{}, nil)
	mockReq.EXPECT().FlowV1FlowCreate(ctx, af.CustomerID, flow.TypeFlow, gomock.Any(), gomock.Any(), gomock.Any(), uuid.Nil, false).Return(flowResp, nil)
	mockReq.EXPECT().CallV1CallsCreate(ctx, flowResp.CustomerID, flowResp.ID, af.ReferenceID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), nil, nil).Return(nil, nil, fmt.Errorf("could not create"))
	mockReq.EXPECT().InterpretV1InterpretStopByConfbridge(ctx, testInterpretConfbridgeID).Return(&interpret.Interpret{}, nil)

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

	mockReq.EXPECT().InterpretV1InterpretCreateForConfbridge(gomock.Any(), af.CustomerID, af.ID, testInterpretConfbridgeID, af.ReferenceID, gomock.Any()).Return(nil, fmt.Errorf("rpc timeout"))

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

	mockReq.EXPECT().InterpretV1InterpretCreateForConfbridge(gomock.Any(), af.CustomerID, af.ID, testInterpretConfbridgeID, af.ReferenceID, gomock.Any()).
		DoAndReturn(func(_ context.Context, _, _, _, _ uuid.UUID, _ interpret.Options) (*interpret.Interpret, error) {
			<-release
			record("create")
			return &interpret.Interpret{}, nil
		})
	mockReq.EXPECT().InterpretV1InterpretStopByConfbridge(gomock.Any(), testInterpretConfbridgeID).
		DoAndReturn(func(_ context.Context, _ uuid.UUID) (*interpret.Interpret, error) {
			record("stop")
			return &interpret.Interpret{}, nil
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
