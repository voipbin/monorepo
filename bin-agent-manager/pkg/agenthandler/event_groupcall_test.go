package agenthandler

import (
	"reflect"
	"testing"

	cmgroupcall "monorepo/bin-call-manager/models/groupcall"

	commonaddress "monorepo/bin-common-handler/models/address"

	"github.com/gofrs/uuid"
)

func Test_answeredDestinations(t *testing.T) {
	agentA := commonaddress.Address{Type: commonaddress.TypeAgent, Target: "a1000000-0000-4000-8000-000000000001"}
	agentB := commonaddress.Address{Type: commonaddress.TypeAgent, Target: "a1000000-0000-4000-8000-000000000002"}
	tel := commonaddress.Address{Type: commonaddress.TypeTel, Target: "+15550000001"}
	child := uuid.FromStringOrNil("a1000000-0000-4000-8000-000000000003")

	tests := []struct {
		name      string
		groupcall *cmgroupcall.Groupcall
		expectRes []commonaddress.Address
	}{
		{
			name:      "one destination",
			groupcall: &cmgroupcall.Groupcall{Destinations: []commonaddress.Address{agentA}, RingMethod: cmgroupcall.RingMethodRingAll},
			expectRes: []commonaddress.Address{agentA},
		},
		{
			name:      "ring_all answered by a chained groupcall",
			groupcall: &cmgroupcall.Groupcall{Destinations: []commonaddress.Address{agentA, agentB}, RingMethod: cmgroupcall.RingMethodRingAll, AnswerGroupcallID: child},
		},
		{
			name:      "ring_all answered by the tel call",
			groupcall: &cmgroupcall.Groupcall{Destinations: []commonaddress.Address{tel, agentA}, RingMethod: cmgroupcall.RingMethodRingAll},
		},
		{
			name:      "linear answered by the chained groupcall of the current step",
			groupcall: &cmgroupcall.Groupcall{Destinations: []commonaddress.Address{agentA, agentB}, RingMethod: cmgroupcall.RingMethodLinear, DialIndex: 1, AnswerGroupcallID: child},
			expectRes: []commonaddress.Address{agentB},
		},
		{
			name:      "linear answered by a call",
			groupcall: &cmgroupcall.Groupcall{Destinations: []commonaddress.Address{agentA, tel}, RingMethod: cmgroupcall.RingMethodLinear, DialIndex: 1},
		},
		{
			name:      "linear dial index out of range",
			groupcall: &cmgroupcall.Groupcall{Destinations: []commonaddress.Address{agentA, agentB}, RingMethod: cmgroupcall.RingMethodLinear, DialIndex: 2, AnswerGroupcallID: child},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if res := answeredDestinations(tt.groupcall); !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
			}
		})
	}
}
