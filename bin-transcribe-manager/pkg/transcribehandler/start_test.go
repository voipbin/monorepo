package transcribehandler

import (
	"context"
	stderrors "errors"
	"reflect"
	"testing"

	cmcall "monorepo/bin-call-manager/models/call"
	cmconfbridge "monorepo/bin-call-manager/models/confbridge"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"

	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-transcribe-manager/models/streaming"
	"monorepo/bin-transcribe-manager/models/transcribe"
	"monorepo/bin-transcribe-manager/models/transcript"
	"monorepo/bin-transcribe-manager/pkg/dbhandler"
	"monorepo/bin-transcribe-manager/pkg/streaminghandler"
	"monorepo/bin-transcribe-manager/pkg/transcripthandler"
)

func Test_Start_referencetype_call(t *testing.T) {

	tests := []struct {
		name string

		customerID    uuid.UUID
		activeflowID  uuid.UUID
		onEndFlowID   uuid.UUID
		referenceType transcribe.ReferenceType
		referenceID   uuid.UUID
		language      string
		direction     transcribe.Direction
		provider      transcribe.Provider

		responseCall       *cmcall.Call
		responseUUID       uuid.UUID
		responseStreamings []*streaming.Streaming
		responseTranscribe *transcribe.Transcribe

		expectTranscribe *transcribe.Transcribe
		expectRes        *transcribe.Transcribe
	}{
		{
			name: "normal",

			customerID:    uuid.FromStringOrNil("0e259c1c-8211-11ed-a907-5bf5bd61fa6a"),
			activeflowID:  uuid.FromStringOrNil("6d6d22b6-0924-11f0-aed1-73724fe094ac"),
			onEndFlowID:   uuid.FromStringOrNil("6d9af948-0924-11f0-9f13-cb27276eae80"),
			referenceType: transcribe.ReferenceTypeCall,
			referenceID:   uuid.FromStringOrNil("0e5ecd0c-8211-11ed-9c0a-4fa1d29f93c2"),
			language:      "en-US",
			direction:     transcribe.DirectionBoth,
			provider:      transcribe.ProviderEmpty,

			responseCall: &cmcall.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("0e5ecd0c-8211-11ed-9c0a-4fa1d29f93c2"),
				},
				Status:   cmcall.StatusProgressing,
				TMDelete: nil,
			},
			responseUUID: uuid.FromStringOrNil("a4b155b6-9875-11ed-9117-1f7140765600"),
			responseStreamings: []*streaming.Streaming{
				{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("049c01c4-9876-11ed-968a-0f8060a7f327"),
					},
				},
				{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("0b7ca494-9876-11ed-8927-3b1f974a4122"),
					},
				},
			},
			responseTranscribe: &transcribe.Transcribe{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("5241c614-8216-11ed-9e05-ab1368296bbd"),
				},
			},

			expectTranscribe: &transcribe.Transcribe{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("a4b155b6-9875-11ed-9117-1f7140765600"),
					CustomerID: uuid.FromStringOrNil("0e259c1c-8211-11ed-a907-5bf5bd61fa6a"),
				},
				ActiveflowID:  uuid.FromStringOrNil("6d6d22b6-0924-11f0-aed1-73724fe094ac"),
				OnEndFlowID:   uuid.FromStringOrNil("6d9af948-0924-11f0-9f13-cb27276eae80"),
				ReferenceType: transcribe.ReferenceTypeCall,
				ReferenceID:   uuid.FromStringOrNil("0e5ecd0c-8211-11ed-9c0a-4fa1d29f93c2"),
				Status:        transcribe.StatusProgressing,
				Language:      "en-US",
				Direction:     transcribe.DirectionBoth,
				Provider:      transcribe.ProviderEmpty,
				StreamingIDs: []uuid.UUID{
					uuid.FromStringOrNil("049c01c4-9876-11ed-968a-0f8060a7f327"),
					uuid.FromStringOrNil("0b7ca494-9876-11ed-8927-3b1f974a4122"),
				},
			},
			expectRes: &transcribe.Transcribe{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("5241c614-8216-11ed-9e05-ab1368296bbd"),
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockUtil := utilhandler.NewMockUtilHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockTranscript := transcripthandler.NewMockTranscriptHandler(mc)
			mockStreaming := streaminghandler.NewMockStreamingHandler(mc)

			h := &transcribeHandler{
				utilHandler:       mockUtil,
				reqHandler:        mockReq,
				db:                mockDB,
				notifyHandler:     mockNotify,
				transcriptHandler: mockTranscript,
				streamingHandler:  mockStreaming,
			}

			ctx := context.Background()

			mockReq.EXPECT().CallV1CallGet(ctx, tt.referenceID).Return(tt.responseCall, nil)

			// streaming start
			mockUtil.EXPECT().UUIDCreate().Return(tt.responseUUID)

			// duplicate check finds nothing
			mockDB.EXPECT().TranscribeList(ctx, uint64(1), "", gomock.Any()).Return([]*transcribe.Transcribe{}, nil)

			if tt.direction == transcribe.DirectionBoth {
				mockStreaming.EXPECT().Start(ctx, tt.customerID, tt.responseUUID, tt.referenceType, tt.referenceID, tt.language, transcript.DirectionIn, tt.provider).Return(tt.responseStreamings[0], nil)
				mockStreaming.EXPECT().Start(ctx, tt.customerID, tt.responseUUID, tt.referenceType, tt.referenceID, tt.language, transcript.DirectionOut, tt.provider).Return(tt.responseStreamings[1], nil)
			} else {
				mockStreaming.EXPECT().Start(ctx, tt.customerID, tt.responseUUID, tt.referenceType, tt.referenceID, tt.language, tt.direction, tt.provider).Return(tt.responseStreamings[0], nil)
			}

			// create
			mockDB.EXPECT().TranscribeCreate(ctx, tt.expectTranscribe).Return(nil)
			mockDB.EXPECT().TranscribeGet(ctx, gomock.Any()).Return(tt.responseTranscribe, nil)
			mockReq.EXPECT().FlowV1VariableSetVariable(ctx, tt.activeflowID, gomock.Any()).Return(nil)
			mockNotify.EXPECT().PublishWebhookEvent(ctx, gomock.Any(), gomock.Any(), gomock.Any())

			res, err := h.Start(ctx, uuid.Nil, tt.customerID, tt.activeflowID, tt.onEndFlowID, tt.referenceType, tt.referenceID, tt.language, tt.direction, tt.provider, false)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_isValidReference(t *testing.T) {

	tests := []struct {
		name string

		referenceType transcribe.ReferenceType
		referenceID   uuid.UUID

		responseCall       *cmcall.Call
		responseConfbridge *cmconfbridge.Confbridge

		expectRes bool
	}{
		{
			name: "reference type call",

			referenceType: transcribe.ReferenceTypeCall,
			referenceID:   uuid.FromStringOrNil("918c6c26-98ae-11ed-8a80-a703c7717d9a"),

			responseCall: &cmcall.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("918c6c26-98ae-11ed-8a80-a703c7717d9a"),
				},
				Status:   cmcall.StatusProgressing,
				TMDelete: nil,
			},

			expectRes: true,
		},
		{
			name: "reference type confbridge",

			referenceType: transcribe.ReferenceTypeConfbridge,
			referenceID:   uuid.FromStringOrNil("915fe2c8-98ae-11ed-8b05-bf167f4d8651"),

			responseConfbridge: &cmconfbridge.Confbridge{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("915fe2c8-98ae-11ed-8b05-bf167f4d8651"),
				},
				TMDelete: nil,
			},

			expectRes: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockUtil := utilhandler.NewMockUtilHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockTranscript := transcripthandler.NewMockTranscriptHandler(mc)
			mockStreaming := streaminghandler.NewMockStreamingHandler(mc)

			h := &transcribeHandler{
				utilHandler:       mockUtil,
				reqHandler:        mockReq,
				db:                mockDB,
				notifyHandler:     mockNotify,
				transcriptHandler: mockTranscript,
				streamingHandler:  mockStreaming,
			}

			ctx := context.Background()

			switch tt.referenceType {
			case transcribe.ReferenceTypeCall:
				mockReq.EXPECT().CallV1CallGet(ctx, tt.referenceID).Return(tt.responseCall, nil)

			case transcribe.ReferenceTypeConfbridge:
				mockReq.EXPECT().CallV1ConfbridgeGet(ctx, tt.referenceID).Return(tt.responseConfbridge, nil)
			}

			res := h.isValidReference(ctx, tt.referenceType, tt.referenceID)
			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_startLive(t *testing.T) {

	tests := []struct {
		name string

		customerID    uuid.UUID
		activeflowID  uuid.UUID
		onEndFlowID   uuid.UUID
		referenceType transcribe.ReferenceType
		referenceID   uuid.UUID
		language      string
		direction     transcribe.Direction
		provider      transcribe.Provider

		responseUUID       uuid.UUID
		responseStreamings []*streaming.Streaming
		responseTranscribe *transcribe.Transcribe

		expectRes *transcribe.Transcribe
	}{
		{
			name: "normal",

			customerID:    uuid.FromStringOrNil("469b200c-8786-11ec-bd4f-bb7ae5541d57"),
			activeflowID:  uuid.FromStringOrNil("6dc457de-0924-11f0-9360-739df5241a77"),
			onEndFlowID:   uuid.FromStringOrNil("6df2b30e-0924-11f0-9350-cf73077f53bd"),
			referenceType: transcribe.ReferenceTypeCall,
			referenceID:   uuid.FromStringOrNil("47b30720-8786-11ec-ac47-f37c07bbbef5"),
			language:      "en-US",
			direction:     transcribe.DirectionBoth,
			provider:      transcribe.ProviderEmpty,

			responseUUID: uuid.FromStringOrNil("ad23290c-9877-11ed-8d54-07172f870dfb"),
			responseStreamings: []*streaming.Streaming{
				{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("d01d68a0-9877-11ed-b51e-072b2ebe66d1"),
					},
				},
				{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("d0462556-9877-11ed-a96d-534363ee9536"),
					},
				},
			},
			responseTranscribe: &transcribe.Transcribe{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("49a3529c-8786-11ec-928e-bb8e9b925697"),
				},
			},

			expectRes: &transcribe.Transcribe{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("49a3529c-8786-11ec-928e-bb8e9b925697"),
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockUtil := utilhandler.NewMockUtilHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockTranscript := transcripthandler.NewMockTranscriptHandler(mc)
			mockStreaming := streaminghandler.NewMockStreamingHandler(mc)

			h := &transcribeHandler{
				utilHandler:       mockUtil,
				reqHandler:        mockReq,
				db:                mockDB,
				notifyHandler:     mockNotify,
				transcriptHandler: mockTranscript,
				streamingHandler:  mockStreaming,
			}

			ctx := context.Background()

			// duplicate check finds nothing
			mockDB.EXPECT().TranscribeList(ctx, uint64(1), "", gomock.Any()).Return([]*transcribe.Transcribe{}, nil)

			// create
			mockDB.EXPECT().TranscribeCreate(ctx, gomock.Any()).Return(nil)
			mockDB.EXPECT().TranscribeGet(ctx, gomock.Any()).Return(tt.responseTranscribe, nil)
			mockReq.EXPECT().FlowV1VariableSetVariable(ctx, tt.activeflowID, gomock.Any()).Return(nil)
			mockNotify.EXPECT().PublishWebhookEvent(ctx, tt.responseTranscribe.CustomerID, transcribe.EventTypeTranscribeCreated, tt.responseTranscribe)

			if tt.direction == transcribe.DirectionBoth {
				mockStreaming.EXPECT().Start(ctx, tt.customerID, tt.responseUUID, tt.referenceType, tt.referenceID, tt.language, transcript.DirectionIn, tt.provider).Return(tt.responseStreamings[0], nil)
				mockStreaming.EXPECT().Start(ctx, tt.customerID, tt.responseUUID, tt.referenceType, tt.referenceID, tt.language, transcript.DirectionOut, tt.provider).Return(tt.responseStreamings[1], nil)
			} else {
				mockStreaming.EXPECT().Start(ctx, tt.customerID, tt.responseUUID, tt.referenceType, tt.referenceID, tt.language, tt.direction, tt.provider).Return(tt.responseStreamings[0], nil)
			}

			res, err := h.startLive(ctx, tt.responseUUID, tt.customerID, tt.activeflowID, tt.onEndFlowID, tt.referenceType, tt.referenceID, tt.language, tt.direction, tt.provider)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
			}

		})
	}
}

