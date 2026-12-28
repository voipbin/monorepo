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
	pmpoppy "monorepo/bin-poppy-manager/models/poppy"
)

func Test_WebchatPoppyUpdate_signInSource(t *testing.T) {
	const number = "+15550100100"

	on, off := true, false
	set, empty := number, ""

	tests := []struct {
		name   string
		signIn pmpoppy.SignInChange

		stored      string // number returned by the fresh read; the fresh read is expected when readStored
		readStored  bool
		checkNumber bool
		owned       bool
		// expectDropped: the number is taken out of the change that is sent on
		expectDropped bool

		expectErr error
	}{
		{name: "nothing", signIn: pmpoppy.SignInChange{}},
		{name: "switch off", signIn: pmpoppy.SignInChange{Enabled: &off}},
		{name: "clear the number", signIn: pmpoppy.SignInChange{SourceNumber: &empty}},
		{name: "own number", signIn: pmpoppy.SignInChange{SourceNumber: &set}, checkNumber: true, owned: true},
		{name: "number of somebody else, inactive, deleted or virtual", signIn: pmpoppy.SignInChange{SourceNumber: &set}, checkNumber: true, readStored: true, stored: "+15550000009", expectErr: serviceerrors.ErrCaseSourceNotOwned},
		{name: "switch on checks the stored number", signIn: pmpoppy.SignInChange{Enabled: &on}, readStored: true, stored: number, checkNumber: true, expectErr: serviceerrors.ErrCaseSourceNotOwned},
		{name: "switch on with no stored number is left to the service", signIn: pmpoppy.SignInChange{Enabled: &on}, readStored: true},
		{name: "phone switch on checks the stored number", signIn: pmpoppy.SignInChange{PhoneEnabled: &on}, readStored: true, stored: number, checkNumber: true, expectErr: serviceerrors.ErrCaseSourceNotOwned},
		{name: "email switch needs no number", signIn: pmpoppy.SignInChange{EmailEnabled: &on}},
		{name: "master on with email does not check the stored number", signIn: pmpoppy.SignInChange{Enabled: &on, EmailEnabled: &on}, readStored: true, stored: number},
		{name: "a kept released number with phone off is not written again", signIn: pmpoppy.SignInChange{SourceNumber: &set, EmailEnabled: &on}, readStored: true, stored: number, checkNumber: true, expectDropped: true},
		{name: "a released number that would send codes is refused", signIn: pmpoppy.SignInChange{SourceNumber: &set, PhoneEnabled: &on}, readStored: true, stored: number, checkNumber: true, expectErr: serviceerrors.ErrCaseSourceNotOwned},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			h, mockReq, _ := poppyHandler(mc)
			ctx := context.Background()
			a := poppyAgent(poppyCustomerID, amagent.PermissionCustomerAdmin)

			mockReq.EXPECT().PoppyV1PoppyGet(ctx, poppyCustomerID, poppyID).Return(poppyRecord(poppyCustomerID), nil)
			if tt.readStored {
				stored := poppyRecord(poppyCustomerID)
				stored.SignInSourceNumber = tt.stored
				mockReq.EXPECT().PoppyV1PoppyGetFresh(ctx, poppyCustomerID, poppyID).Return(stored, nil)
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
				sent := tt.signIn
				if tt.expectDropped {
					sent.SourceNumber = nil
				}
				mockReq.EXPECT().PoppyV1PoppyUpdate(ctx, poppyCustomerID, poppyID, "n", "", "", []string(nil), uuid.Nil, uuid.Nil, (*pmpoppy.Status)(nil), (*[]string)(nil), sent).Return(poppyRecord(poppyCustomerID), nil)
			}

			_, err := h.WebchatPoppyUpdate(ctx, a, poppyID, "n", "", "", nil, uuid.Nil, uuid.Nil, nil, nil, tt.signIn)
			if !errors.Is(err, tt.expectErr) {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
			}
		})
	}
}
