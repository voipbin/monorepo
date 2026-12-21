package poppy

import (
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid"
)

func Test_State_Working(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	recent := now.Add(-time.Minute)
	old := now.Add(-WorkingTimeout - time.Second)

	tests := []struct {
		name   string
		state  State
		expect bool
	}{
		{"no pending request", State{}, false},
		{"pending and recent", State{PendingRequests: 1, TMPending: &recent}, true},
		{"pending and stale", State{PendingRequests: 2, TMPending: &old}, false},
		{"pending without a time", State{PendingRequests: 1}, false},
		{"closed", State{PendingRequests: 1, TMPending: &recent, Closed: true}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.state.Working(now); got != tt.expect {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expect, got)
			}
		})
	}
}

func Test_Owner(t *testing.T) {
	id := uuid.FromStringOrNil("11111111-0000-0000-0000-000000000001")
	ok := Owner{CustomerID: id, PoppyID: id, ClientID: "c", UserID: "u"}

	if err := ok.Validate(); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}

	bad := []Owner{
		{PoppyID: id, ClientID: "c", UserID: "u"},
		{CustomerID: id, ClientID: "c", UserID: "u"},
		{CustomerID: id, PoppyID: id, UserID: "u"},
		{CustomerID: id, PoppyID: id, ClientID: "c"},
		{CustomerID: id, PoppyID: id, ClientID: strings.Repeat("a", ClientIDMaxBytes+1), UserID: "u"},
		{CustomerID: id, PoppyID: id, ClientID: "c", UserID: strings.Repeat("a", UserIDMaxBytes+1)},
	}
	for i, o := range bad {
		if err := o.Validate(); err == nil {
			t.Errorf("Wrong match. index: %d, expect: error", i)
		}
	}

	// the hash separates the parts: a different split of the same characters is a different owner.
	a := Owner{CustomerID: id, PoppyID: id, ClientID: "ab", UserID: "c"}
	b := Owner{CustomerID: id, PoppyID: id, ClientID: "a", UserID: "bc"}
	if a.Hash() == b.Hash() {
		t.Errorf("Wrong match. expect: different hashes")
	}
	// ids are case sensitive.
	c := Owner{CustomerID: id, PoppyID: id, ClientID: "AB", UserID: "c"}
	if a.Hash() == c.Hash() {
		t.Errorf("Wrong match. expect: a case sensitive hash")
	}

	st := &State{CustomerID: id, PoppyID: id, ClientID: "ab", UserID: "c"}
	if !a.Matches(st) || c.Matches(st) || b.Matches(st) {
		t.Errorf("Wrong match. expect: a byte comparison")
	}
}

func Test_ValidateRequest(t *testing.T) {
	tests := []struct {
		name string
		id   string
		hash string
		ok   bool
	}{
		{"url safe", "AbC-_09", "h", true},
		{"max length", strings.Repeat("a", RequestIDMaxBytes), "h", true},
		{"empty", "", "h", false},
		{"too long", strings.Repeat("a", RequestIDMaxBytes+1), "h", false},
		{"space", "a b", "h", false},
		{"slash", "a/b", "h", false},
		{"long hash", "a", strings.Repeat("h", RequestHashMaxBytes+1), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := ValidateRequest(tt.id, tt.hash); (err == nil) != tt.ok {
				t.Errorf("Wrong match. expect ok: %v, got: %v", tt.ok, err)
			}
		})
	}
}

func Test_Message_Validate(t *testing.T) {
	tests := []struct {
		name    string
		msg     Message
		ok      bool
		trigger bool
	}{
		{"text", Message{Text: "hi"}, true, true},
		{"data", Message{Data: []byte(`{"a":1}`)}, true, true},
		{"extensions", Message{Extensions: []byte(`{"a":1}`)}, true, true},
		{"context only", Message{Context: []byte(`{"a":1}`)}, true, false},
		{"empty", Message{}, false, false},
		{"null fields are absent", Message{Text: "hi", Data: []byte(`null`), Context: []byte(`null`), Extensions: []byte(` null `)}, true, true},
		{"only null fields", Message{Data: []byte(`null`), Context: []byte(`null`), Extensions: []byte(`null`)}, false, false},
		{"null data with context", Message{Data: []byte(`null`), Context: []byte(`{"a":1}`)}, true, false},
		{"data not an object", Message{Data: []byte(`[1]`)}, false, true},
		{"context not an object", Message{Context: []byte(`"x"`)}, false, false},
		{"text too long", Message{Text: strings.Repeat("a", TextMaxBytes+1)}, false, true},
		{"too large", Message{Text: strings.Repeat("a", TextMaxBytes), Data: []byte(`{"k":"` + strings.Repeat("b", MessageMaxBytes) + `"}`)}, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := tt.msg
			if err := m.Validate("req-1"); (err == nil) != tt.ok {
				t.Errorf("Wrong match. expect ok: %v, got: %v", tt.ok, err)
			}
			if got := m.TriggersFlow(); got != tt.trigger {
				t.Errorf("Wrong match. expect trigger: %v, got: %v", tt.trigger, got)
			}
		})
	}

	t.Run("the server owns the id and the role", func(t *testing.T) {
		m := Message{ID: "forged", Role: RoleCompany, Text: "hi", Author: &Author{Type: "bogus"}}
		if err := m.Validate("req-1"); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		if m.ID != "req-1" || m.Role != RoleUser || m.Author.Type != AuthorTypeAgent {
			t.Errorf("Wrong match. got: %+v", m)
		}
	})
}

func Test_Errors(t *testing.T) {
	id := uuid.FromStringOrNil("11111111-0000-0000-0000-000000000001")

	tests := []struct {
		name   string
		err    interface{ Error() string }
		reason string
	}{
		{"not found", ErrNotFound(), ReasonConversationNotFound},
		{"closed", ErrClosed(), ReasonConversationClosed},
		{"direct open", ErrDirectOpen(id), ReasonDirectConversationOp},
		{"conflict", ErrRequestIDConflict(), ReasonRequestIDConflict},
		{"cursor", ErrInvalidCursor(), ReasonInvalidCursor},
		{"invalid", ErrInvalidRequest("x"), ReasonInvalidRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !strings.Contains(tt.err.Error(), tt.reason) {
				t.Errorf("Wrong match. expect the reason %s in: %s", tt.reason, tt.err.Error())
			}
		})
	}
}

func Test_NewStateEvent(t *testing.T) {
	ev := NewStateEvent(HandoffNone, ResponderAgent, false)
	if ev.Type != EventTypeState || ev.Closed == nil || *ev.Closed {
		t.Errorf("Wrong match. got: %+v", ev)
	}
}
