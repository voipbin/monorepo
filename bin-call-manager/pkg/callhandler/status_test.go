package callhandler

import (
	"context"
	"monorepo/bin-call-manager/pkg/testhelper"
	"testing"
	"time"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/models/groupcall"
	"monorepo/bin-call-manager/pkg/channelhandler"
	"monorepo/bin-call-manager/pkg/dbhandler"
	"monorepo/bin-call-manager/pkg/groupcallhandler"
)

func Test_UpdateStatusRinging(t *testing.T) {

	tests := []struct {
		name         string
		channel      *channel.Channel
		call         *call.Call
		responseCall *call.Call
	}{
		{
			"call status dialing",
			&channel.Channel{
				TMRinging: testhelper.TimePtr("2020-09-20T03:23:20.995000Z"),
			},
			&call.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("3ae0b538-edd6-11ea-bd23-d7e2d2e43f43"),
				},
				Status: call.StatusDialing,
			},
			&call.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("3ae0b538-edd6-11ea-bd23-d7e2d2e43f43"),
				},
				Status: call.StatusRinging,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			h := &callHandler{
				reqHandler:    mockReq,
				notifyHandler: mockNotify,
				db:            mockDB,
			}

			ctx := context.Background()

			mockDB.EXPECT().CallSetStatusRingingIfDialing(ctx, tt.call.ID).Return(true, nil)
			mockDB.EXPECT().CallGetFromDB(ctx, tt.call.ID).Return(tt.responseCall, nil)
			mockNotify.EXPECT().PublishWebhookEvent(ctx, tt.responseCall.CustomerID, call.EventTypeCallRinging, tt.responseCall)

			if err := h.updateStatusRinging(ctx, tt.channel, tt.call); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_UpdateStatusRingingFail(t *testing.T) {

	tests := []struct {
		name    string
		channel *channel.Channel
		call    *call.Call
	}{
		{
			"call status ringing",
			&channel.Channel{
				TMRinging: testhelper.TimePtr("2020-09-20T03:23:20.995000Z"),
			},
			&call.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("3ae0b538-edd6-11ea-bd23-d7e2d2e43f43"),
				},
				Status: call.StatusRinging,
			},
		},
		{
			"call status progressing",
			&channel.Channel{
				TMRinging: testhelper.TimePtr("2020-09-20T03:23:20.995000Z"),
			},
			&call.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("3ae0b538-edd6-11ea-bd23-d7e2d2e43f43"),
				},
				Status: call.StatusProgressing,
			},
		},
		{
			"call status terminating",
			&channel.Channel{
				TMRinging: testhelper.TimePtr("2020-09-20T03:23:20.995000Z"),
			},
			&call.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("3ae0b538-edd6-11ea-bd23-d7e2d2e43f43"),
				},
				Status: call.StatusTerminating,
			},
		},
		{
			"call status canceling",
			&channel.Channel{
				TMRinging: testhelper.TimePtr("2020-09-20T03:23:20.995000Z"),
			},
			&call.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("3ae0b538-edd6-11ea-bd23-d7e2d2e43f43"),
				},
				Status: call.StatusCanceling,
			},
		},
		{
			"call status hangup",
			&channel.Channel{
				TMRinging: testhelper.TimePtr("2020-09-20T03:23:20.995000Z"),
			},
			&call.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("3ae0b538-edd6-11ea-bd23-d7e2d2e43f43"),
				},
				Status: call.StatusHangup,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)

			h := &callHandler{
				reqHandler:    mockReq,
				notifyHandler: mockNotify,
				db:            mockDB,
			}

			ctx := context.Background()

			// a ringing which cannot move the call is not an error.
			if err := h.updateStatusRinging(ctx, tt.channel, tt.call); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_UpdateStatusProgressing(t *testing.T) {

	tests := []struct {
		name    string
		channel *channel.Channel
		call    *call.Call

		responseCall *call.Call
	}{
		{
			"call status dialing for incoming",
			&channel.Channel{
				TMAnswer: testhelper.TimePtr("2020-09-20T03:23:20.995000Z"),
			},
			&call.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("3ae0b538-edd6-11ea-bd23-d7e2d2e43f43"),
				},
				Status:    call.StatusDialing,
				Direction: call.DirectionIncoming,
			},
			&call.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("3ae0b538-edd6-11ea-bd23-d7e2d2e43f43"),
				},
				Status:    call.StatusProgressing,
				Direction: call.DirectionIncoming,
			},
		},
		{
			"call status ringing for incoming",
			&channel.Channel{
				TMAnswer: testhelper.TimePtr("2020-09-20T03:23:20.995000Z"),
			},
			&call.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("3ae0b538-edd6-11ea-bd23-d7e2d2e43f43"),
				},
				Status:    call.StatusRinging,
				Direction: call.DirectionIncoming,
			},
			&call.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("3ae0b538-edd6-11ea-bd23-d7e2d2e43f43"),
				},
				Status:    call.StatusProgressing,
				Direction: call.DirectionIncoming,
			},
		},
		{
			"call status dialing for outgoing",
			&channel.Channel{
				TMAnswer: testhelper.TimePtr("2020-09-20T03:23:20.995000Z"),
			},
			&call.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("0c864f8e-c8a6-11ec-af3c-372ebc5b6d6d"),
				},
				Status:    call.StatusDialing,
				Direction: call.DirectionOutgoing,
			},
			&call.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("0c864f8e-c8a6-11ec-af3c-372ebc5b6d6d"),
				},
				Status:    call.StatusProgressing,
				Direction: call.DirectionOutgoing,
			},
		},
		{
			"call status ringing for outgoing",
			&channel.Channel{
				TMAnswer: testhelper.TimePtr("2020-09-20T03:23:20.995000Z"),
			},
			&call.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("3ae0b538-edd6-11ea-bd23-d7e2d2e43f43"),
				},
				Status:    call.StatusRinging,
				Direction: call.DirectionOutgoing,
			},
			&call.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("3ae0b538-edd6-11ea-bd23-d7e2d2e43f43"),
				},
				Status:    call.StatusProgressing,
				Direction: call.DirectionOutgoing,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockUtil := utilhandler.NewMockUtilHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockChannel := channelhandler.NewMockChannelHandler(mc)

			h := &callHandler{
				utilHandler:    mockUtil,
				reqHandler:     mockReq,
				notifyHandler:  mockNotify,
				db:             mockDB,
				channelHandler: mockChannel,
			}

			ctx := context.Background()

			mockDB.EXPECT().CallSetStatusProgressingIfUnanswered(ctx, tt.call.ID).Return(true, nil)
			mockDB.EXPECT().CallGetFromDB(ctx, tt.call.ID).Return(tt.responseCall, nil)
			mockNotify.EXPECT().PublishWebhookEvent(gomock.Any(), tt.call.CustomerID, call.EventTypeCallProgressing, tt.responseCall)

			if tt.call.Direction != call.DirectionIncoming {
				// rtp_debug is now read from call metadata (set at creation time);
				// no CustomerV1CustomerGet call expected here.
				mockDB.EXPECT().CallGet(ctx, tt.responseCall.ID).Return(tt.call, nil)
				mockDB.EXPECT().CallSetStatus(gomock.Any(), tt.responseCall.ID, gomock.Any())
				mockDB.EXPECT().CallGet(ctx, tt.responseCall.ID).Return(tt.responseCall, nil)
				mockNotify.EXPECT().PublishWebhookEvent(ctx, gomock.Any(), gomock.Any(), gomock.Any())
				mockDB.EXPECT().CallGetFromDB(gomock.Any(), tt.responseCall.ID).Return(tt.responseCall, nil)
				mockChannel.EXPECT().HangingUp(gomock.Any(), gomock.Any(), gomock.Any()).Return(&channel.Channel{TMEnd: nil}, nil)
			}

			if err := h.updateStatusProgressing(ctx, tt.channel, tt.call); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			time.Sleep(time.Millisecond * 100)
		})
	}
}