func Test_startLive_duplicate_rejected(t *testing.T) {

	tests := []struct {
		name string

		customerID    uuid.UUID
		activeflowID  uuid.UUID
		onEndFlowID   uuid.UUID
		referenceType transcribe.ReferenceType
		referenceID   uuid.UUID
		language      string
		direction     transcribe.Direction
		provider      transcribe.Provider

		responseExisting []*transcribe.Transcribe
	}{
		{
			name: "existing progressing transcribe rejects duplicate start",

			customerID:    uuid.FromStringOrNil("469b200c-8786-11ec-bd4f-bb7ae5541d57"),
			activeflowID:  uuid.FromStringOrNil("6dc457de-0924-11f0-9360-739df5241a77"),
			onEndFlowID:   uuid.FromStringOrNil("6df2b30e-0924-11f0-9350-cf73077f53bd"),
			referenceType: transcribe.ReferenceTypeCall,
			referenceID:   uuid.FromStringOrNil("47b30720-8786-11ec-ac47-f37c07bbbef5"),
			language:      "en-US",
			direction:     transcribe.DirectionBoth,
			provider:      transcribe.ProviderEmpty,

			responseExisting: []*transcribe.Transcribe{
				{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("49a3529c-8786-11ec-928e-bb8e9b925697"),
					},
					Status: transcribe.StatusProgressing,
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockDB := dbhandler.NewMockDBHandler(mc)

			h := &transcribeHandler{
				db: mockDB,
			}

			ctx := context.Background()

			// exact-match the duplicate-check filters: if any scoping key
			// (customer_id, language, status) is dropped from dupFilters,
			// this test must fail — that scoping is what keeps ai-manager's
			// IDAIManager-owned summary transcribes and other-language
			// sessions coexisting.
			expectFilters := map[transcribe.Field]any{
				transcribe.FieldCustomerID:  tt.customerID,
				transcribe.FieldReferenceID: tt.referenceID,
				transcribe.FieldLanguage:    tt.language,
				transcribe.FieldStatus:      transcribe.StatusProgressing,
				transcribe.FieldDeleted:     false,
			}
			mockDB.EXPECT().TranscribeList(ctx, uint64(1), "", expectFilters).Return(tt.responseExisting, nil)

			res, err := h.startLive(ctx, uuid.FromStringOrNil("ad23290c-9877-11ed-8d54-07172f870dfb"), tt.customerID, tt.activeflowID, tt.onEndFlowID, tt.referenceType, tt.referenceID, tt.language, tt.direction, tt.provider)
			if err == nil {
				t.Errorf("Wrong match. expect: error, got: ok. res: %v", res)
			}

			var ve *cerrors.VoipbinError
			if !stderrors.As(err, &ve) {
				t.Errorf("Wrong error type. expect: VoipbinError, got: %T", err)
			} else if ve.Status != cerrors.StatusAlreadyExists {
				t.Errorf("Wrong status. expect: %s, got: %s", cerrors.StatusAlreadyExists, ve.Status)
			}
		})
	}
}

