package poppyhandler

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"

	pmpoppy "monorepo/bin-poppy-manager/models/poppy"

	"monorepo/bin-conversation-manager/models/conversation"
	"monorepo/bin-conversation-manager/models/message"
	"monorepo/bin-conversation-manager/models/poppy"
	"monorepo/bin-conversation-manager/pkg/dbhandler"
)

const (
	testPhoneA = "+15550000001"
	testPhoneB = "+15550000002"
)

func signedOwner(phone string, scopes ...string) poppy.Owner {
	o := testOwner()
	o.SignIn = &poppy.SignIn{PhoneNumber: phone, Scopes: scopes}
	return o
}

func boundState(id uuid.UUID, phone string) *poppy.State {
	st := testState(id)
	st.AccountPhoneNumber = phone
	st.AccountScope = "orders:read"
	return st
}

// Test_accountRules covers every cell of the ownership table of specification 8.2 on every operation of
// an existing conversation.
func Test_accountRules(t *testing.T) {
	ops := map[string]func(h *poppyHandler, o poppy.Owner) error{
		"events": func(h *poppyHandler, o poppy.Owner) error {
			_, err := h.EventList(context.Background(), o, testConvID, "", 0)
			return err
		},
		"message": func(h *poppyHandler, o poppy.Owner) error {
			_, err := h.MessageCreate(context.Background(), o, testConvID, "r1", "h", testFlowID, &poppy.Message{Text: "x"})
			return err
		},
		"handoff": func(h *poppyHandler, o poppy.Owner) error {
			_, err := h.Handoff(context.Background(), o, testConvID, "r1", "h")
			return err
		},
		"cancel": func(h *poppyHandler, o poppy.Owner) error {
			_, err := h.HandoffCancel(context.Background(), o, testConvID, "r1", "h")
			return err
		},
		"close": func(h *poppyHandler, o poppy.Owner) error {
			_, err := h.Close(context.Background(), o, testConvID, "r1", "h")
			return err
		},
		"direct": func(h *poppyHandler, o poppy.Owner) error {
			_, err := h.Create(context.Background(), o, "r1", "h", testFlowID, testConvID, "", &poppy.Message{Text: "x"})
			return err
		},
	}

	for name, op := range ops {
		for _, tt := range []struct {
			caller string
			owner  poppy.Owner
			reason string
		}{
			{"signed out", testOwner(), poppy.ReasonSignInRequired},
			{"another account", signedOwner(testPhoneB), poppy.ReasonConversationNotFound},
		} {
			t.Run(name+" "+tt.caller, func(t *testing.T) {
				e := newTestEnv(t)
				e.expectOwned(boundState(testConvID, testPhoneA))
				if name != "events" {
					e.expectNewRequest()
				}

				ve := assertVoipbinError(t, op(e.h, tt.owner), tt.reason)
				if tt.reason == poppy.ReasonSignInRequired {
					if ve.Status != cerrors.StatusUnauthenticated || len(ve.Details) != 1 || ve.Details[0]["scope"] != "orders:read" {
						t.Errorf("Wrong error. got: %+v", ve)
					}
				}
			})
		}
	}
}

func Test_accountRules_sameAccountContinues(t *testing.T) {
	e := newTestEnv(t)
	e.expectOwned(boundState(testConvID, testPhoneA))
	e.expectNewRequest()
	var w *poppy.Write
	e.expectWrite(&w, nil)
	e.notify.EXPECT().PublishWebhookEvent(gomock.Any(), testCustomerID, conversation.EventTypeConversationHandoffUpdated, gomock.Any())

	if _, err := e.h.Handoff(context.Background(), signedOwner(testPhoneA), testConvID, "r1", "h"); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if w.Self.ExpectAccount == nil || *w.Self.ExpectAccount != (poppy.Account{PhoneNumber: testPhoneA}) {
		t.Errorf("Wrong condition. got: %+v", w.Self)
	}
}

