package servicehandler

import (
	"context"
	"errors"
	"testing"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-api-manager/pkg/serviceerrors"

	amagent "monorepo/bin-agent-manager/models/agent"
	nmnumber "monorepo/bin-number-manager/models/number"
	wcpoppy "monorepo/bin-webchat-manager/models/poppy"
)

func Test_WebchatPoppyUpdate_signInSource(t *testing.T) {
	const number = "+15550100100"

	on, off := true, false
	set, empty := number, ""

	tests := []struct {
		name   string
		signIn wcpoppy.SignInChange

		stored      string // number returned by the fresh read; the fresh read is expected when readStored
		readStored  bool
		checkNumber bool
		owned       bool

		expectErr error
	}{
		{name: "nothing", signIn: wcpoppy.SignInChange{}},
		{name: "switch off", signIn: wcpoppy.SignInChange{Enabled: &off}},
		{name: "clear the number", signIn: wcpoppy.SignInChange{SourceNumber: &empty}},
		{name: "own number", signIn: wcpoppy.SignInChange{SourceNumber: &set}, checkNumber: true, owned: true},
		{name: "number of somebody else, inactive, deleted or virtual", signIn: wcpoppy.SignInChange{SourceNumber: &set}, checkNumber: true, expectErr: serviceerrors.ErrCaseSourceNotOwned},
		{name: "switch on checks the stored number", signIn: wcpoppy.SignInChange{Enabled: &on}, readStored: true, stored: number, checkNumber: true, expectErr: serviceerrors.ErrCaseSourceNotOwned},
		{name: "switch on with no stored number is left to the service", signIn: wcpoppy.SignInChange{Enabled: &on}, readStored: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			h, mockReq, _ := poppyHandler(mc)
			ctx := context.Background()
			a := poppyAgent(poppyCustomerID, amagent.PermissionCustomerAdmin)

			mockReq.EXPECT().WebchatV1PoppyGet(ctx, poppyCustomerID, poppyID).Return(poppyRecord(poppyCustomerID), nil)
			if tt.readStored {
				stored := poppyRecord(poppyCustomerID)
				stored.SignInSourceNumber = tt.stored
				mockReq.EXPECT().WebchatV1PoppyGetFresh(ctx, poppyCustomerID, poppyID).Return(stored, nil)
			}
			if tt.checkNumber {
				res := []nmnumber.Number{}
				if tt.owned {
					res = []nmnumber.Number{{}}
				}
				mockReq.EXPECT().NumberV1NumberList(ctx, "", uint64(1), map[nmnumber.Field]any{
					nmnumber.FieldCustomerID: poppyCustomerID,
					nmnumber.FieldNumber:     number,
					nmnumber.FieldType:       nmnumber.TypeNormal,
					nmnumber.FieldStatus:     nmnumber.StatusActive,
					nmnumber.FieldDeleted:    false,
				}).Return(res, nil)
			}
			if tt.expectErr == nil {
				mockReq.EXPECT().WebchatV1PoppyUpdate(ctx, poppyCustomerID, poppyID, "n", "", "", []string(nil), uuid.Nil, uuid.Nil, (*wcpoppy.Status)(nil), (*[]string)(nil), tt.signIn).Return(poppyRecord(poppyCustomerID), nil)
			}

			_, err := h.WebchatPoppyUpdate(ctx, a, poppyID, "n", "", "", nil, uuid.Nil, uuid.Nil, nil, nil, tt.signIn)
			if !errors.Is(err, tt.expectErr) {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
			}
		})
	}
}