func Test_UpdateStatusProgressing_rtpDebugEnabled(t *testing.T) {

	tests := []struct {
		name    string
		channel *channel.Channel
		call    *call.Call

		responseCall *call.Call
	}{
		{
			"outgoing call with rtp debug enabled",
			&channel.Channel{
				ID:        "ch-rtp-debug-001",
				SIPCallID: "sip-call-id-001",
				TMAnswer:  testhelper.TimePtr("2020-09-20T03:23:20.995000Z"),
				SIPData: map[string]string{
					"rtpengine_address": "10.0.0.1:2223",
					"from_tag":          "abc123",
				},
			},
			&call.Call{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("a1b2c3d4-0001-0001-0001-000000000001"),
					CustomerID: uuid.FromStringOrNil("a1b2c3d4-0001-0001-0001-000000000002"),
				},
				Status:    call.StatusDialing,
				Direction: call.DirectionOutgoing,
			},
			&call.Call{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("a1b2c3d4-0001-0001-0001-000000000001"),
					CustomerID: uuid.FromStringOrNil("a1b2c3d4-0001-0001-0001-000000000002"),
				},
				Status:    call.StatusProgressing,
				Direction: call.DirectionOutgoing,
				// rtp_debug set in metadata at creation time — no customer fetch needed
				Metadata: map[string]any{
					call.MetadataKeyRTPDebug: true,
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
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockChannel := channelhandler.NewMockChannelHandler(mc)

			h := &callHandler{
				utilHandler:    mockUtil,
				reqHandler:     mockReq,
				notifyHandler:  mockNotify,
				db:             mockDB,
				channelHandler: mockChannel,
			}

			ctx := context.Background()

			mockDB.EXPECT().CallSetStatusProgressingIfUnanswered(ctx, tt.call.ID).Return(true, nil)
			mockDB.EXPECT().CallGetFromDB(ctx, tt.call.ID).Return(tt.responseCall, nil)
			mockNotify.EXPECT().PublishWebhookEvent(gomock.Any(), tt.responseCall.CustomerID, call.EventTypeCallProgressing, tt.responseCall)

			// RTP debug: rtp_debug=true is in call metadata — no customer fetch, no metadata DB update.
			// rtpDebugStartRecording calls RTPEngineV1CommandsSend (query command first).
			mockReq.EXPECT().RTPEngineV1CommandsSend(ctx, "10.0.0.1:2223", gomock.Any()).Return(map[string]any{"result": "ok"}, nil)

			// ActionNext path: returns tt.call (no activeflow_id) → hangup flow
			mockDB.EXPECT().CallGet(ctx, tt.responseCall.ID).Return(tt.call, nil)
			mockDB.EXPECT().CallSetStatus(gomock.Any(), tt.responseCall.ID, gomock.Any())
			mockDB.EXPECT().CallGet(ctx, tt.responseCall.ID).Return(tt.responseCall, nil)
			mockNotify.EXPECT().PublishWebhookEvent(ctx, gomock.Any(), gomock.Any(), gomock.Any())
			mockDB.EXPECT().CallGetFromDB(gomock.Any(), tt.responseCall.ID).Return(tt.responseCall, nil)
			mockChannel.EXPECT().HangingUp(gomock.Any(), gomock.Any(), gomock.Any()).Return(&channel.Channel{TMEnd: nil}, nil)

			if err := h.updateStatusProgressing(ctx, tt.channel, tt.call); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			time.Sleep(time.Millisecond * 100)
		})
	}
}