func Test_getOwned_binds(t *testing.T) {
	for _, tt := range []struct {
		name   string
		parent uuid.UUID
		id     uuid.UUID
		root   uuid.UUID
	}{
		{"a regular conversation", uuid.Nil, testConvID, testConvID},
		{"a Direct conversation binds its family", testConvID, testDirectID, testConvID},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEnv(t)
			unbound := testState(tt.id)
			unbound.ParentConversationID = tt.parent
			bound := boundState(tt.id, testPhoneA)
			bound.ParentConversationID = tt.parent
			e.db.EXPECT().ConversationGet(gomock.Any(), tt.id).Return(testConversation(tt.id), nil)
			gomock.InOrder(
				e.db.EXPECT().PoppyStateGet(gomock.Any(), tt.id).Return(unbound, nil),
				e.db.EXPECT().PoppyAccountBind(gomock.Any(), tt.root, poppy.Account{PhoneNumber: testPhoneA}, "a:x b:y").Return(nil),
				e.db.EXPECT().PoppyStateGet(gomock.Any(), tt.id).Return(bound, nil),
			)

			owner := signedOwner(testPhoneA, "b:y", "a:x")
			st, _, err := e.h.getOwned(context.Background(), &owner, tt.id)
			if err != nil || st.AccountPhoneNumber != testPhoneA {
				t.Errorf("Wrong match. got: %+v, %v", st, err)
			}
		})
	}
}

func Test_getOwned_bindLost(t *testing.T) {
	e := newTestEnv(t)
	e.db.EXPECT().ConversationGet(gomock.Any(), testConvID).Return(testConversation(testConvID), nil)
	gomock.InOrder(
		e.db.EXPECT().PoppyStateGet(gomock.Any(), testConvID).Return(testState(testConvID), nil),
		e.db.EXPECT().PoppyAccountBind(gomock.Any(), testConvID, poppy.Account{PhoneNumber: testPhoneB}, "").Return(nil),
		e.db.EXPECT().PoppyStateGet(gomock.Any(), testConvID).Return(boundState(testConvID, testPhoneA), nil),
	)

	owner := signedOwner(testPhoneB)
	_, _, err := e.h.getOwned(context.Background(), &owner, testConvID)
	assertVoipbinError(t, err, poppy.ReasonConversationNotFound)
}

// a signed out request that changes nothing must not be accepted when an account was bound meanwhile.
func Test_noChange_racingBinding(t *testing.T) {
	for name, closed := range map[string]bool{"handoff cancel": false, "close of a closed conversation": true} {
		t.Run(name, func(t *testing.T) {
			e := newTestEnv(t)
			unbound := testState(testConvID)
			unbound.Closed = closed
			bound := boundState(testConvID, testPhoneA)
			bound.Closed = closed
			e.db.EXPECT().ConversationGet(gomock.Any(), testConvID).Return(testConversation(testConvID), nil).AnyTimes()
			gomock.InOrder(
				e.db.EXPECT().PoppyStateGet(gomock.Any(), testConvID).Return(unbound, nil),
				e.db.EXPECT().PoppyStateGet(gomock.Any(), testConvID).Return(bound, nil),
			)
			e.expectNewRequest()
			e.db.EXPECT().PoppyWrite(gomock.Any(), gomock.Any()).Return(dbhandler.ErrConditionFailed)

			var err error
			if closed {
				_, err = e.h.Close(context.Background(), testOwner(), testConvID, "r1", "h")
			} else {
				_, err = e.h.HandoffCancel(context.Background(), testOwner(), testConvID, "r1", "h")
			}
			assertVoipbinError(t, err, poppy.ReasonSignInRequired)
		})
	}
}

func Test_EventList_boundWhileReading(t *testing.T) {
	e := newTestEnv(t)
	e.db.EXPECT().ConversationGet(gomock.Any(), testConvID).Return(testConversation(testConvID), nil)
	gomock.InOrder(
		e.db.EXPECT().PoppyStateGet(gomock.Any(), testConvID).Return(testState(testConvID), nil),
		e.db.EXPECT().PoppyEventList(gomock.Any(), testConvID, int64(0), gomock.Any()).Return([]*poppy.Event{{ID: "evt_1"}}, nil),
		e.db.EXPECT().PoppyStateGet(gomock.Any(), testConvID).Return(boundState(testConvID, testPhoneA), nil),
	)

	res, err := e.h.EventList(context.Background(), testOwner(), testConvID, "", 0)
	if res != nil {
		t.Errorf("Wrong match. expect: no events, got: %+v", res)
	}
	assertVoipbinError(t, err, poppy.ReasonSignInRequired)
}

