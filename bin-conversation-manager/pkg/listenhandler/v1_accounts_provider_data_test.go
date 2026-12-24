package listenhandler

import (
	"reflect"
	"testing"

	"go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/models/sock"

	"monorepo/bin-conversation-manager/models/account"
	"monorepo/bin-conversation-manager/pkg/accounthandler"
)

// an empty string must reach the account handler as it was sent, because it removes the key.
func Test_processV1AccountsIDPut_providerDataValues(t *testing.T) {
	tests := []struct {
		name string
		data string

		expectFields map[account.Field]any
	}{
		{
			name:         "empty string",
			data:         `{"provider_data":{"app_secret":""}}`,
			expectFields: map[account.Field]any{account.FieldProviderData: []byte(`{"app_secret":""}`)},
		},
		{
			name:         "null",
			data:         `{"provider_data":null}`,
			expectFields: map[account.Field]any{account.FieldProviderData: []byte(`null`)},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)

			mockAccount := accounthandler.NewMockAccountHandler(mc)
			h := &listenHandler{accountHandler: mockAccount}

			mockAccount.EXPECT().Update(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_, _ any, fields map[account.Field]any) (*account.Account, error) {
				got := map[account.Field]any{}
				for k, v := range fields {
					got[k] = []byte(reflect.ValueOf(v).Bytes())
				}
				if !reflect.DeepEqual(got, tt.expectFields) {
					t.Errorf("Wrong fields. expect: %s, got: %s", tt.expectFields, got)
				}
				return &account.Account{}, nil
			})

			res, err := h.processRequest(&sock.Request{
				URI:      "/v1/accounts/28d2d837-fecd-11ed-8139-dff04db7fa05",
				Method:   sock.RequestMethodPut,
				DataType: "application/json",
				Data:     []byte(tt.data),
			})
			if err != nil || res.StatusCode != 200 {
				t.Errorf("Wrong response. res: %v, err: %v", res, err)
			}
		})
	}
}