func Test_startLive_different_language_coexists(t *testing.T) {
	// Positive coexistence guard: a progressing transcribe in ANOTHER
	// language must NOT block a new start — the duplicate check is scoped
	// per customer+reference+language. The dup-check List (exact-matched on
	// the requested ja-JP) returns empty even though an en-US session
	// exists, and the start proceeds normally.
	customerID := uuid.FromStringOrNil("469b200c-8786-11ec-bd4f-bb7ae5541d57")
	activeflowID := uuid.FromStringOrNil("6dc457de-0924-11f0-9360-739df5241a77")
	onEndFlowID := uuid.FromStringOrNil("6df2b30e-0924-11f0-9350-cf73077f53bd")
	referenceID := uuid.FromStringOrNil("47b30720-8786-11ec-ac47-f37c07bbbef5")
	responseUUID := uuid.FromStringOrNil("ad23290c-9877-11ed-8d54-07172f870dfb")
	responseTranscribe := &transcribe.Transcribe{
		Identity: commonidentity.Identity{
			ID: uuid.FromStringOrNil("49a3529c-8786-11ec-928e-bb8e9b925697"),
		},
	}

	mc := gomock.NewController(t)
	defer mc.Finish()

	mockReq := requesthandler.NewMockRequestHandler(mc)
	mockDB := dbhandler.NewMockDBHandler(mc)
	mockNotify := notifyhandler.NewMockNotifyHandler(mc)
	mockStreaming := streaminghandler.NewMockStreamingHandler(mc)

	h := &transcribeHandler{
		reqHandler:       mockReq,
		db:               mockDB,
		notifyHandler:    mockNotify,
		streamingHandler: mockStreaming,
	}

	ctx := context.Background()

	expectFilters := map[transcribe.Field]any{
		transcribe.FieldCustomerID:  customerID,
		transcribe.FieldReferenceID: referenceID,
		transcribe.FieldLanguage:    "ja-JP",
		transcribe.FieldStatus:      transcribe.StatusProgressing,
		transcribe.FieldDeleted:     false,
	}
	mockDB.EXPECT().TranscribeList(ctx, uint64(1), "", expectFilters).Return([]*transcribe.Transcribe{}, nil)

	mockStreaming.EXPECT().Start(ctx, customerID, responseUUID, transcribe.ReferenceTypeCall, referenceID, "ja-JP", transcript.DirectionIn, transcribe.ProviderEmpty).Return(&streaming.Streaming{}, nil)
	mockDB.EXPECT().TranscribeCreate(ctx, gomock.Any()).Return(nil)
	mockDB.EXPECT().TranscribeGet(ctx, gomock.Any()).Return(responseTranscribe, nil)
	mockReq.EXPECT().FlowV1VariableSetVariable(ctx, activeflowID, gomock.Any()).Return(nil)
	mockNotify.EXPECT().PublishWebhookEvent(ctx, responseTranscribe.CustomerID, transcribe.EventTypeTranscribeCreated, responseTranscribe)

	res, err := h.startLive(ctx, responseUUID, customerID, activeflowID, onEndFlowID, transcribe.ReferenceTypeCall, referenceID, "ja-JP", transcribe.DirectionIn, transcribe.ProviderEmpty)
	if err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
	if res == nil || res.ID != responseTranscribe.ID {
		t.Errorf("Wrong match.\nexpect: %v\ngot: %v", responseTranscribe, res)
	}
}

