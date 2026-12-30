package servicehandler

import (
	"context"
	"errors"
	"reflect"
	"testing"

	amagent "monorepo/bin-agent-manager/models/agent"
	"monorepo/bin-api-manager/models/auth"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
	omoutdial "monorepo/bin-outdial-manager/models/outdial"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"
)

var (
	countsCustomerID = uuid.FromStringOrNil("5f621078-8e5f-11ee-97b2-cfe7337b701c")
	countsOutdialID  = uuid.FromStringOrNil("ccda6eb2-0c5c-11eb-ae7e-a3ae4bcd3975")
	countsSecondID   = uuid.FromStringOrNil("d950aef4-0c5c-11eb-82dd-3b31d4ba2ea4")
)

func countsAgent(customerID uuid.UUID) *auth.AuthIdentity {
	return auth.NewAgentIdentity(&amagent.Agent{
		Identity:   commonidentity.Identity{ID: uuid.FromStringOrNil("d152e69e-105b-11ee-b395-eb18426de979"), CustomerID: customerID},
		Permission: amagent.PermissionCustomerAdmin,
	})
}

func countsOutdial(id uuid.UUID) omoutdial.Outdial {
	return omoutdial.Outdial{Identity: commonidentity.Identity{ID: id, CustomerID: countsCustomerID}}
}

// notCanceled matches a context that can not be canceled by the client.
type notCanceled struct{}

func (notCanceled) Matches(x any) bool {
	ctx, ok := x.(context.Context)
	return ok && ctx.Done() == nil
}

func (notCanceled) String() string { return "a context without cancel" }

func Test_OutdialTargetCounts(t *testing.T) {
	first := &omoutdial.TargetCounts{Total: 3, Idle: 1, Progressing: 1, Done: 1}
	empty := &omoutdial.TargetCounts{}
	both := []uuid.UUID{countsOutdialID, countsSecondID}

	tests := []struct {
		name   string
		counts map[uuid.UUID]*omoutdial.TargetCounts
		err    error

		expectFirst  *omoutdial.TargetCounts
		expectSecond *omoutdial.TargetCounts
	}{
		{"all counted", map[uuid.UUID]*omoutdial.TargetCounts{countsOutdialID: first, countsSecondID: empty}, nil, first, empty},
		{"an id is missing", map[uuid.UUID]*omoutdial.TargetCounts{countsOutdialID: first}, nil, first, nil},
		{"count fails", nil, errors.New("unavailable"), nil, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &serviceHandler{reqHandler: mockReq}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			a := countsAgent(countsCustomerID)
			mockReq.EXPECT().OutdialV1OutdialList(ctx, "tok", uint64(10), gomock.Any()).
				Return([]omoutdial.Outdial{countsOutdial(countsOutdialID), countsOutdial(countsSecondID)}, nil)
			mockReq.EXPECT().OutdialV1OutdialTargetCounts(notCanceled{}, both).Return(tt.counts, tt.err)

			list, err := h.OutdialGetsByCustomerID(ctx, a, 10, "tok")
			if err != nil || len(list) != 2 {
				t.Fatalf("wrong list. res: %v, err: %v", list, err)
			}
			if !reflect.DeepEqual(list[0].TargetCounts, tt.expectFirst) || !reflect.DeepEqual(list[1].TargetCounts, tt.expectSecond) {
				t.Errorf("wrong counts. got: %v, %v", list[0].TargetCounts, list[1].TargetCounts)
			}

			od := countsOutdial(countsOutdialID)
			mockReq.EXPECT().OutdialV1OutdialGet(ctx, countsOutdialID).Return(&od, nil)
			mockReq.EXPECT().OutdialV1OutdialTargetCounts(notCanceled{}, []uuid.UUID{countsOutdialID}).Return(tt.counts, tt.err)

			res, err := h.OutdialGet(ctx, a, countsOutdialID)
			if err != nil {
				t.Fatalf("wrong get. err: %v", err)
			}
			if !reflect.DeepEqual(res.TargetCounts, tt.expectFirst) {
				t.Errorf("wrong counts. got: %v", res.TargetCounts)
			}
		})
	}
}

func Test_OutdialTargetCounts_noRequest(t *testing.T) {
	mc := gomock.NewController(t)
	mockReq := requesthandler.NewMockRequestHandler(mc)
	h := &serviceHandler{reqHandler: mockReq}
	ctx := context.Background()

	// an empty page asks for nothing
	mockReq.EXPECT().OutdialV1OutdialList(ctx, "tok", uint64(10), gomock.Any()).Return([]omoutdial.Outdial{}, nil)
	if res, err := h.OutdialGetsByCustomerID(ctx, countsAgent(countsCustomerID), 10, "tok"); err != nil || len(res) != 0 {
		t.Errorf("wrong list. res: %v, err: %v", res, err)
	}

	// an agent of another customer is refused before anything is counted
	od := countsOutdial(countsOutdialID)
	mockReq.EXPECT().OutdialV1OutdialGet(ctx, countsOutdialID).Return(&od, nil)
	other := countsAgent(uuid.FromStringOrNil("0f2b6c2a-5b3e-4d55-9d0d-4f6a3f5b7c21"))
	if res, err := h.OutdialGet(ctx, other, countsOutdialID); err == nil || res != nil {
		t.Errorf("expected permission denied. res: %v, err: %v", res, err)
	}
}
