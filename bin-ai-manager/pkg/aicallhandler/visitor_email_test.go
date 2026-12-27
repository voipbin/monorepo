package aicallhandler

import (
	"context"
	"reflect"
	"strings"
	"testing"

	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/logtest"
	"monorepo/bin-common-handler/pkg/requesthandler"

	kmkase "monorepo/bin-contact-manager/models/kase"
	cvconversation "monorepo/bin-conversation-manager/models/conversation"
	cvmessage "monorepo/bin-conversation-manager/models/message"
	fmvariable "monorepo/bin-flow-manager/models/variable"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-ai-manager/models/aicall"
	"monorepo/bin-ai-manager/models/message"
)

func Test_findEmailAddresses(t *testing.T) {
	tests := []struct {
		name string
		text string

		expect []string
	}{
		{"empty", "", []string{}},
		{"no address", "please call me back", []string{}},
		{"plain", "kim@example.com", []string{"kim@example.com"}},
		{"trailing period", "kim@example.com.", []string{"kim@example.com"}},
		{"trailing exclamation mark", "kim@example.com!", []string{"kim@example.com"}},
		{"korean after", "kim@example.com입니다", []string{"kim@example.com"}},
		{"korean before", "메일은kim@example.com", []string{"kim@example.com"}},
		{"equals sign before", "mail=kim@example.com", []string{"kim@example.com"}},
		{"angle brackets", "<kim@example.com>", []string{"kim@example.com"}},
		{"single quotes", "'kim@example.com'", []string{"kim@example.com"}},
		{"leading dots and trailing hyphen", "...kim@example.com-", []string{"kim@example.com"}},
		{"upper case is lowered", "Kim@Example.COM", []string{"kim@example.com"}},
		{"apostrophe and plus in the local part", "o'brien+vip@example.co.kr", []string{"o'brien+vip@example.co.kr"}},
		{"several in the order written", "old@example.com, then new@example.com", []string{"old@example.com", "new@example.com"}},
		{"a longer local part is another address", "john@example.com", []string{"john@example.com"}},
		{"underscore then korean is not a longer address", "kim@example.com_입니다", []string{"kim@example.com"}},
		{"tail of a longer local part", "joséa@example.com", []string{}},
		{"head of a longer domain", "kim@mail.exämple.de", []string{}},
		{"head of a longer domain after a hyphen", "kim@mail.ex-ämple.de", []string{}},
		{"head of a domain with a further label", "kim@mail.example.\u00e9vora", []string{}},
		{"tail of a decomposed local part", "jose\u0301a@example.com", []string{}},
		{"head of a decomposed domain", "kim@mail.cafe\u0301.com", []string{}},
		{"after an emoji with a variation selector", "\u2709\ufe0fkim@example.com", []string{"kim@example.com"}},
		{"variation selector after", "kim@example.com\ufe0f", []string{"kim@example.com"}},
		{"head of a domain with an underscore", "kim@a.my_corp.com", []string{}},
		{"no top level domain", "kim@example", []string{}},
		{"numeric top level domain", "kim@10.0.0.1", []string{}},
		{"dot at the end of the local part", "kim.@example.com", []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if res := findEmailAddresses(tt.text); !reflect.DeepEqual(res, tt.expect) {
				t.Errorf("Wrong match. text: %q, expect: %q, got: %q", tt.text, tt.expect, res)
			}
		})
	}
}