func Test_Start_direction_normalize(t *testing.T) {

	tests := []struct {
		name string

		customerID    uuid.UUID
		activeflowID  uuid.UUID
		onEndFlowID   uuid.UUID
		referenceType transcribe.ReferenceType
		referenceID   uuid.UUID
		language      string
		direction     transcribe.Direction
		provider      transcribe.Provider

		responseCall       *cmcall.Call
		responseUUID       uuid.UUID
		responseStreamings []*streaming.Streaming
		responseTranscribe *transcribe.Transcribe

		// expectDirection is the normalized direction stored on the transcribe.
		expectDirection transcribe.Direction
	}{
		{
			name: "invalid direction falls back to both",

			customerID:    uuid.FromStringOrNil("0e259c1c-8211-11ed-a907-5bf5bd61fa6a"),
			activeflowID:  uuid.FromStringOrNil("6d6d22b6-0924-11f0-aed1-73724fe094ac"),
			onEndFlowID:   uuid.FromStringOrNil("6d9af948-0924-11f0-9f13-cb27276eae80"),
			referenceType: transcribe.ReferenceTypeCall,
			referenceID:   uuid.FromStringOrNil("0e5ecd0c-8211-11ed-9c0a-4fa1d29f93c2"),
			language:      "en-US",
			direction:     transcribe.Direction("foo"),
			provider:      transcribe.ProviderEmpty,

			responseCall: &cmcall.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("0e5ecd0c-8211-11ed-9c0a-4fa1d29f93c2"),
				},
				Status:   cmcall.StatusProgressing,
				TMDelete: nil,
			},
			responseUUID: uuid.FromStringOrNil("a4b155b6-9875-11ed-9117-1f7140765600"),
			responseStreamings: []*streaming.Streaming{
				{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("049c01c4-9876-11ed-968a-0f8060a7f327"),
					},
				},
				{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("0b7ca494-9876-11ed-8927-3b1f974a4122"),
					},
				},
			},
			responseTranscribe: &transcribe.Transcribe{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("5241c614-8216-11ed-9e05-ab1368296bbd"),
				},
			},

			expectDirection: transcribe.DirectionBoth,
		},
		{
			name: "empty direction falls back to both",

			customerID:    uuid.FromStringOrNil("0e259c1c-8211-11ed-a907-5bf5bd61fa6a"),
			activeflowID:  uuid.FromStringOrNil("6d6d22b6-0924-11f0-aed1-73724fe094ac"),
			onEndFlowID:   uuid.FromStringOrNil("6d9af948-0924-11f0-9f13-cb27276eae80"),
			referenceType: transcribe.ReferenceTypeCall,
			referenceID:   uuid.FromStringOrNil("0e5ecd0c-8211-11ed-9c0a-4fa1d29f93c2"),
			language:      "en-US",
			direction:     transcribe.Direction(""),
			provider:      transcribe.ProviderEmpty,

			responseCall: &cmcall.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("0e5ecd0c-8211-11ed-9c0a-4fa1d29f93c2"),
				},
				Status:   cmcall.StatusProgressing,
				TMDelete: nil,
			},
			responseUUID: uuid.FromStringOrNil("a4b155b6-9875-11ed-9117-1f7140765600"),
			responseStreamings: []*streaming.Streaming{
				{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("049c01c4-9876-11ed-968a-0f8060a7f327"),
					},
				},
				{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("0b7ca494-9876-11ed-8927-3b1f974a4122"),
					},
				},
			},
			responseTranscribe: &transcribe.Transcribe{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("5241c614-8216-11ed-9e05-ab1368296bbd"),
				},
			},

			expectDirection: transcribe.DirectionBoth,
		},
		{
			name: "valid single direction in is preserved and starts only the in streaming",

			customerID:    uuid.FromStringOrNil("0e259c1c-8211-11ed-a907-5bf5bd61fa6a"),
			activeflowID:  uuid.FromStringOrNil("6d6d22b6-0924-11f0-aed1-73724fe094ac"),
			onEndFlowID:   uuid.FromStringOrNil("6d9af948-0924-11f0-9f13-cb27276eae80"),
			referenceType: transcribe.ReferenceTypeCall,
			referenceID:   uuid.FromStringOrNil("0e5ecd0c-8211-11ed-9c0a-4fa1d29f93c2"),
			language:      "en-US",
			direction:     transcribe.DirectionIn,
			provider:      transcribe.ProviderEmpty,

			responseCall: &cmcall.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("0e5ecd0c-8211-11ed-9c0a-4fa1d29f93c2"),
				},
				Status:   cmcall.StatusProgressing,
				TMDelete: nil,
			},
			responseUUID: uuid.FromStringOrNil("a4b155b6-9875-11ed-9117-1f7140765600"),
			responseStreamings: []*streaming.Streaming{
				{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("049c01c4-9876-11ed-968a-0f8060a7f327"),
					},
				},
			},
			responseTranscribe: &transcribe.Transcribe{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("5241c614-8216-11ed-9e05-ab1368296bbd"),
				},
			},

			expectDirection: transcribe.DirectionIn,
		},
		{
			name: "valid single direction out is preserved and starts only the out streaming",

			customerID:    uuid.FromStringOrNil("0e259c1c-8211-11ed-a907-5bf5bd61fa6a"),
			activeflowID:  uuid.FromStringOrNil("6d6d22b6-0924-11f0-aed1-73724fe094ac"),
			onEndFlowID:   uuid.FromStringOrNil("6d9af948-0924-11f0-9f13-cb27276eae80"),
			referenceType: transcribe.ReferenceTypeCall,
			referenceID:   uuid.FromStringOrNil("0e5ecd0c-8211-11ed-9c0a-4fa1d29f93c2"),
			language:      "en-US",
			direction:     transcribe.DirectionOut,
			provider:      transcribe.ProviderEmpty,

			responseCall: &cmcall.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("0e5ecd0c-8211-11ed-9c0a-4fa1d29f93c2"),
				},
				Status:   cmcall.StatusProgressing,
				TMDelete: nil,
			},
			responseUUID: uuid.FromStringOrNil("a4b155b6-9875-11ed-9117-1f7140765600"),
			responseStreamings: []*streaming.Streaming{
				{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("049c01c4-9876-11ed-968a-0f8060a7f327"),
					},
				},
			},
			responseTranscribe: &transcribe.Transcribe{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("5241c614-8216-11ed-9e05-ab1368296bbd"),
				},
			},

			expectDirection: transcribe.DirectionOut,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockUtil := utilhandler.NewMockUtilHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockTranscript := transcripthandler.NewMockTranscriptHandler(mc)
			mockStreaming := streaminghandler.NewMockStreamingHandler(mc)

			h := &transcribeHandler{
				utilHandler:       mockUtil,
				reqHandler:        mockReq,
				db:                mockDB,
				notifyHandler:     mockNotify,
				transcriptHandler: mockTranscript,
				streamingHandler:  mockStreaming,
			}

			ctx := context.Background()

			mockReq.EXPECT().CallV1CallGet(ctx, tt.referenceID).Return(tt.responseCall, nil)
			mockUtil.EXPECT().UUIDCreate().Return(tt.responseUUID)

			// duplicate check finds nothing
			mockDB.EXPECT().TranscribeList(ctx, uint64(1), "", gomock.Any()).Return([]*transcribe.Transcribe{}, nil)

			// the streamings started must match the normalized direction:
			// "both" starts in and out, a single direction starts only that leg.
			var expectStreamingDirections []transcript.Direction
			if tt.expectDirection == transcribe.DirectionBoth {
				expectStreamingDirections = []transcript.Direction{transcript.DirectionIn, transcript.DirectionOut}
			} else {
				expectStreamingDirections = []transcript.Direction{transcript.Direction(tt.expectDirection)}
			}
			for i, dr := range expectStreamingDirections {
				mockStreaming.EXPECT().Start(ctx, tt.customerID, tt.responseUUID, tt.referenceType, tt.referenceID, tt.language, dr, tt.provider).Return(tt.responseStreamings[i], nil)
			}

			// the created transcribe must carry the normalized direction.
			mockDB.EXPECT().TranscribeCreate(ctx, gomock.Cond(func(x any) bool {
				tr, ok := x.(*transcribe.Transcribe)
				return ok && tr.Direction == tt.expectDirection
			})).Return(nil)
			mockDB.EXPECT().TranscribeGet(ctx, gomock.Any()).Return(tt.responseTranscribe, nil)
			mockReq.EXPECT().FlowV1VariableSetVariable(ctx, tt.activeflowID, gomock.Any()).Return(nil)
			mockNotify.EXPECT().PublishWebhookEvent(ctx, gomock.Any(), gomock.Any(), gomock.Any())

			_, err := h.Start(ctx, uuid.Nil, tt.customerID, tt.activeflowID, tt.onEndFlowID, tt.referenceType, tt.referenceID, tt.language, tt.direction, tt.provider, false)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

