package servicehandler

import (
	"context"
	"errors"
	"testing"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	amagent "monorepo/bin-agent-manager/models/agent"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	nmnumber "monorepo/bin-number-manager/models/number"
	pmpoppy "monorepo/bin-poppy-manager/models/poppy"
)

// a read that fails stops the update
func Test_WebchatPoppyUpdate_signInSourceReadFails(t *testing.T) {
	on := true
	number := "+15550100100"
	broken := errors.New("rpc timeout")

	tests := []struct {
		name   string
		signIn pmpoppy.SignInChange
		setup  func(mc *gomock.Controller) *serviceHandler
	}{
		{name: "the stored number can not be read", signIn: pmpoppy.SignInChange{PhoneEnabled: &on}, setup: func(mc *gomock.Controller) *serviceHandler {
			h, req, _ := poppyHandler(mc)
			req.EXPECT().PoppyV1PoppyGet(gomock.Any(), poppyCustomerID, poppyID).Return(poppyRecord(poppyCustomerID), nil)
			req.EXPECT().PoppyV1PoppyGetFresh(gomock.Any(), poppyCustomerID, poppyID).Return(nil, broken)
			return h
		}},
		{name: "the numbers can not be listed", signIn: pmpoppy.SignInChange{SourceNumber: &number}, setup: func(mc *gomock.Controller) *serviceHandler {
			h, req, _ := poppyHandler(mc)
			req.EXPECT().PoppyV1PoppyGet(gomock.Any(), poppyCustomerID, poppyID).Return(poppyRecord(poppyCustomerID), nil)
			req.EXPECT().NumberV1NumberList(gomock.Any(), "", uint64(1), gomock.Any()).Return(nil, broken)
			return h
		}},
		{name: "a refused number, the stored one not readable", signIn: pmpoppy.SignInChange{SourceNumber: &number}, setup: func(mc *gomock.Controller) *serviceHandler {
			h, req, _ := poppyHandler(mc)
			req.EXPECT().PoppyV1PoppyGet(gomock.Any(), poppyCustomerID, poppyID).Return(poppyRecord(poppyCustomerID), nil)
			req.EXPECT().NumberV1NumberList(gomock.Any(), "", uint64(1), gomock.Any()).Return([]nmnumber.Number{}, nil)
			req.EXPECT().PoppyV1PoppyGetFresh(gomock.Any(), poppyCustomerID, poppyID).Return(nil, broken)
			return h
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			h := tt.setup(mc)

			_, err := h.WebchatPoppyUpdate(context.Background(), poppyAgent(poppyCustomerID, amagent.PermissionCustomerAdmin), poppyID, "n", "", "", nil, uuid.Nil, uuid.Nil, nil, nil, tt.signIn)
			if !errors.Is(err, broken) {
				t.Errorf("Wrong match. expect: %v, got: %v", broken, err)
			}
		})
	}
}

// a source number that is not the customer's is refused at creation
func Test_WebchatPoppyCreate_signInSourceNotOwned(t *testing.T) {
	mc := gomock.NewController(t)
	h, req, _ := poppyHandler(mc)
	number := "+15550100100"
	req.EXPECT().NumberV1NumberList(gomock.Any(), "", uint64(1), gomock.Any()).Return([]nmnumber.Number{}, nil)

	_, err := h.WebchatPoppyCreate(context.Background(), poppyAgent(poppyCustomerID, amagent.PermissionCustomerAdmin), "n", "", "", nil, uuid.Nil, uuid.Nil, pmpoppy.SignInChange{SourceNumber: &number})
	if !errors.Is(err, serviceerrors.ErrCaseSourceNotOwned) {
		t.Errorf("Wrong match. expect: %v, got: %v", serviceerrors.ErrCaseSourceNotOwned, err)
	}
}
