package dbhandler

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/gofrs/uuid"

	"monorepo/bin-conversation-manager/models/poppy"
)

// Test_PoppyAccountBind_email: a family bound to an email account is not rebound, its history belongs to
// that address alone, and the write condition compares the address.
func Test_PoppyAccountBind_email(t *testing.T) {
	h, mockCache := poppyTestHandler(t)
	ctx := context.Background()
	customerID := uuid.FromStringOrNil("11111111-0000-0000-0000-000000000001")
	poppyID := uuid.FromStringOrNil("22222222-0000-0000-0000-000000000001")

	emailA := poppy.Account{PhoneNumber: poppy.AccountEmailMarker, Email: "bind-a@example.com"}
	emailB := poppy.Account{PhoneNumber: poppy.AccountEmailMarker, Email: "bind-b@example.com"}
	marker := poppy.Account{PhoneNumber: poppy.AccountEmailMarker}
	phone := poppy.Account{PhoneNumber: "+15550009999"}

	parentID, directID, otherID := uuid.Must(uuid.NewV4()), uuid.Must(uuid.NewV4()), uuid.Must(uuid.NewV4())
	for i, id := range []uuid.UUID{parentID, directID, otherID} {
		parent := uuid.Nil
		if id == directID {
			parent = parentID
		}
		if err := poppyCreate(t, h, mockCache, id, fmt.Sprintf("email%d", i), nil, parent); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
	}

	if err := h.PoppyAccountBind(ctx, parentID, emailA, "a"); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if err := h.PoppyAccountBind(ctx, otherID, emailB, "b"); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	for _, account := range []poppy.Account{emailB, phone} {
		if err := h.PoppyAccountBind(ctx, parentID, account, "c"); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
	}
	for _, id := range []uuid.UUID{parentID, directID} {
		st, err := h.PoppyStateGet(ctx, id)
		if err != nil || st.Account() != emailA || st.AccountScope != "a" {
			t.Errorf("Wrong state. got: %+v, %v", st, err)
		}
	}

	for _, account := range []poppy.Account{emailB, marker, phone, {}} {
		expect := account
		err := h.PoppyWrite(ctx, &poppy.Write{Self: &poppy.StateChange{ConversationID: parentID, ExpectAccount: &expect, LockOnly: true}})
		if !errors.Is(err, ErrConditionFailed) {
			t.Errorf("Wrong match. account: %+v, expect: condition failed, got: %v", account, err)
		}
	}

	tests := []struct {
		name    string
		account poppy.Account
		expect  int
	}{
		{"the address", emailA, 2},
		{"another address", emailB, 1},
		{"the marker alone", marker, 0},
		{"a phone account", phone, 0},
		{"no account", poppy.Account{}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := h.PoppyHistoryList(ctx, customerID, poppyID, tt.account, uuid.Nil, poppy.HistoryMax)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if len(res) != tt.expect {
				t.Errorf("Wrong match. expect: %d, got: %d", tt.expect, len(res))
			}
		})
	}
}