func Test_replay_appliesAccountRules(t *testing.T) {
	for _, tt := range []struct {
		name   string
		owner  poppy.Owner
		reason string
	}{
		{"signed out", testOwner(), poppy.ReasonSignInRequired},
		{"another account", signedOwner(testPhoneB), poppy.ReasonConversationNotFound},
		{"same account", signedOwner(testPhoneA), ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEnv(t)
			e.db.EXPECT().PoppyRequestGet(gomock.Any(), gomock.Any(), "r1").Return(&poppy.Request{RequestHash: "h", ConversationID: testConvID}, nil)
			e.db.EXPECT().PoppyStateGet(gomock.Any(), testConvID).Return(boundState(testConvID, testPhoneA), nil)

			res, err := e.h.Handoff(context.Background(), tt.owner, testConvID, "r1", "h")
			if tt.reason == "" {
				if err != nil || res.ConversationID != testConvID.String() {
					t.Errorf("Wrong match. got: %v, %v", res, err)
				}
				return
			}
			assertVoipbinError(t, err, tt.reason)
		})
	}
}

func Test_Create_account(t *testing.T) {
	expectCreate := func(e *testEnv, w **poppy.Write) {
		e.expectNewRequest()
		e.expectWrite(w, nil)
		e.db.EXPECT().ConversationGet(gomock.Any(), gomock.Not(testConvID)).DoAndReturn(func(_ context.Context, id uuid.UUID) (*conversation.Conversation, error) {
			return testConversation(id), nil
		})
		e.db.EXPECT().MessageGet(gomock.Any(), gomock.Any()).Return(&message.Message{Identity: commonidentity.Identity{CustomerID: testCustomerID}}, nil)
		e.notify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Times(2)
	}

	t.Run("signed in binds at creation", func(t *testing.T) {
		e := newTestEnv(t)
		var w *poppy.Write
		expectCreate(e, &w)
		e.cv.EXPECT().ExecuteFlow(gomock.Any(), gomock.Any(), gomock.Any(), testFlowID, map[string]string{
			"voipbin.poppy.signed_in":      "true",
			"voipbin.poppy.scope":          "a:x b:y",
			"voipbin.poppy.email":          "",
			"voipbin.poppy.sign_in_method": "phone",
			"voipbin.poppy.phone_number":   testPhoneA,
			"voipbin.poppy.history":        "",
		}).Return(nil)

		if _, err := e.h.Create(context.Background(), signedOwner(testPhoneA, "b:y", "a:x"), "r1", "h", testFlowID, uuid.Nil, "", &poppy.Message{Text: "x"}); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		if w.NewState.AccountPhoneNumber != testPhoneA || w.NewState.AccountScope != "a:x b:y" {
			t.Errorf("Wrong state. got: %+v", w.NewState)
		}
	})

	t.Run("signed out carries empty variables", func(t *testing.T) {
		e := newTestEnv(t)
		var w *poppy.Write
		expectCreate(e, &w)
		e.cv.EXPECT().ExecuteFlow(gomock.Any(), gomock.Any(), gomock.Any(), testFlowID, map[string]string{
			"voipbin.poppy.signed_in":      "false",
			"voipbin.poppy.scope":          "",
			"voipbin.poppy.email":          "",
			"voipbin.poppy.sign_in_method": "",
			"voipbin.poppy.phone_number":   "",
			"voipbin.poppy.history":        "",
		}).Return(nil)

		if _, err := e.h.Create(context.Background(), testOwner(), "r1", "h", testFlowID, uuid.Nil, "", &poppy.Message{Text: "x"}); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		if w.NewState.AccountPhoneNumber != "" {
			t.Errorf("Wrong state. got: %+v", w.NewState)
		}
	})

	t.Run("a Direct conversation takes the account of its parent", func(t *testing.T) {
		e := newTestEnv(t)
		var w *poppy.Write
		expectCreate(e, &w)
		e.expectOwned(boundState(testConvID, testPhoneA))
		e.cv.EXPECT().ExecuteFlow(gomock.Any(), gomock.Any(), gomock.Any(), testFlowID, gomock.Any()).Return(nil)

		if _, err := e.h.Create(context.Background(), signedOwner(testPhoneA, "other:scope"), "r1", "h", testFlowID, testConvID, "", &poppy.Message{Text: "x"}); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		if w.NewState.AccountPhoneNumber != testPhoneA || w.NewState.AccountScope != "orders:read" {
			t.Errorf("Wrong state. got: %+v", w.NewState)
		}
		if w.Parent.ExpectAccount == nil || *w.Parent.ExpectAccount != (poppy.Account{PhoneNumber: testPhoneA}) {
			t.Errorf("Wrong parent condition. got: %+v", w.Parent)
		}
	})
}

