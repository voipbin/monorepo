package customer_test

import (
	"testing"

	"github.com/gofrs/uuid"

	"monorepo/bin-customer-manager/models/customer"
)

func TestIsInternalSystemID(t *testing.T) {
	tests := []struct {
		name string
		id   uuid.UUID
		want bool
	}{
		{"call-manager", customer.IDCallManager, true},
		{"ai-manager", customer.IDAIManager, true},
		{"system", customer.IDSystem, true},
		{"basic-route", customer.IDBasicRoute, true},
		{"random customer", uuid.FromStringOrNil("a0000000-0000-0000-0000-000000000001"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := customer.IsInternalSystemID(tt.id); got != tt.want {
				t.Errorf("IsInternalSystemID(%v) = %v, want %v", tt.id, got, tt.want)
			}
		})
	}
}

func Test_InterpretManagerIDs(t *testing.T) {
	if customer.IDInterpretManager == uuid.Nil {
		t.Errorf("IDInterpretManager parsed to uuid.Nil, the literal is malformed")
	}
	if customer.IDInterpretManagerRotate == uuid.Nil {
		t.Errorf("IDInterpretManagerRotate parsed to uuid.Nil, the literal is malformed")
	}
	if customer.IDInterpretManager == customer.IDInterpretManagerRotate {
		t.Errorf("the two interpret ids must differ. got both: %s", customer.IDInterpretManager)
	}

	// no overlap with the other system ids (the malformed ones parse to uuid.Nil, which is
	// already excluded above)
	others := map[string]uuid.UUID{
		"IDEmpty":           customer.IDEmpty,
		"IDCallManager":     customer.IDCallManager,
		"IDAIManager":       customer.IDAIManager,
		"IDAIManagerListen": customer.IDAIManagerListen,
		"IDBasicRoute":      customer.IDBasicRoute,
		"IDSystem":          customer.IDSystem,
		"GuestCustomerID":   customer.GuestCustomerID,
	}
	for name, other := range others {
		if customer.IDInterpretManager == other {
			t.Errorf("IDInterpretManager overlaps with %s: %s", name, other)
		}
		if customer.IDInterpretManagerRotate == other {
			t.Errorf("IDInterpretManagerRotate overlaps with %s: %s", name, other)
		}
	}

	// the interpret ids are not outbound-bypass ids: transcribes and speakings never dial out
	if customer.IsInternalSystemID(customer.IDInterpretManager) || customer.IsInternalSystemID(customer.IDInterpretManagerRotate) {
		t.Errorf("the interpret ids must not be internal system ids for the outbound checks")
	}
}