func Test_UpdateStatusProgressing_answerGroupcall(t *testing.T) {

	tests := []struct {
		name    string
		channel *channel.Channel
		call    *call.Call

		responseCall      *call.Call
		responseGroupcall *groupcall.Groupcall
	}{
		{
			name: "normal",
			channel: &channel.Channel{
				TMAnswer: testhelper.TimePtr("2020-09-20T03:23:20.995000Z"),
			},
			call: &call.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("1f29b106-30fb-4b30-b83b-62b7a7a76ef9"),
				},
				Status:      call.StatusDialing,
				Direction:   call.DirectionOutgoing,
				GroupcallID: uuid.FromStringOrNil("e68fcdcd-401e-427e-a2e3-579a6c9c7dcd"),
			},

			responseCall: &call.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("1f29b106-30fb-4b30-b83b-62b7a7a76ef9"),
				},
				Status:      call.StatusProgressing,
				Direction:   call.DirectionOutgoing,
				GroupcallID: uuid.FromStringOrNil("e68fcdcd-401e-427e-a2e3-579a6c9c7dcd"),
			},
			responseGroupcall: &groupcall.Groupcall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("e68fcdcd-401e-427e-a2e3-579a6c9c7dcd"),
				},
				AnswerMethod: groupcall.AnswerMethodHangupOthers,
				CallIDs: []uuid.UUID{
					uuid.FromStringOrNil("1f29b106-30fb-4b30-b83b-62b7a7a76ef9"),
					uuid.FromStringOrNil("c6cc7416-19c5-48bf-ab93-d063681c9994"),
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
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockChannel := channelhandler.NewMockChannelHandler(mc)
			mockGroupcall := groupcallhandler.NewMockGroupcallHandler(mc)

			h := &callHandler{
				utilHandler:      mockUtil,
				reqHandler:       mockReq,
				notifyHandler:    mockNotify,
				db:               mockDB,
				channelHandler:   mockChannel,
				groupcallHandler: mockGroupcall,
			}

			ctx := context.Background()

			mockDB.EXPECT().CallSetStatusProgressingIfUnanswered(ctx, tt.call.ID).Return(true, nil)
			mockDB.EXPECT().CallGetFromDB(ctx, tt.call.ID).Return(tt.responseCall, nil)
			mockNotify.EXPECT().PublishWebhookEvent(gomock.Any(), tt.responseCall.CustomerID, call.EventTypeCallProgressing, tt.responseCall)

			// rtp_debug is now read from call metadata; no CustomerV1CustomerGet expected.
			mockGroupcall.EXPECT().AnswerCall(ctx, tt.responseCall.GroupcallID, tt.responseCall.ID).Return(nil)

			mockDB.EXPECT().CallGet(ctx, tt.responseCall.ID).Return(tt.call, nil)
			mockDB.EXPECT().CallSetStatus(gomock.Any(), tt.responseCall.ID, gomock.Any())
			mockDB.EXPECT().CallGet(ctx, tt.responseCall.ID).Return(tt.responseCall, nil)
			mockNotify.EXPECT().PublishWebhookEvent(ctx, gomock.Any(), gomock.Any(), gomock.Any())
			mockDB.EXPECT().CallGetFromDB(gomock.Any(), tt.responseCall.ID).Return(tt.responseCall, nil)
			mockChannel.EXPECT().HangingUp(gomock.Any(), gomock.Any(), gomock.Any()).Return(&channel.Channel{TMEnd: nil}, nil)

			if err := h.updateStatusProgressing(ctx, tt.channel, tt.call); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			time.Sleep(time.Millisecond * 100)
		})
	}
}