func Test_signInVariables_history(t *testing.T) {
	owner := signedOwner(testPhoneA, pmpoppy.ScopeHistory)

	t.Run("oldest first", func(t *testing.T) {
		e := newTestEnv(t)
		e.db.EXPECT().PoppyHistoryList(gomock.Any(), testCustomerID, testPoppyID, poppy.Account{PhoneNumber: testPhoneA}, testConvID, poppy.HistoryMax).Return([]*poppy.HistoryMessage{
			{Role: "company", Text: "<second>", CreatedAt: "t2"},
			{Role: "user", Text: "first", CreatedAt: "t1"},
		}, nil)

		got := e.h.signInVariables(context.Background(), &owner, testConvID)["voipbin.poppy.history"]
		want := `[{"role":"user","text":"first","created_at":"t1"},{"role":"company","text":"<second>","created_at":"t2"}]`
		if got != want {
			t.Errorf("Wrong history. expect: %s, got: %s", want, got)
		}
	})

	t.Run("a failed read gives an empty history", func(t *testing.T) {
		e := newTestEnv(t)
		e.db.EXPECT().PoppyHistoryList(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, errors.New("db down"))

		res := e.h.signInVariables(context.Background(), &owner, testConvID)
		if res["voipbin.poppy.history"] != "" || res["voipbin.poppy.signed_in"] != "true" {
			t.Errorf("Wrong variables. got: %v", res)
		}
	})
}

func Test_encodeHistory_limits(t *testing.T) {
	decode := func(s string) []poppy.HistoryMessage {
		res := []poppy.HistoryMessage{}
		if err := json.Unmarshal([]byte(s), &res); err != nil {
			t.Fatalf("Wrong json. err: %v", err)
		}
		return res
	}

	if got := encodeHistory(nil, poppy.HistoryMaxBytes); got != "" {
		t.Errorf("Wrong match. expect: empty, got: %s", got)
	}

	many := []*poppy.HistoryMessage{}
	for range 20 {
		many = append(many, &poppy.HistoryMessage{Role: "user", Text: strings.Repeat("a", 1000)})
	}
	many[0].Text = "newest"
	got := encodeHistory(many, poppy.HistoryMaxBytes)
	res := decode(got)
	if len(got) > poppy.HistoryMaxBytes || len(res) >= 20 || res[len(res)-1].Text != "newest" {
		t.Errorf("Wrong history. length: %d, messages: %d", len(got), len(res))
	}

	for _, text := range []string{strings.Repeat("가", 5000), strings.Repeat("\"\n", 6000), strings.Repeat("\x01", 9000)} {
		got = encodeHistory([]*poppy.HistoryMessage{{Role: "user", Text: text}}, poppy.HistoryMaxBytes)
		res = decode(got)
		if len(got) > poppy.HistoryMaxBytes || len(res) != 1 || !utf8.ValidString(res[0].Text) || !strings.HasPrefix(text, res[0].Text) {
			t.Errorf("Wrong history. length: %d", len(got))
		}
	}
}

