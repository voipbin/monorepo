package activeflowhandler

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
	commonservice "monorepo/bin-common-handler/models/service"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	cvmessage "monorepo/bin-conversation-manager/models/message"
	ememail "monorepo/bin-email-manager/models/email"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"
	"monorepo/bin-flow-manager/models/stack"
	"monorepo/bin-flow-manager/models/variable"
	"monorepo/bin-flow-manager/models/verification"
	"monorepo/bin-flow-manager/pkg/dbhandler"
	"monorepo/bin-flow-manager/pkg/stackmaphandler"
	"monorepo/bin-flow-manager/pkg/variablehandler"
)

// aiActiveflowStore keeps the activeflows in memory. The verification state and the variables stay in the cache of the
// embedded handler.
type aiActiveflowStore struct {
	dbhandler.DBHandler
	activeflows map[uuid.UUID]*activeflow.Activeflow
}

func (s *aiActiveflowStore) ActiveflowGet(_ context.Context, id uuid.UUID) (*activeflow.Activeflow, error) {
	res := *s.activeflows[id]
	return &res, nil
}

func (s *aiActiveflowStore) ActiveflowGetWithLock(ctx context.Context, id uuid.UUID) (*activeflow.Activeflow, error) {
	return s.ActiveflowGet(ctx, id)
}

func (s *aiActiveflowStore) ActiveflowReleaseLock(context.Context, uuid.UUID) error {
	return nil
}

func (s *aiActiveflowStore) ActiveflowUpdate(_ context.Context, id uuid.UUID, fields map[activeflow.Field]any) error {
	names := map[activeflow.Field]string{
		activeflow.FieldStatus:          "Status",
		activeflow.FieldCurrentStackID:  "CurrentStackID",
		activeflow.FieldCurrentAction:   "CurrentAction",
		activeflow.FieldForwardStackID:  "ForwardStackID",
		activeflow.FieldForwardActionID: "ForwardActionID",
		activeflow.FieldExecuteCount:    "ExecuteCount",
		activeflow.FieldStackMap:        "StackMap",
		activeflow.FieldExecutedActions: "ExecutedActions",
	}
	v := reflect.ValueOf(s.activeflows[id]).Elem()
	for field, value := range fields {
		v.FieldByName(names[field]).Set(reflect.ValueOf(value))
	}
	return nil
}