// Test_UpdateStatusProgressing_rtpDebugFromMetadata verifies that updateStatusProgressing
// reads the rtp_debug flag from call metadata (set at creation time) and does NOT
// fetch the customer to make the decision.
func Test_UpdateStatusProgressing_rtpDebugFromMetadata(t *testing.T) {

	tests := []struct {
		name         string
		channel      *channel.Channel
		call         *call.Call
		responseCall *call.Call

		// expectRTPDebug indicates whether rtpDebugStartRecording should be triggered
		// (verified via RTPEngineV1CommandsSend mock expectation)
		expectRTPDebug bool
	}{
		{
			name: "outgoing call with rtp_debug=true in metadata triggers RTP debug",
			channel: &channel.Channel{
				ID:        "ch-meta-rtp-001",
				SIPCallID: "sip-call-id-meta-001",
				TMAnswer:  testhelper.TimePtr("2020-09-20T03:23:20.995000Z"),
				SIPData: map[string]string{
					"rtpengine_address": "10.0.0.2:2223",
					"from_tag":          "tagxyz",
				},
			},
			call: &call.Call{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("b2c3d4e5-0002-0002-0002-000000000001"),
					CustomerID: uuid.FromStringOrNil("b2c3d4e5-0002-0002-0002-000000000002"),
				},
				Status:    call.StatusDialing,
				Direction: call.DirectionOutgoing,
			},
			responseCall: &call.Call{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("b2c3d4e5-0002-0002-0002-000000000001"),
					CustomerID: uuid.FromStringOrNil("b2c3d4e5-0002-0002-0002-000000000002"),
				},
				Status:    call.StatusProgressing,
				Direction: call.DirectionOutgoing,
				Metadata: map[string]any{
					call.MetadataKeyRTPDebug: true,
				},
			},
			expectRTPDebug: true,
		},
		{
			name: "outgoing call without rtp_debug in metadata does not trigger RTP debug",
			channel: &channel.Channel{
				ID:       "ch-meta-rtp-002",
				TMAnswer: testhelper.TimePtr("2020-09-20T03:23:20.995000Z"),
			},
			call: &call.Call{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("c3d4e5f6-0003-0003-0003-000000000001"),
					CustomerID: uuid.FromStringOrNil("c3d4e5f6-0003-0003-0003-000000000002"),
				},
				Status:    call.StatusDialing,
				Direction: call.DirectionOutgoing,
			},
			responseCall: &call.Call{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("c3d4e5f6-0003-0003-0003-000000000001"),
					CustomerID: uuid.FromStringOrNil("c3d4e5f6-0003-0003-0003-000000000002"),
				},
				Status:    call.StatusProgressing,
				Direction: call.DirectionOutgoing,
				// Metadata is nil — no rtp_debug key
			},
			expectRTPDebug: false,
		},
		{
			name: "outgoing call with rtp_debug=false in metadata does not trigger RTP debug",
			channel: &channel.Channel{
				ID:       "ch-meta-rtp-003",
				TMAnswer: testhelper.TimePtr("2020-09-20T03:23:20.995000Z"),
			},
			call: &call.Call{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("d4e5f6a7-0004-0004-0004-000000000001"),
					CustomerID: uuid.FromStringOrNil("d4e5f6a7-0004-0004-0004-000000000002"),
				},
				Status:    call.StatusDialing,
				Direction: call.DirectionOutgoing,
			},
			responseCall: &call.Call{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("d4e5f6a7-0004-0004-0004-000000000001"),
					CustomerID: uuid.FromStringOrNil("d4e5f6a7-0004-0004-0004-000000000002"),
				},
				Status:    call.StatusProgressing,
				Direction: call.DirectionOutgoing,
				// rtp_debug key is explicitly set to false — two-value type assertion returns false
				Metadata: map[string]any{
					call.MetadataKeyRTPDebug: false,
				},
			},
			expectRTPDebug: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockUtil := utilhandler.NewMockUtilHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockChannel := channelhandler.NewMockChannelHandler(mc)

			h := &callHandler{
				utilHandler:    mockUtil,
				reqHandler:     mockReq,
				notifyHandler:  mockNotify,
				db:             mockDB,
				channelHandler: mockChannel,
			}

			ctx := context.Background()

			mockDB.EXPECT().CallSetStatusProgressingIfUnanswered(ctx, tt.call.ID).Return(true, nil)
			mockDB.EXPECT().CallGetFromDB(ctx, tt.call.ID).Return(tt.responseCall, nil)
			mockNotify.EXPECT().PublishWebhookEvent(gomock.Any(), tt.responseCall.CustomerID, call.EventTypeCallProgressing, tt.responseCall)

			// NEW BEHAVIOR: CustomerV1CustomerGet must NOT be called for rtp_debug decision.
			// (No mock set up for it — gomock will fail the test if it is called.)

			if tt.expectRTPDebug {
				// rtpDebugStartRecording calls RTPEngineV1CommandsSend
				mockReq.EXPECT().RTPEngineV1CommandsSend(ctx, "10.0.0.2:2223", gomock.Any()).Return(map[string]any{"result": "ok"}, nil)
			}

			// ActionNext path: no activeflow_id → hangup flow
			mockDB.EXPECT().CallGet(ctx, tt.responseCall.ID).Return(tt.call, nil)
			mockDB.EXPECT().CallSetStatus(gomock.Any(), tt.responseCall.ID, gomock.Any())
			mockDB.EXPECT().CallGet(ctx, tt.responseCall.ID).Return(tt.responseCall, nil)
			mockNotify.EXPECT().PublishWebhookEvent(ctx, gomock.Any(), gomock.Any(), gomock.Any())
			mockDB.EXPECT().CallGetFromDB(gomock.Any(), tt.responseCall.ID).Return(tt.responseCall, nil)
			mockChannel.EXPECT().HangingUp(gomock.Any(), gomock.Any(), gomock.Any()).Return(&channel.Channel{TMEnd: nil}, nil)

			if err := h.updateStatusProgressing(ctx, tt.channel, tt.call); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			time.Sleep(time.Millisecond * 100)
		})
	}
}