func Test_toolHandleCaseCreate_webchat(t *testing.T) {
	customerID := uuid.FromStringOrNil("5c1f2c10-c001-11f0-9000-000000000002")
	conversationID := uuid.FromStringOrNil("5c1f2c10-c001-11f0-9000-000000000004")
	caseID := uuid.FromStringOrNil("5c1f2c10-c001-11f0-9000-000000000006")

	incoming := func(text string) cvmessage.Message {
		return cvmessage.Message{Direction: cvmessage.DirectionIncoming, Text: text}
	}
	outgoing := func(text string) cvmessage.Message {
		return cvmessage.Message{Direction: cvmessage.DirectionOutgoing, Text: text}
	}

	const msgNoEmail = "No case was created: the visitor has not typed an email address in this web chat. A case can be created only after the visitor types their email address in a chat message."
	const msgUnreadable = "No case was created: the messages of this web chat could not be read, so the visitor's email address could not be checked."

	tests := []struct {
		name string

		arguments string

		// newest first, as conversation-manager returns them
		responseMessages []cvmessage.Message
		responseListErr  error
		responseErr      error

		expectCreate  bool
		expectDetail  string
		expectResult  string
		expectMessage string
	}{
		{
			name:             "no message",
			arguments:        `{"name":"secretname","detail":"secretdetail"}`,
			responseMessages: []cvmessage.Message{},
			expectResult:     "failed",
			expectMessage:    msgNoEmail,
		},
		{
			name:             "only an invalid address",
			arguments:        `{"detail":"Email: kim@example.com"}`,
			responseMessages: []cvmessage.Message{incoming("my address is kim@example"), incoming("secretdetail")},
			expectResult:     "failed",
			expectMessage:    msgNoEmail,
		},
		{
			name:             "address only in AI or agent messages",
			arguments:        `{"detail":"Email: agent@example.com"}`,
			responseMessages: []cvmessage.Message{outgoing("write to agent@example.com"), incoming("hello")},
			expectResult:     "failed",
			expectMessage:    msgNoEmail,
		},
		{
			name:             "list fails",
			arguments:        `{"detail":"Email: kim@example.com"}`,
			responseListErr:  errTest,
			expectResult:     "failed",
			expectMessage:    msgUnreadable,
			responseMessages: nil,
		},
		{
			name:             "address typed in an earlier message, detail empty",
			arguments:        `{}`,
			responseMessages: []cvmessage.Message{incoming("it does not work"), incoming("kim@example.com입니다")},
			expectCreate:     true,
			expectDetail:     "Email: kim@example.com",
			expectResult:     "success",
			expectMessage:    "Case created successfully.",
		},
		{
			name:      "newest message wins and its last address",
			arguments: `{"detail":"secretdetail"}`,
			responseMessages: []cvmessage.Message{
				incoming("thanks"),
				incoming("not first@example.com but second@example.com"),
				incoming("zero@example.com"),
			},
			expectCreate:  true,
			expectDetail:  "Email: second@example.com\nsecretdetail",
			expectResult:  "success",
			expectMessage: "Case created successfully.",
		},
		{
			name:             "detail already has the address",
			arguments:        `{"detail":"contact KIM@example.com. secretdetail"}`,
			responseMessages: []cvmessage.Message{incoming("kim@example.com")},
			expectCreate:     true,
			expectDetail:     "contact KIM@example.com. secretdetail",
			expectResult:     "success",
			expectMessage:    "Case created successfully.",
		},
		{
			name:             "the AI writes an address the visitor never typed",
			arguments:        `{"detail":"Email: made@example.com\nsecretdetail"}`,
			responseMessages: []cvmessage.Message{incoming("kim@example.com")},
			expectCreate:     true,
			expectDetail:     "Email: kim@example.com\nEmail: made@example.com\nsecretdetail",
			expectResult:     "success",
			expectMessage:    "Case created successfully.",
		},
		{
			name:             "the visitor corrects the address and the AI writes the old one",
			arguments:        `{"detail":"Email: old@example.com"}`,
			responseMessages: []cvmessage.Message{incoming("sorry, new@example.com"), incoming("old@example.com")},
			expectCreate:     true,
			expectDetail:     "Email: old@example.com",
			expectResult:     "success",
			expectMessage:    "Case created successfully.",
		},
		{
			name:             "the last address is someone else's",
			arguments:        `{"detail":"secretdetail"}`,
			responseMessages: []cvmessage.Message{incoming("I wrote to support@example.com"), incoming("kim@example.com")},
			expectCreate:     true,
			expectDetail:     "Email: support@example.com\nsecretdetail",
			expectResult:     "success",
			expectMessage:    "Case created successfully.",
		},
		{
			name:             "the AI writes only the other address the visitor typed",
			arguments:        `{"detail":"support@example.com did not answer"}`,
			responseMessages: []cvmessage.Message{incoming("I wrote to support@example.com"), incoming("kim@example.com")},
			expectCreate:     true,
			expectDetail:     "support@example.com did not answer",
			expectResult:     "success",
			expectMessage:    "Case created successfully.",
		},
		{
			name:             "a part of an address is another address",
			arguments:        `{"detail":"Email: n@example.com"}`,
			responseMessages: []cvmessage.Message{incoming("john@example.com")},
			expectCreate:     true,
			expectDetail:     "Email: john@example.com\nEmail: n@example.com",
			expectResult:     "success",
			expectMessage:    "Case created successfully.",
		},
		{
			name:             "a case already exists",
			arguments:        `{}`,
			responseMessages: []cvmessage.Message{incoming("kim@example.com")},
			responseErr:      errTest,
			expectCreate:     true,
			expectDetail:     "Email: kim@example.com",
			expectResult:     "failed",
			expectMessage:    errTest.Error(),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			logs := logtest.New(t)

			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &aicallHandler{reqHandler: mockReq}
			ctx := context.Background()

			c := &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("5c1f2c10-c001-11f0-9000-000000000001"),
					CustomerID: customerID,
				},
				ActiveflowID:  uuid.FromStringOrNil("5c1f2c10-c001-11f0-9000-000000000003"),
				ReferenceType: aicall.ReferenceTypeConversation,
				ReferenceID:   conversationID,
			}
			tool := &message.ToolCall{
				ID:       "5c1f2c10-c001-11f0-9000-000000000005",
				Type:     message.ToolTypeFunction,
				Function: message.FunctionCall{Name: message.FunctionCallNameCaseCreate, Arguments: tt.arguments},
			}

			mockReq.EXPECT().ConversationV1ConversationGet(ctx, conversationID).Return(&cvconversation.Conversation{
				Type: cvconversation.TypeWebchat,
				Self: commonaddress.Address{Type: commonaddress.TypeWebchat, Target: "widget"},
				Peer: commonaddress.Address{Type: commonaddress.TypeWebSession, Target: "session"},
			}, nil)
			mockReq.EXPECT().FlowV1VariableGet(ctx, c.ActiveflowID).Return(&fmvariable.Variable{}, nil)
			mockReq.EXPECT().ConversationV1MessageList(ctx, "", uint64(100), map[cvmessage.Field]any{
				cvmessage.FieldConversationID: conversationID,
				cvmessage.FieldCustomerID:     customerID,
				cvmessage.FieldDirection:      cvmessage.DirectionIncoming,
				cvmessage.FieldDeleted:        false,
			}).Return(tt.responseMessages, tt.responseListErr)

			if tt.expectCreate {
				var res *kmkase.Case
				if tt.responseErr == nil {
					res = &kmkase.Case{ID: caseID}
					mockReq.EXPECT().FlowV1VariableSetVariable(ctx, c.ActiveflowID, map[string]string{"contact_case_id": caseID.String()}).Return(nil)
				}
				mockReq.EXPECT().ContactV1CaseCreate(
					ctx, customerID, gomock.Any(), gomock.Any(), "conversation_message", gomock.Any(), tt.expectDetail, conversationID.String(),
				).Return(res, tt.responseErr)
			}

			res := h.toolHandleCaseCreate(ctx, c, tool)

			if res.Result != tt.expectResult || res.Message != tt.expectMessage {
				t.Errorf("Wrong match. expect: %s %q, got: %s %q", tt.expectResult, tt.expectMessage, res.Result, res.Message)
			}
			if strings.Contains(res.Message, "@") {
				t.Errorf("Wrong match. the result message must not hold an address. got: %q", res.Message)
			}
			logs.AssertAbsent(t, "@example", "secretname", "secretdetail")
		})
	}
}