// A webchat flow that ends with ai_talk ends an activeflow for every visitor message, before the AI replies. The
// verification goes on over these activeflows: the AI starts it with the ended one, the next messages give the contact
// and the code in new ones, and only the stored state tells whether the visitor is verified.
func Test_VerificationAI_webchatEndedActiveflows(t *testing.T) {
	tests := []struct {
		name    string
		method  verification.Method
		contact string
		secret  string // the part of the contact that must not reach the AI
	}{
		{"sms", verification.MethodSMS, "my number is " + aiCallerPhone, aiCallerPhone},
		{"email", verification.MethodEmail, "my address is visitor@example.com", "visitor@example.com"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newAIWebchat(t)
			mc := gomock.NewController(t)
			notify := notifyhandler.NewMockNotifyHandler(mc)
			notify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()

			store := &aiActiveflowStore{DBHandler: w.h.db, activeflows: map[uuid.UUID]*activeflow.Activeflow{}}
			w.h.db = store
			w.h.variableHandler = variablehandler.NewVariableHandler(store, w.req)
			w.h.stackmapHandler = stackmaphandler.NewStackmapHandler()
			w.h.notifyHandler = notify
			ctx := context.Background()

			var input *verification.AIResult
			// ai-manager passes the message to the verification inside the start of the AI session.
			expectOwnedReferences(w.req, aiCustomer)
			w.req.EXPECT().AIV1ServiceTypeAIcallStart(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
				DoAndReturn(func(_ context.Context, _ any, _ uuid.UUID, activeflowID uuid.UUID, _ any, _ uuid.UUID, _ any, _ any) (*commonservice.Service, error) {
					res, err := w.h.VerificationAIInput(ctx, aiCustomer, w.conversationID, activeflowID)
					if err != nil {
						return nil, err
					}
					input = res
					serviceID := uuid.Must(uuid.NewV4())
					return &commonservice.Service{
						ID:          serviceID,
						Type:        commonservice.TypeAIcall,
						PushActions: []action.Action{{ID: serviceID, Type: action.TypeBlock}},
					}, nil
				}).Times(3)

			// read only while a verification waits for the message.
			messages := map[uuid.UUID]cvmessage.Message{}
			w.req.EXPECT().ConversationV1MessageList(gomock.Any(), "", uint64(1), gomock.Any()).
				DoAndReturn(func(_ context.Context, _ string, _ uint64, filters map[cvmessage.Field]any) ([]cvmessage.Message, error) {
					id, _ := filters[cvmessage.FieldID].(uuid.UUID)
					return []cvmessage.Message{messages[id]}, nil
				}).Times(2)

			// send runs the flow for a visitor message and returns its activeflow.
			send := func(text string) uuid.UUID {
				t.Helper()
				id := uuid.Must(uuid.NewV4())
				messageID := uuid.Must(uuid.NewV4())
				talk := action.Action{
					ID:     uuid.Must(uuid.NewV4()),
					Type:   action.TypeAITalk,
					Option: map[string]any{"assistance_type": "ai", "assistance_id": uuid.Must(uuid.NewV4()).String()},
				}
				store.activeflows[id] = &activeflow.Activeflow{
					Identity:       commonidentity.Identity{ID: id, CustomerID: aiCustomer},
					Status:         activeflow.StatusRunning,
					ReferenceType:  activeflow.ReferenceTypeConversation,
					ReferenceID:    w.conversationID,
					CurrentStackID: stack.IDMain,
					CurrentAction:  action.Action{ID: action.IDStart},
					StackMap:       map[uuid.UUID]*stack.Stack{stack.IDMain: {ID: stack.IDMain, Actions: []action.Action{talk}}},
				}
				if err := store.VariableCreate(ctx, &variable.Variable{ID: id, Variables: map[string]string{
					variableActiveflowReferenceID: w.conversationID.String(),
					verificationVariableMessageID: messageID.String(),
					verificationVariableText:      text,
				}}); err != nil {
					t.Fatalf("variables: %v", err)
				}
				messages[messageID] = cvmessage.Message{
					Identity:       commonidentity.Identity{ID: messageID},
					ConversationID: w.conversationID,
					Direction:      cvmessage.DirectionIncoming,
					Text:           text,
				}

				input = nil
				if _, err := w.h.ExecuteNextAction(ctx, id, action.IDStart); err != nil {
					t.Fatalf("execute: %v", err)
				}
				if status := store.activeflows[id].Status; status != activeflow.StatusEnded {
					t.Fatalf("the activeflow must have ended. status: %s", status)
				}
				return id
			}
			text := func(id uuid.UUID) string {
				t.Helper()
				vars, err := w.h.variableHandler.Get(ctx, id)
				if err != nil {
					t.Fatalf("variables: %v", err)
				}
				return vars.Variables[verificationVariableText]
			}
			request := func(activeflowID uuid.UUID) verification.AIStatus {
				t.Helper()
				w.activeflowID = activeflowID
				return w.start(t, tt.method).Status
			}
			// verified is the answer the gate of an mcp server reads.
			verified := func() bool {
				t.Helper()
				res, err := w.h.VerificationAIGet(ctx, aiCustomer, verification.ReferenceTypeConversation, w.conversationID)
				if err != nil {
					t.Fatalf("status: %v", err)
				}
				return res.Verified
			}

			question := "where is my order?"
			first := send(question)
			if input.Consumed || text(first) != question {
				t.Fatalf("a message without a verification is passed: %+v", input)
			}

			// the AI asks for the verification while it answers, after the activeflow has ended.
			if status := request(first); status != verification.AIStatusContactRequired || verified() {
				t.Fatalf("request: %s", status)
			}

			// the code is sent in the activeflow of the message that gave the contact.
			var emailActiveflowID uuid.UUID
			if tt.method == verification.MethodSMS {
				w.expectSMS(1)
			} else {
				w.req.EXPECT().EmailV1EmailSendRedacted(gomock.Any(), aiCustomer, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
					DoAndReturn(func(_ context.Context, _ uuid.UUID, activeflowID uuid.UUID, _ []commonaddress.Address, _ string, content string) (*ememail.Email, error) {
						emailActiveflowID = activeflowID
						w.bodies = append(w.bodies, content)
						return &ememail.Email{}, nil
					})
			}
			second := send(tt.contact)
			if !input.Consumed || input.Status != verification.AIStatusCodeRequired {
				t.Fatalf("contact: %+v", input)
			}
			if got := text(second); got != "" {
				t.Errorf("the contact stays in the variable: %q", got)
			}
			if strings.Contains(input.Message, tt.secret) {
				t.Errorf("the AI gets the contact: %q", input.Message)
			}
			if tt.method == verification.MethodEmail && emailActiveflowID != second {
				t.Errorf("the send belongs to another activeflow: %s", emailActiveflowID)
			}
			// asking again with the ended activeflow sends nothing more.
			if status := request(second); status != verification.AIStatusCodeRequired || verified() {
				t.Fatalf("request again: %s", status)
			}

			code := w.lastCode(t)
			third := send("the code is " + code)
			if !input.Consumed || input.Status != verification.AIStatusVerified {
				t.Fatalf("code: %+v", input)
			}
			if got := text(third); got != "" {
				t.Errorf("the code stays in the variable: %q", got)
			}
			if strings.Contains(input.Message, code) {
				t.Errorf("the AI gets the code: %q", input.Message)
			}

			if !verified() || request(third) != verification.AIStatusVerified {
				t.Errorf("the conversation must be verified")
			}
		})
	}
}
