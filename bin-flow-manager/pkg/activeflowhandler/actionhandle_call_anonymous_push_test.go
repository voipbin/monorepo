package activeflowhandler

import (
	"context"
	"testing"
	"time"

	cmcall "monorepo/bin-call-manager/models/call"
	cmgroupcall "monorepo/bin-call-manager/models/groupcall"
	cmpushring "monorepo/bin-call-manager/models/pushring"
	cmcachehandler "monorepo/bin-call-manager/pkg/cachehandler"
	cmpushringhandler "monorepo/bin-call-manager/pkg/pushringhandler"
	commonaddress "monorepo/bin-common-handler/models/address"
	"monorepo/bin-common-handler/pkg/requesthandler"
	pmnotification "monorepo/bin-push-manager/models/notification"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"
)

// The privacy request a call action inherits hides the number on tel legs only: the incoming call
// notification of the agent app keeps showing the source, unlike with an explicit "yes".
//
// This uses the real push ring handler of bin-call-manager, so it also depends on the order of its
// cache calls.
func Test_actionHandleCall_anonymous_pushCallerDisplay(t *testing.T) {
	referenceID := uuid.FromStringOrNil("18770000-0000-4000-8000-0000000000a3")
	flowID := uuid.FromStringOrNil("18770000-0000-4000-8000-0000000000a2")
	source := commonaddress.Address{Type: commonaddress.TypeTel, Target: "+15550100"}

	tests := []struct {
		name string

		anonymous string
		lookup    bool

		expectDisplay string
	}{
		{name: "inherited", lookup: true, expectDisplay: "+15550100"},
		{name: "explicit yes", anonymous: "yes", expectDisplay: "Anonymous"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockCache := cmcachehandler.NewMockCacheHandler(mc)
			h := &activeflowHandler{reqHandler: mockReq}
			ctx := context.Background()

			if tt.lookup {
				mockReq.EXPECT().CallV1CallGet(ctx, referenceID).Return(&cmcall.Call{
					Direction: cmcall.DirectionIncoming,
					Data:      map[cmcall.DataType]string{cmcall.DataTypeCallerIDPrivacyRequested: "true"},
				}, nil)
			}
			var passed string
			mockReq.EXPECT().CallV1CallsCreate(ctx, gomock.Any(), flowID, uuid.Nil, gomock.Any(), gomock.Any(), false, false, gomock.Any(), nil, nil, 0).
				DoAndReturn(func(_ context.Context, _, _, _ uuid.UUID, _ *commonaddress.Address, _ []commonaddress.Address, _, _ bool, anonymous string, _ map[string]any, _ map[string]string, _ int) ([]*cmcall.Call, []*cmgroupcall.Groupcall, error) {
					passed = anonymous
					return []*cmcall.Call{}, []*cmgroupcall.Groupcall{}, nil
				})

			af := &activeflow.Activeflow{
				ReferenceType: activeflow.ReferenceTypeCall,
				ReferenceID:   referenceID,
				CurrentAction: action.Action{
					Type: action.TypeCall,
					Option: action.ConvertOption(action.OptionCall{
						FlowID:       flowID,
						Anonymous:    tt.anonymous,
						Destinations: []commonaddress.Address{{Type: commonaddress.TypeAgent, Target: "18770000-0000-4000-8000-0000000000a4"}},
					}),
				},
			}
			if err := h.actionHandleCall(ctx, af); err != nil {
				t.Fatalf("Wrong error. expect: nil, got: %v", err)
			}

			// the ring of the agent groupcall keeps the value and sends the notification in the background.
			display := make(chan string, 1)
			sent := make(chan struct{})
			mockCache.EXPECT().GroupRingCreate(gomock.Any(), gomock.Any()).Return(true, nil)
			mockReq.EXPECT().CallV1PushRingExpire(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).Times(2)
			mockReq.EXPECT().PushV1NotificationSend(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
				DoAndReturn(func(_ context.Context, _, _, _ uuid.UUID, _ pmnotification.Kind, data map[string]string) (*pmnotification.SendResult, error) {
					display <- data["caller_display"]
					return &pmnotification.SendResult{SentCount: 1}, nil
				})
			mockCache.EXPECT().GroupRingGet(gomock.Any(), gomock.Any()).DoAndReturn(func(context.Context, uuid.UUID) (*cmpushring.GroupRing, error) {
				defer close(sent)
				return &cmpushring.GroupRing{}, nil
			})

			ringHandler := cmpushringhandler.NewPushRingHandler(mockReq, nil, mockCache)
			if !ringHandler.GroupStart(ctx, &cmpushring.GroupRing{Source: source, Anonymous: passed}, []uuid.UUID{referenceID}, time.Second) {
				t.Fatalf("Could not start the ring.")
			}

			select {
			case <-sent:
			case <-time.After(5 * time.Second):
				t.Fatalf("No notification.")
			}
			if got := <-display; got != tt.expectDisplay {
				t.Errorf("Wrong caller_display. anonymous: %q, expect: %q, got: %q", passed, tt.expectDisplay, got)
			}
		})
	}
}
