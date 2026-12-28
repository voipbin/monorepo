package poppyhandler

import (
	"context"
	"testing"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	commonidentity "monorepo/bin-common-handler/models/identity"
	pmpoppy "monorepo/bin-poppy-manager/models/poppy"

	"monorepo/bin-conversation-manager/models/conversation"
	"monorepo/bin-conversation-manager/models/message"
	"monorepo/bin-conversation-manager/models/poppy"
)

const (
	testEmailA = "a@example.com"
	testEmailB = "b@example.com"
)

func emailOwner(email string, scopes ...string) poppy.Owner {
	o := testOwner()
	o.SignIn = &poppy.SignIn{Email: email, Scopes: scopes}
	return o
}

// Test_checkAccount_email: phone accounts, email accounts and two addresses do not reach each other,
// and a row with the marker but no address is open to nobody.
func Test_checkAccount_email(t *testing.T) {
	phoneState := boundState(testConvID, testPhoneA)
	emailState := boundState(testConvID, poppy.AccountEmailMarker)
	emailState.AccountEmail = testEmailA
	brokenState := boundState(testConvID, poppy.AccountEmailMarker)

	tests := []struct {
		name  string
		owner poppy.Owner
		state *poppy.State

		expectReason string
	}{
		{name: "the same address", owner: emailOwner(testEmailA), state: emailState},
		{name: "another address", owner: emailOwner(testEmailB), state: emailState, expectReason: poppy.ReasonConversationNotFound},
		{name: "a plus part is another account", owner: emailOwner("a+x@example.com"), state: emailState, expectReason: poppy.ReasonConversationNotFound},
		{name: "a phone request on an email conversation", owner: signedOwner(testPhoneA), state: emailState, expectReason: poppy.ReasonConversationNotFound},
		{name: "an email request on a phone conversation", owner: emailOwner(testEmailA), state: phoneState, expectReason: poppy.ReasonConversationNotFound},
		{name: "a signed out request", owner: testOwner(), state: emailState, expectReason: poppy.ReasonSignInRequired},
		{name: "no address stored", owner: emailOwner(testEmailA), state: brokenState, expectReason: poppy.ReasonConversationNotFound},
		{name: "no address stored, phone request", owner: signedOwner(testPhoneA), state: brokenState, expectReason: poppy.ReasonConversationNotFound},
		{name: "no address stored, signed out", owner: testOwner(), state: brokenState, expectReason: poppy.ReasonSignInRequired},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkAccount(&tt.owner, tt.state)
			if tt.expectReason == "" {
				if err != nil {
					t.Errorf("Wrong match. expect: ok, got: %v", err)
				}
				return
			}
			assertVoipbinError(t, err, tt.expectReason)
		})
	}
}

// Test_Create_emailDirect: a Direct conversation takes the email account of its parent.
func Test_Create_emailDirect(t *testing.T) {
	e := newTestEnv(t)
	var w *poppy.Write
	e.expectNewRequest()
	e.expectWrite(&w, nil)
	e.db.EXPECT().ConversationGet(gomock.Any(), gomock.Not(testConvID)).DoAndReturn(func(_ context.Context, id uuid.UUID) (*conversation.Conversation, error) {
		return testConversation(id), nil
	})
	e.db.EXPECT().MessageGet(gomock.Any(), gomock.Any()).Return(&message.Message{Identity: commonidentity.Identity{CustomerID: testCustomerID}}, nil)
	e.notify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Times(2)
	parent := boundState(testConvID, poppy.AccountEmailMarker)
	parent.AccountEmail = testEmailA
	e.expectOwned(parent)
	e.cv.EXPECT().ExecuteFlow(gomock.Any(), gomock.Any(), gomock.Any(), testFlowID, gomock.Any()).Return(nil)
	e.db.EXPECT().PoppyHistoryList(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, nil).AnyTimes()

	if _, err := e.h.Create(context.Background(), emailOwner(testEmailA), "r1", "h", testFlowID, testConvID, "", &poppy.Message{Text: "x"}); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if w.NewState.Account() != parent.Account() {
		t.Errorf("Wrong account. got: %+v", w.NewState.Account())
	}
}

func Test_signInVariables_email(t *testing.T) {
	e := newTestEnv(t)
	owner := emailOwner(testEmailA, pmpoppy.ScopeHistory)
	e.db.EXPECT().PoppyHistoryList(gomock.Any(), testCustomerID, testPoppyID,
		poppy.Account{PhoneNumber: poppy.AccountEmailMarker, Email: testEmailA}, testConvID, poppy.HistoryMax).
		Return([]*poppy.HistoryMessage{{Role: "user", Text: "earlier", CreatedAt: "t1"}}, nil)

	res := e.h.signInVariables(context.Background(), &owner, testConvID)
	for k, v := range map[string]string{
		"voipbin.poppy.signed_in":      "true",
		"voipbin.poppy.sign_in_method": "email",
		"voipbin.poppy.email":          testEmailA,
		"voipbin.poppy.phone_number":   "",
	} {
		if got, ok := res[k]; !ok || got != v {
			t.Errorf("Wrong variable. key: %s, expect: %q, got: %q", k, v, got)
		}
	}
	if res["voipbin.poppy.history"] == "" {
		t.Errorf("Wrong match. expect: a history")
	}
}