// Test_toolHandleCaseCreate_otherConversationTypes pins that only a web chat
// reads the messages: the mock fails the test on any call it does not expect.
func Test_toolHandleCaseCreate_otherConversationTypes(t *testing.T) {
	tests := []struct {
		name string

		conversationType cvconversation.Type
		variables        map[string]string

		expectCreate bool
	}{
		{"sms", cvconversation.TypeMessage, nil, true},
		{"line", cvconversation.TypeLine, nil, true},
		{"whatsapp", cvconversation.TypeWhatsApp, nil, true},
		{"kakaotalk", cvconversation.TypeKakaoTalk, nil, true},
		{"web chat with a case in the activeflow", cvconversation.TypeWebchat, map[string]string{"contact_case_id": "6c1f2c10-c001-11f0-9000-000000000099"}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &aicallHandler{reqHandler: mockReq}
			ctx := context.Background()

			c := &aicall.AIcall{
				ActiveflowID:  uuid.FromStringOrNil("6c1f2c10-c001-11f0-9000-000000000003"),
				ReferenceType: aicall.ReferenceTypeConversation,
				ReferenceID:   uuid.FromStringOrNil("6c1f2c10-c001-11f0-9000-000000000004"),
			}
			tool := &message.ToolCall{
				ID:       "6c1f2c10-c001-11f0-9000-000000000005",
				Function: message.FunctionCall{Name: message.FunctionCallNameCaseCreate, Arguments: `{"detail":"d"}`},
			}

			mockReq.EXPECT().ConversationV1ConversationGet(ctx, c.ReferenceID).Return(&cvconversation.Conversation{
				Type: tt.conversationType,
				Peer: commonaddress.Address{Type: commonaddress.TypeTel, Target: "+15550000001"},
			}, nil)
			mockReq.EXPECT().FlowV1VariableGet(ctx, c.ActiveflowID).Return(&fmvariable.Variable{Variables: tt.variables}, nil)
			if tt.expectCreate {
				mockReq.EXPECT().ContactV1CaseCreate(
					ctx, c.CustomerID, gomock.Any(), gomock.Any(), "conversation_message", "", "d", c.ReferenceID.String(),
				).Return(&kmkase.Case{}, nil)
				mockReq.EXPECT().FlowV1VariableSetVariable(ctx, c.ActiveflowID, gomock.Any()).Return(nil)
			}

			if res := h.toolHandleCaseCreate(ctx, c, tool); res.Result != "success" {
				t.Errorf("Wrong match. expect: success, got: %s %q", res.Result, res.Message)
			}
		})
	}
}