func Test_AuthorizationRequest(t *testing.T) {
	config := &pmpoppy.Poppy{SignInEnabled: true, SignInScopes: []pmpoppy.Scope{{Name: "orders:read"}}}

	tests := []struct {
		name   string
		scope  string
		setup  func(e *testEnv, st *poppy.State)
		reason string
		want   string
	}{
		{name: "records the event", scope: " orders:read   voipbin:history ", want: "orders:read voipbin:history"},
		{name: "another customer", scope: "orders:read", setup: func(_ *testEnv, st *poppy.State) { st.CustomerID = testFlowID }, reason: poppy.ReasonConversationNotFound},
		{name: "closed", scope: "orders:read", setup: func(_ *testEnv, st *poppy.State) { st.Closed = true }, reason: poppy.ReasonConversationClosed},
		{name: "empty scope", scope: "  ", reason: poppy.ReasonInvalidRequest},
		{name: "unknown scope", scope: "orders:read orders:write", reason: poppy.ReasonInvalidRequest},
		{name: "reserved name", scope: "poppy:direct", reason: poppy.ReasonInvalidRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEnv(t)
			st := testState(testConvID)
			if tt.setup != nil {
				tt.setup(e, st)
			}
			e.db.EXPECT().PoppyStateGet(gomock.Any(), testConvID).Return(st, nil)
			e.db.EXPECT().ConversationGet(gomock.Any(), testConvID).Return(testConversation(testConvID), nil).MaxTimes(1)
			e.req.EXPECT().PoppyV1PoppyGet(gomock.Any(), testCustomerID, testPoppyID).Return(config, nil).MaxTimes(1)
			var w *poppy.Write
			if tt.reason == "" {
				e.expectWrite(&w, nil)
			}

			err := e.h.AuthorizationRequest(context.Background(), testCustomerID, testConvID, tt.scope)
			if tt.reason != "" {
				assertVoipbinError(t, err, tt.reason)
				return
			}
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			ev := w.Self.Events[0]
			if ev.Type != poppy.EventTypeAuthorization || ev.Error != "insufficient_scope" || ev.Scope != tt.want || !w.Self.RequireOpen || w.Self.Pending != poppy.PendingNone {
				t.Errorf("Wrong event. got: %+v, %+v", ev, w.Self)
			}
		})
	}
}

func Test_AuthorizationRequest_signInOff(t *testing.T) {
	e := newTestEnv(t)
	e.expectOwned(testState(testConvID))
	e.req.EXPECT().PoppyV1PoppyGet(gomock.Any(), testCustomerID, testPoppyID).Return(&pmpoppy.Poppy{}, nil)

	err := e.h.AuthorizationRequest(context.Background(), testCustomerID, testConvID, "voipbin:history")
	assertVoipbinError(t, err, poppy.ReasonInvalidRequest)
}

// email sign-in alone is enough for a Flow to ask the user to sign in.
func Test_AuthorizationRequest_emailOnly(t *testing.T) {
	e := newTestEnv(t)
	e.expectOwned(testState(testConvID))
	e.req.EXPECT().PoppyV1PoppyGet(gomock.Any(), testCustomerID, testPoppyID).Return(&pmpoppy.Poppy{SignInEmailEnabled: true}, nil)
	var w *poppy.Write
	e.expectWrite(&w, nil)

	if err := e.h.AuthorizationRequest(context.Background(), testCustomerID, testConvID, "voipbin:history"); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
}

// every write of a request on a conversation requires the account that the request was checked against,
// so a request can not slip past a binding made at the same time.
func Test_writes_requireAccount(t *testing.T) {
	ops := map[string]struct {
		pending bool
		call    func(h *poppyHandler, o poppy.Owner) error
	}{
		"message": {call: func(h *poppyHandler, o poppy.Owner) error {
			_, err := h.MessageCreate(context.Background(), o, testConvID, "r1", "h", uuid.Nil, &poppy.Message{Context: []byte(`{"a":"b"}`)})
			return err
		}},
		"handoff": {call: func(h *poppyHandler, o poppy.Owner) error {
			_, err := h.Handoff(context.Background(), o, testConvID, "r1", "h")
			return err
		}},
		"cancel": {pending: true, call: func(h *poppyHandler, o poppy.Owner) error {
			_, err := h.HandoffCancel(context.Background(), o, testConvID, "r1", "h")
			return err
		}},
		"close": {call: func(h *poppyHandler, o poppy.Owner) error {
			_, err := h.Close(context.Background(), o, testConvID, "r1", "h")
			return err
		}},
	}
	for name, op := range ops {
		t.Run(name, func(t *testing.T) {
			e := newTestEnv(t)
			st := testState(testConvID)
			if op.pending {
				st.Handoff = poppy.HandoffPending
			}
			e.expectOwned(st)
			e.expectNewRequest()
			var w *poppy.Write
			e.expectWrite(&w, nil)
			e.notify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()

			if err := op.call(e.h, testOwner()); err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if w.Self == nil || w.Self.ExpectAccount == nil || *w.Self.ExpectAccount != (poppy.Account{}) {
				t.Errorf("Wrong condition. got: %+v", w.Self)
			}
		})
	}
}
