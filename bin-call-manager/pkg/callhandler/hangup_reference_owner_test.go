package callhandler

import (
	"context"
	"errors"
	"testing"

	"github.com/gofrs/uuid"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/pkg/dbhandler"
)

// Test_hangingupWithReference_otherCustomer verifies that nothing is copied from a call of another
// customer. The mocks are strict: a channel read or a hangup fails the test.
func Test_hangingupWithReference_otherCustomer(t *testing.T) {
	h, m := newCovBHandler(t)
	ctx := context.Background()
	refID := uuid.FromStringOrNil("66666666-0000-0000-0000-000000000002")

	ref := covBCall(refID.String(), call.StatusHangup)
	ref.CustomerID = uuid.FromStringOrNil("11111111-0000-0000-0000-000000000099")
	ref.ChannelID = "ch-ref"
	m.db.EXPECT().CallGet(ctx, refID).Return(ref, nil)

	res, err := h.hangingupWithReference(ctx, covBCall(covBCallID, call.StatusProgressing), refID)
	if !errors.Is(err, dbhandler.ErrNotFound) || res != nil {
		t.Errorf("Wrong match. expect: not found, got: %v, %v", res, err)
	}
}
