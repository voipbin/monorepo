package transcribehandler

import (
	"context"
	"reflect"
	"testing"
	"time"

	cmcall "monorepo/bin-call-manager/models/call"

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

func newCallJoinTestHandler(mc *gomock.Controller) (*transcribeHandler, *utilhandler.MockUtilHandler, *requesthandler.MockRequestHandler, *dbhandler.MockDBHandler, *notifyhandler.MockNotifyHandler, *streaminghandler.MockStreamingHandler) {
	mockUtil := utilhandler.NewMockUtilHandler(mc)
	mockReq := requesthandler.NewMockRequestHandler(mc)
	mockDB := dbhandler.NewMockDBHandler(mc)
	mockNotify := notifyhandler.NewMockNotifyHandler(mc)
	mockStreaming := streaminghandler.NewMockStreamingHandler(mc)

	h := &transcribeHandler{
		utilHandler:       mockUtil,
		reqHandler:        mockReq,
		db:                mockDB,
		notifyHandler:     mockNotify,
		transcriptHandler: transcripthandler.NewMockTranscriptHandler(mc),
		streamingHandler:  mockStreaming,
	}

	return h, mockUtil, mockReq, mockDB, mockNotify, mockStreaming
}

func Test_Start_referencetype_call_join(t *testing.T) {
	customerID := uuid.FromStringOrNil("0e259c1c-8211-11ed-a907-5bf5bd61fa6a")
	referenceID := uuid.FromStringOrNil("0e5ecd0c-8211-11ed-9c0a-4fa1d29f93c2")
	transcribeID := uuid.FromStringOrNil("a4b155b6-9875-11ed-9117-1f7140765600")
	streamingID := uuid.FromStringOrNil("049c01c4-9876-11ed-968a-0f8060a7f327")

	mc := gomock.NewController(t)
	defer mc.Finish()

	h, mockUtil, mockReq, mockDB, mockNotify, mockStreaming := newCallJoinTestHandler(mc)
	ctx := context.Background()

	mockReq.EXPECT().CallV1CallGet(ctx, referenceID).Return(&cmcall.Call{
		Identity: commonidentity.Identity{ID: referenceID},
		Status:   cmcall.StatusProgressing,
	}, nil)
	mockUtil.EXPECT().UUIDCreate().Return(transcribeID)
	mockDB.EXPECT().TranscribeList(ctx, uint64(1), "", gomock.Any()).Return([]*transcribe.Transcribe{}, nil)

	// one streaming only (the in direction), with the call_join reference type
	mockStreaming.EXPECT().Start(ctx, customerID, transcribeID, transcribe.ReferenceTypeCallJoin, referenceID, "en-US", transcript.DirectionIn, transcribe.ProviderEmpty).Return(&streaming.Streaming{
		Identity: commonidentity.Identity{ID: streamingID},
	}, nil)

	expectCreate := &transcribe.Transcribe{
		Identity: commonidentity.Identity{
			ID:         transcribeID,
			CustomerID: customerID,
		},
		ReferenceType: transcribe.ReferenceTypeCallJoin,
		ReferenceID:   referenceID,
		Status:        transcribe.StatusProgressing,
		Language:      "en-US",
		Direction:     transcribe.DirectionIn,
		Provider:      transcribe.ProviderEmpty,
		StreamingIDs:  []uuid.UUID{streamingID},
	}
	mockDB.EXPECT().TranscribeCreate(ctx, expectCreate).Return(nil)
	mockDB.EXPECT().TranscribeGet(ctx, gomock.Any()).Return(expectCreate, nil)
	mockReq.EXPECT().FlowV1VariableSetVariable(ctx, uuid.Nil, gomock.Any()).Return(nil).AnyTimes()
	mockNotify.EXPECT().PublishWebhookEvent(ctx, gomock.Any(), gomock.Any(), gomock.Any())

	res, err := h.Start(ctx, uuid.Nil, customerID, uuid.Nil, uuid.Nil, transcribe.ReferenceTypeCallJoin, referenceID, "en-US", transcribe.DirectionIn, transcribe.ProviderEmpty, false)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if !reflect.DeepEqual(res, expectCreate) {
		t.Errorf("Wrong match.\nexpect: %v\ngot: %v", expectCreate, res)
	}
}

// A call_join start with any direction other than in is rejected, and an empty or invalid direction is not
// normalized to both. The streaming and the database are not touched: gomock fails on any unexpected call.
func Test_Start_referencetype_call_join_directionRejected(t *testing.T) {
	referenceID := uuid.FromStringOrNil("0e5ecd0c-8211-11ed-9c0a-4fa1d29f93c2")

	tests := []struct {
		name      string
		direction transcribe.Direction
	}{
		{"both", transcribe.DirectionBoth},
		{"out", transcribe.DirectionOut},
		{"empty", transcribe.Direction("")},
		{"invalid", transcribe.Direction("foo")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			h, mockUtil, mockReq, _, _, _ := newCallJoinTestHandler(mc)
			ctx := context.Background()

			mockReq.EXPECT().CallV1CallGet(ctx, referenceID).Return(&cmcall.Call{
				Identity: commonidentity.Identity{ID: referenceID},
				Status:   cmcall.StatusProgressing,
			}, nil)
			mockUtil.EXPECT().UUIDCreate().Return(uuid.FromStringOrNil("a4b155b6-9875-11ed-9117-1f7140765600"))

			res, err := h.Start(ctx, uuid.Nil, uuid.FromStringOrNil("0e259c1c-8211-11ed-a907-5bf5bd61fa6a"), uuid.Nil, uuid.Nil, transcribe.ReferenceTypeCallJoin, referenceID, "en-US", tt.direction, transcribe.ProviderEmpty, false)
			if err == nil {
				t.Fatalf("Wrong match. expect: error, got: ok. res: %v", res)
			}
			if res != nil {
				t.Errorf("Wrong match. expect: nil, got: %v", res)
			}
		})
	}
}