// Test_Start_callerSpecifiedID_free covers: id provided & free -- the
// caller-supplied id passes the pre-check (no existing row) and is used
// as-is for the created transcribe.
func Test_Start_callerSpecifiedID_free(t *testing.T) {
	customerID := uuid.FromStringOrNil("c1a1a1a1-0000-11ed-0000-000000000001")
	activeflowID := uuid.FromStringOrNil("c1a1a1a1-0000-11ed-0000-000000000002")
	onEndFlowID := uuid.FromStringOrNil("c1a1a1a1-0000-11ed-0000-000000000003")
	referenceID := uuid.FromStringOrNil("c1a1a1a1-0000-11ed-0000-000000000004")
	callerID := uuid.FromStringOrNil("c1a1a1a1-0000-11ed-0000-000000000099")

	responseCall := &cmcall.Call{
		Identity: commonidentity.Identity{ID: referenceID},
		Status:   cmcall.StatusProgressing,
	}
	responseStreaming := &streaming.Streaming{
		Identity: commonidentity.Identity{ID: uuid.FromStringOrNil("c1a1a1a1-0000-11ed-0000-0000000000aa")},
	}
	responseTranscribe := &transcribe.Transcribe{
		Identity: commonidentity.Identity{ID: callerID},
	}

	mc := gomock.NewController(t)
	defer mc.Finish()

	mockReq := requesthandler.NewMockRequestHandler(mc)
	mockDB := dbhandler.NewMockDBHandler(mc)
	mockNotify := notifyhandler.NewMockNotifyHandler(mc)
	mockStreaming := streaminghandler.NewMockStreamingHandler(mc)

	h := &transcribeHandler{
		reqHandler:       mockReq,
		db:               mockDB,
		notifyHandler:    mockNotify,
		streamingHandler: mockStreaming,
	}

	ctx := context.Background()

	mockReq.EXPECT().CallV1CallGet(ctx, referenceID).Return(responseCall, nil)

	// pre-check: no row with the caller-supplied id exists yet
	mockDB.EXPECT().TranscribeGet(ctx, callerID).Return(nil, dbhandler.ErrNotFound)

	// dup check (customer+reference+language) finds nothing
	mockDB.EXPECT().TranscribeList(ctx, uint64(1), "", gomock.Any()).Return([]*transcribe.Transcribe{}, nil)

	mockStreaming.EXPECT().Start(ctx, customerID, callerID, transcribe.ReferenceTypeCall, referenceID, "en-US", transcript.DirectionIn, transcribe.ProviderEmpty).Return(responseStreaming, nil)

	mockDB.EXPECT().TranscribeCreate(ctx, gomock.Cond(func(x any) bool {
		tr, ok := x.(*transcribe.Transcribe)
		return ok && tr.ID == callerID
	})).Return(nil)
	mockDB.EXPECT().TranscribeGet(ctx, gomock.Any()).Return(responseTranscribe, nil)
	mockReq.EXPECT().FlowV1VariableSetVariable(ctx, activeflowID, gomock.Any()).Return(nil)
	mockNotify.EXPECT().PublishWebhookEvent(ctx, gomock.Any(), gomock.Any(), gomock.Any())

	res, err := h.Start(ctx, callerID, customerID, activeflowID, onEndFlowID, transcribe.ReferenceTypeCall, referenceID, "en-US", transcribe.DirectionIn, transcribe.ProviderEmpty, false)
	if err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
	if res == nil || res.ID != callerID {
		t.Errorf("Wrong match. expect id: %s, got: %v", callerID, res)
	}
}

