package listenhandler

import (
	"net/http"
	"testing"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/models/sock"

	"monorepo/bin-webchat-manager/models/signin"
	"monorepo/bin-webchat-manager/pkg/dbhandler"
)

func Test_processRequest_signinAdmin(t *testing.T) {
	const base = "/v1/poppies/" + testIDPoppy
	cust, id := uuid.FromStringOrNil(testIDCust), uuid.FromStringOrNil(testIDPoppy)

	tests := []struct {
		name   string
		uri    string
		data   string
		expect func(m *testMocks)

		expectStatus int
		expectData   string
	}{
		{"rotate", base + "/signing-keys/rotate", `{"customer_id":"` + testIDCust + `","revoke_previous":true}`, func(m *testMocks) {
			m.poppy.EXPECT().SigningKeyRotate(gomock.Any(), cust, id, true).Return(&signin.KeyRotation{KID: "k1"}, nil)
		}, http.StatusOK, `{"kid":"k1"}`},
		{"grants revoke", base + "/grants/revoke", `{"customer_id":"` + testIDCust + `"}`, func(m *testMocks) {
			m.poppy.EXPECT().GrantsRevoke(gomock.Any(), cust, id).Return(&signin.GrantsRevocation{Revoked: 3}, nil)
		}, http.StatusOK, `{"revoked":3}`},
		{"not found", base + "/grants/revoke", `{"customer_id":"` + testIDCust + `"}`, func(m *testMocks) {
			m.poppy.EXPECT().GrantsRevoke(gomock.Any(), cust, id).Return(nil, dbhandler.ErrNotFound)
		}, http.StatusNotFound, ""},
		{"rotate without customer", base + "/signing-keys/rotate", `{}`, func(m *testMocks) {}, http.StatusBadRequest, ""},
		{"revoke without customer", base + "/grants/revoke", `{}`, func(m *testMocks) {}, http.StatusBadRequest, ""},
		{"bad body", base + "/signing-keys/rotate", `x`, func(m *testMocks) {}, http.StatusBadRequest, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			h, m := newTestHandler(mc)
			tt.expect(m)

			res, err := h.processRequest(&sock.Request{URI: tt.uri, Method: sock.RequestMethodPost, Data: []byte(tt.data)})
			if err != nil || res.StatusCode != tt.expectStatus {
				t.Fatalf("Wrong response. got: %v, err: %v", res, err)
			}
			if tt.expectData != "" && string(res.Data) != tt.expectData {
				t.Errorf("Wrong data. got: %s", res.Data)
			}
		})
	}
}