func Test_UpdateStatusProgressingFail(t *testing.T) {

	tests := []struct {
		name    string
		channel *channel.Channel
		call    *call.Call
	}{
		{
			"call status progressing",
			&channel.Channel{
				TMRinging: testhelper.TimePtr("2020-09-20T03:23:20.995000Z"),
			},
			&call.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("3ae0b538-edd6-11ea-bd23-d7e2d2e43f43"),
				},
				Status:    call.StatusProgressing,
				Direction: call.DirectionIncoming,
			},
		},
		{
			"call status terminating",
			&channel.Channel{
				TMRinging: testhelper.TimePtr("2020-09-20T03:23:20.995000Z"),
			},
			&call.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("3ae0b538-edd6-11ea-bd23-d7e2d2e43f43"),
				},
				Status:    call.StatusTerminating,
				Direction: call.DirectionIncoming,
			},
		},
		{
			"call status canceling",
			&channel.Channel{
				TMRinging: testhelper.TimePtr("2020-09-20T03:23:20.995000Z"),
			},
			&call.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("3ae0b538-edd6-11ea-bd23-d7e2d2e43f43"),
				},
				Status:    call.StatusCanceling,
				Direction: call.DirectionIncoming,
			},
		},
		{
			"call status hangup",
			&channel.Channel{
				TMRinging: testhelper.TimePtr("2020-09-20T03:23:20.995000Z"),
			},
			&call.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("3ae0b538-edd6-11ea-bd23-d7e2d2e43f43"),
				},
				Status:    call.StatusHangup,
				Direction: call.DirectionIncoming,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)

			h := &callHandler{
				reqHandler: mockReq,
				db:         mockDB,
			}

			ctx := context.Background()

			if err := h.updateStatusProgressing(ctx, tt.channel, tt.call); err == nil {
				t.Errorf("Wrong match. expect: err, got: ok")
			}
		})
	}
}