// Test_Start_callerSpecifiedID_preCheckConflict covers: id provided &
// already exists via the pre-check -- Start returns 409
// TRANSCRIBE_ID_ALREADY_EXISTS immediately, without dispatching to
// startLive/startRecording at all.
func Test_Start_callerSpecifiedID_preCheckConflict(t *testing.T) {
	customerID := uuid.FromStringOrNil("c2a1a1a1-0000-11ed-0000-000000000001")
	activeflowID := uuid.FromStringOrNil("c2a1a1a1-0000-11ed-0000-000000000002")
	onEndFlowID := uuid.FromStringOrNil("c2a1a1a1-0000-11ed-0000-000000000003")
	referenceID := uuid.FromStringOrNil("c2a1a1a1-0000-11ed-0000-000000000004")
	callerID := uuid.FromStringOrNil("c2a1a1a1-0000-11ed-0000-000000000099")

	responseCall := &cmcall.Call{
		Identity: commonidentity.Identity{ID: referenceID},
		Status:   cmcall.StatusProgressing,
	}
	existingTranscribe := &transcribe.Transcribe{
		Identity: commonidentity.Identity{ID: callerID},
	}

	mc := gomock.NewController(t)
	defer mc.Finish()

	mockReq := requesthandler.NewMockRequestHandler(mc)
	mockDB := dbhandler.NewMockDBHandler(mc)

	h := &transcribeHandler{
		reqHandler: mockReq,
		db:         mockDB,
	}

	ctx := context.Background()

	mockReq.EXPECT().CallV1CallGet(ctx, referenceID).Return(responseCall, nil)

	// pre-check: a row with this id already exists (any customer/status)
	mockDB.EXPECT().TranscribeGet(ctx, callerID).Return(existingTranscribe, nil)

	res, err := h.Start(ctx, callerID, customerID, activeflowID, onEndFlowID, transcribe.ReferenceTypeCall, referenceID, "en-US", transcribe.DirectionBoth, transcribe.ProviderEmpty, false)
	if err == nil {
		t.Errorf("Wrong match. expect: error, got: ok. res: %v", res)
	}

	var ve *cerrors.VoipbinError
	if !stderrors.As(err, &ve) {
		t.Errorf("Wrong error type. expect: VoipbinError, got: %T", err)
	} else {
		if ve.Status != cerrors.StatusAlreadyExists {
			t.Errorf("Wrong status. expect: %s, got: %s", cerrors.StatusAlreadyExists, ve.Status)
		}
		if ve.Reason != "TRANSCRIBE_ID_ALREADY_EXISTS" {
			t.Errorf("Wrong reason. expect: TRANSCRIBE_ID_ALREADY_EXISTS, got: %s", ve.Reason)
		}
	}
}

