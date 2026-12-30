package teamhandler

import (
	"context"
	"errors"
	"testing"

	"monorepo/bin-common-handler/models/identity"

	"github.com/gofrs/uuid"

	"monorepo/bin-ai-manager/models/ai"
	"monorepo/bin-ai-manager/models/team"
	"monorepo/bin-ai-manager/pkg/dbhandler"
)

// The strict mocks of newCov90Handler fail these tests if anything is created or updated.

func Test_Create_member_ai_of_other_customer(t *testing.T) {
	memberA := uuid.FromStringOrNil("aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa")
	aiA := uuid.FromStringOrNil("11111111-1111-1111-1111-111111111111")
	otherCustomerID := uuid.FromStringOrNil("99999999-9999-9999-9999-999999999999")
	ctx := context.Background()

	h, m := newCov90Handler(t)
	m.db.EXPECT().AIGet(ctx, aiA).Return(&ai.AI{Identity: identity.Identity{ID: aiA, CustomerID: otherCustomerID}}, nil)

	res, err := h.Create(ctx, cov90CustomerID, "t", "d", memberA, []team.Member{{ID: memberA, Name: "A", AIID: aiA}}, nil)
	if !errors.Is(err, dbhandler.ErrNotFound) || res != nil {
		t.Errorf("expected a not found error and no team, got: %v, %+v", err, res)
	}
}

// Test_Update_member_ai_of_other_customer verifies that the members are compared with the customer
// of the team.
func Test_Update_member_ai_of_other_customer(t *testing.T) {
	memberA := uuid.FromStringOrNil("aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa")
	aiA := uuid.FromStringOrNil("11111111-1111-1111-1111-111111111111")
	otherCustomerID := uuid.FromStringOrNil("99999999-9999-9999-9999-999999999999")
	ctx := context.Background()

	h, m := newCov90Handler(t)
	m.db.EXPECT().TeamGet(ctx, cov90TeamID).Return(&team.Team{Identity: identity.Identity{ID: cov90TeamID, CustomerID: cov90CustomerID}}, nil)
	m.db.EXPECT().AIGet(ctx, aiA).Return(&ai.AI{Identity: identity.Identity{ID: aiA, CustomerID: otherCustomerID}}, nil)

	members := []team.Member{{ID: memberA, Name: "A", AIID: aiA}}
	res, err := h.Update(ctx, cov90TeamID, nil, nil, &memberA, &members, nil)
	if !errors.Is(err, dbhandler.ErrNotFound) || res != nil {
		t.Errorf("expected a not found error and no team, got: %v, %+v", err, res)
	}
}