func Test_startLive_call_join_directionRejected(t *testing.T) {
	for _, direction := range []transcribe.Direction{transcribe.DirectionBoth, transcribe.DirectionOut, "", "foo"} {
		t.Run(string(direction), func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			h, _, _, _, _, _ := newCallJoinTestHandler(mc)

			// no mock call is expected: the rejection happens before the duplicate check
			res, err := h.startLive(context.Background(), uuid.Nil, uuid.Nil, uuid.Nil, uuid.Nil, transcribe.ReferenceTypeCallJoin, uuid.Nil, "en-US", direction, transcribe.ProviderEmpty)
			if err == nil || res != nil {
				t.Errorf("Wrong match. expect: error, got: %v, %v", res, err)
			}
		})
	}
}

func Test_isValidReference_call_join(t *testing.T) {
	referenceID := uuid.FromStringOrNil("918c6c26-98ae-11ed-8a80-a703c7717d9a")
	deleted := time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC)

	tests := []struct {
		name string

		responseCall *cmcall.Call

		expectRes bool
	}{
		{"progressing", &cmcall.Call{Status: cmcall.StatusProgressing}, true},
		{"ringing", &cmcall.Call{Status: cmcall.StatusRinging}, true},
		{"dialing", &cmcall.Call{Status: cmcall.StatusDialing}, true},
		{"hangup", &cmcall.Call{Status: cmcall.StatusHangup}, false},
		{"deleted", &cmcall.Call{Status: cmcall.StatusProgressing, TMDelete: &deleted}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			h, _, mockReq, _, _, _ := newCallJoinTestHandler(mc)
			ctx := context.Background()

			// the reference is the call itself
			mockReq.EXPECT().CallV1CallGet(ctx, referenceID).Return(tt.responseCall, nil)

			if res := h.isValidReference(ctx, transcribe.ReferenceTypeCallJoin, referenceID); res != tt.expectRes {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_Stop_call_join(t *testing.T) {
	id := uuid.FromStringOrNil("e28b21dc-8218-11ed-b54f-d394b81cda3b")
	tr := &transcribe.Transcribe{
		Identity:      commonidentity.Identity{ID: id},
		ReferenceType: transcribe.ReferenceTypeCallJoin,
		Status:        transcribe.StatusProgressing,
	}

	mc := gomock.NewController(t)
	defer mc.Finish()

	h, _, _, mockDB, mockNotify, _ := newCallJoinTestHandler(mc)
	ctx := context.Background()

	mockDB.EXPECT().TranscribeGet(ctx, id).Return(tr, nil)
	mockDB.EXPECT().TranscribeUpdateStatusIfProgressing(ctx, gomock.Any(), gomock.Any()).Return(true, nil)
	mockDB.EXPECT().TranscribeGet(gomock.Any(), gomock.Any()).Return(tr, nil)
	mockNotify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any())

	res, err := h.Stop(ctx, id)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if !reflect.DeepEqual(res, tr) {
		t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tr, res)
	}
}

func Test_HealthCheck_call_join(t *testing.T) {
	id := uuid.FromStringOrNil("d9560fc8-fcfd-4e86-a336-aa9e2110bf51")
	referenceID := uuid.FromStringOrNil("3f7775c7-af75-4fa7-85f2-3e6e9d27663f")

	tests := []struct {
		name string

		retryCount   int
		responseCall *cmcall.Call

		expectRetryCount int
	}{
		{"call alive resets the retry count", 2, &cmcall.Call{Status: cmcall.StatusProgressing}, 0},
		{"call hung up counts a retry", 0, &cmcall.Call{Status: cmcall.StatusHangup}, 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			h, _, mockReq, mockDB, _, _ := newCallJoinTestHandler(mc)
			ctx := context.Background()

			mockDB.EXPECT().TranscribeGet(ctx, id).Return(&transcribe.Transcribe{
				Identity:      commonidentity.Identity{ID: id},
				ReferenceType: transcribe.ReferenceTypeCallJoin,
				ReferenceID:   referenceID,
				Status:        transcribe.StatusProgressing,
			}, nil)
			mockReq.EXPECT().CallV1CallGet(ctx, referenceID).Return(tt.responseCall, nil)
			mockReq.EXPECT().TranscribeV1TranscribeHealthCheck(ctx, gomock.Any(), id, defaultHealthDelay, tt.expectRetryCount).Return(nil)

			h.HealthCheck(ctx, id, tt.retryCount)

			time.Sleep(time.Millisecond * 100)
		})
	}
}