// Test_Start_callerSpecifiedID_toctouRace covers: id provided & wins the
// TOCTOU race against the pre-check -- the pre-check Get returns not-found,
// but the insert itself races another request with the same id and the DB
// layer reports ErrDuplicateID. Start must still map this to the
// caller-facing 409 (not a 500), and must stop the streaming session(s)
// already started for this attempt before returning.
func Test_Start_callerSpecifiedID_toctouRace(t *testing.T) {
	customerID := uuid.FromStringOrNil("c3a1a1a1-0000-11ed-0000-000000000001")
	activeflowID := uuid.FromStringOrNil("c3a1a1a1-0000-11ed-0000-000000000002")
	onEndFlowID := uuid.FromStringOrNil("c3a1a1a1-0000-11ed-0000-000000000003")
	referenceID := uuid.FromStringOrNil("c3a1a1a1-0000-11ed-0000-000000000004")
	callerID := uuid.FromStringOrNil("c3a1a1a1-0000-11ed-0000-000000000099")
	streamingID := uuid.FromStringOrNil("c3a1a1a1-0000-11ed-0000-0000000000aa")

	responseCall := &cmcall.Call{
		Identity: commonidentity.Identity{ID: referenceID},
		Status:   cmcall.StatusProgressing,
	}
	responseStreaming := &streaming.Streaming{
		Identity: commonidentity.Identity{ID: streamingID},
	}

	mc := gomock.NewController(t)
	defer mc.Finish()

	mockReq := requesthandler.NewMockRequestHandler(mc)
	mockDB := dbhandler.NewMockDBHandler(mc)
	mockStreaming := streaminghandler.NewMockStreamingHandler(mc)

	h := &transcribeHandler{
		reqHandler:       mockReq,
		db:               mockDB,
		streamingHandler: mockStreaming,
	}

	ctx := context.Background()

	mockReq.EXPECT().CallV1CallGet(ctx, referenceID).Return(responseCall, nil)

	// pre-check passes: no row yet
	mockDB.EXPECT().TranscribeGet(ctx, callerID).Return(nil, dbhandler.ErrNotFound)

	// dup check (customer+reference+language) finds nothing
	mockDB.EXPECT().TranscribeList(ctx, uint64(1), "", gomock.Any()).Return([]*transcribe.Transcribe{}, nil)

	mockStreaming.EXPECT().Start(ctx, customerID, callerID, transcribe.ReferenceTypeCall, referenceID, "en-US", transcript.DirectionIn, transcribe.ProviderEmpty).Return(responseStreaming, nil)

	// the insert races another request with the same id
	mockDB.EXPECT().TranscribeCreate(ctx, gomock.Any()).Return(dbhandler.ErrDuplicateID)

	// rollback: the streaming session started for this attempt is stopped
	mockStreaming.EXPECT().Stop(ctx, streamingID).Return(&streaming.Streaming{}, nil)

	res, err := h.Start(ctx, callerID, customerID, activeflowID, onEndFlowID, transcribe.ReferenceTypeCall, referenceID, "en-US", transcribe.DirectionIn, transcribe.ProviderEmpty, false)
	if err == nil {
		t.Errorf("Wrong match. expect: error, got: ok. res: %v", res)
	}

	var ve *cerrors.VoipbinError
	if !stderrors.As(err, &ve) {
		t.Errorf("Wrong error type. expect: VoipbinError, got: %T", err)
	} else {
		if ve.Status != cerrors.StatusAlreadyExists {
			t.Errorf("Wrong status. expect: %s, got: %s", cerrors.StatusAlreadyExists, ve.Status)
		}
		if ve.Reason != "TRANSCRIBE_ID_ALREADY_EXISTS" {
			t.Errorf("Wrong reason. expect: TRANSCRIBE_ID_ALREADY_EXISTS, got: %s", ve.Reason)
		}
	}
}

// Test_Start_serverGeneratedID_collision covers: id omitted & the
// freshly-generated id somehow collides -- ErrDuplicateID with
// callerSpecifiedID == false must map to cerrors.Internal
// (TRANSCRIBE_ID_GENERATION_COLLISION), not the caller-facing 409, since
// this is not a caller error. Also exercises the streaming rollback on a
// post-loop h.Create failure.
func Test_Start_serverGeneratedID_collision(t *testing.T) {
	customerID := uuid.FromStringOrNil("c4a1a1a1-0000-11ed-0000-000000000001")
	activeflowID := uuid.FromStringOrNil("c4a1a1a1-0000-11ed-0000-000000000002")
	onEndFlowID := uuid.FromStringOrNil("c4a1a1a1-0000-11ed-0000-000000000003")
	referenceID := uuid.FromStringOrNil("c4a1a1a1-0000-11ed-0000-000000000004")
	generatedID := uuid.FromStringOrNil("c4a1a1a1-0000-11ed-0000-000000000099")
	streamingID := uuid.FromStringOrNil("c4a1a1a1-0000-11ed-0000-0000000000aa")

	responseCall := &cmcall.Call{
		Identity: commonidentity.Identity{ID: referenceID},
		Status:   cmcall.StatusProgressing,
	}
	responseStreaming := &streaming.Streaming{
		Identity: commonidentity.Identity{ID: streamingID},
	}

	mc := gomock.NewController(t)
	defer mc.Finish()

	mockUtil := utilhandler.NewMockUtilHandler(mc)
	mockReq := requesthandler.NewMockRequestHandler(mc)
	mockDB := dbhandler.NewMockDBHandler(mc)
	mockStreaming := streaminghandler.NewMockStreamingHandler(mc)

	h := &transcribeHandler{
		utilHandler:      mockUtil,
		reqHandler:       mockReq,
		db:               mockDB,
		streamingHandler: mockStreaming,
	}

	ctx := context.Background()

	mockReq.EXPECT().CallV1CallGet(ctx, referenceID).Return(responseCall, nil)

	// id omitted -- server generates one. No pre-check Get is performed
	// (callerSpecifiedID is false).
	mockUtil.EXPECT().UUIDCreate().Return(generatedID)

	mockDB.EXPECT().TranscribeList(ctx, uint64(1), "", gomock.Any()).Return([]*transcribe.Transcribe{}, nil)

	mockStreaming.EXPECT().Start(ctx, customerID, generatedID, transcribe.ReferenceTypeCall, referenceID, "en-US", transcript.DirectionIn, transcribe.ProviderEmpty).Return(responseStreaming, nil)

	// the server-generated id collides with an existing row
	mockDB.EXPECT().TranscribeCreate(ctx, gomock.Any()).Return(dbhandler.ErrDuplicateID)

	// rollback: the streaming session started for this attempt is stopped
	mockStreaming.EXPECT().Stop(ctx, streamingID).Return(&streaming.Streaming{}, nil)

	res, err := h.Start(ctx, uuid.Nil, customerID, activeflowID, onEndFlowID, transcribe.ReferenceTypeCall, referenceID, "en-US", transcribe.DirectionIn, transcribe.ProviderEmpty, false)
	if err == nil {
		t.Errorf("Wrong match. expect: error, got: ok. res: %v", res)
	}

	var ve *cerrors.VoipbinError
	if !stderrors.As(err, &ve) {
		t.Errorf("Wrong error type. expect: VoipbinError, got: %T", err)
	} else {
		if ve.Status != cerrors.StatusInternal {
			t.Errorf("Wrong status. expect: %s, got: %s", cerrors.StatusInternal, ve.Status)
		}
		if ve.Reason != "TRANSCRIBE_ID_GENERATION_COLLISION" {
			t.Errorf("Wrong reason. expect: TRANSCRIBE_ID_GENERATION_COLLISION, got: %s", ve.Reason)
		}
	}
}

// Test_Start_unsupportedReferenceType_returnsError guards against a
// regression of the E2 bug class (errors.Wrapf(nil, ...) silently
// producing (nil, nil)): Start must never return a nil error together with
// a nil result for an unsupported reference type. Note isValidReference
// rejects every reference type Start's own switch doesn't handle, so in
// practice this error surfaces from isValidReference's guard rather than
// from Start's switch default branch -- both paths must stay non-nil.
func Test_Start_unsupportedReferenceType_returnsError(t *testing.T) {
	customerID := uuid.FromStringOrNil("c5a1a1a1-0000-11ed-0000-000000000001")
	referenceID := uuid.FromStringOrNil("c5a1a1a1-0000-11ed-0000-000000000004")

	mc := gomock.NewController(t)
	defer mc.Finish()

	h := &transcribeHandler{}

	ctx := context.Background()

	res, err := h.Start(ctx, uuid.Nil, customerID, uuid.Nil, uuid.Nil, transcribe.ReferenceType("unsupported"), referenceID, "en-US", transcribe.DirectionBoth, transcribe.ProviderEmpty, false)
	if err == nil {
		t.Fatalf("Wrong match. expect: error, got: ok. res: %v", res)
	}
	if res != nil {
		t.Errorf("Wrong match. expect: nil, got: %v", res)
	}
}
