package listenhandler

import (
	"net/http"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/models/sock"

	"monorepo/bin-poppy-manager/models/signin"
)

func Test_processRequest_signin(t *testing.T) {
	const base = "/v1/poppies/" + testIDPoppy
	const marker = "SECRETVALUE"

	tests := []struct {
		name   string
		method sock.RequestMethod
		uri    string
		data   string
		expect func(m *testMocks)
	}{
		{"keys", sock.RequestMethodGet, base + "/keys", "", func(m *testMocks) {
			m.signin.EXPECT().PublicKeys(gomock.Any(), gomock.Any()).Return([]*signin.PublicKey{{KID: marker}}, nil)
		}},
		{"sign", sock.RequestMethodPost, base + "/tokens", `{"claims":{"sub":"SECRETVALUE"}}`, func(m *testMocks) {
			m.signin.EXPECT().Sign(gomock.Any(), gomock.Any(), map[string]any{"sub": marker}).Return(&signin.SignedToken{Token: marker}, nil)
		}},
		{"code create", sock.RequestMethodPost, base + "/authorization-codes", `{"client_id":"c","phone_number":"SECRETVALUE","scopes":["s"],"redirect_uri":"r","code_challenge":"h"}`, func(m *testMocks) {
			m.signin.EXPECT().AuthorizationCodeCreate(gomock.Any(), gomock.Any(), "c", marker, "", []string{"s"}, "r", "h").Return(&signin.IssuedCode{Code: marker}, nil)
		}},
		{"code redeem", sock.RequestMethodPost, base + "/authorization-codes/redeem", `{"code":"SECRETVALUE","client_id":"c","redirect_uri":"r","code_verifier":"v"}`, func(m *testMocks) {
			m.signin.EXPECT().AuthorizationCodeRedeem(gomock.Any(), gomock.Any(), marker, "c", "r", "v").Return(&signin.TokenGrant{RefreshToken: marker}, nil)
		}},
		{"device create", sock.RequestMethodPost, base + "/device-codes", `{"client_id":"c","scopes":["s"]}`, func(m *testMocks) {
			m.signin.EXPECT().DeviceCodeCreate(gomock.Any(), gomock.Any(), "c", []string{"s"}).Return(&signin.DeviceAuthorization{DeviceCode: marker}, nil)
		}},
		{"device lookup", sock.RequestMethodPost, base + "/device-codes/lookup", `{"user_code":"SECRETVALUE"}`, func(m *testMocks) {
			m.signin.EXPECT().DeviceCodeLookup(gomock.Any(), gomock.Any(), marker).Return(&signin.DeviceRequest{ClientID: "c"}, nil)
		}},
		{"device approve", sock.RequestMethodPost, base + "/device-codes/approve", `{"user_code":"SECRETVALUE","phone_number":"p","scopes":["s"]}`, func(m *testMocks) {
			m.signin.EXPECT().DeviceCodeApprove(gomock.Any(), gomock.Any(), marker, "p", "", []string{"s"}).Return(&signin.DeviceRequest{}, nil)
		}},
		{"device deny", sock.RequestMethodPost, base + "/device-codes/deny", `{"user_code":"SECRETVALUE"}`, func(m *testMocks) {
			m.signin.EXPECT().DeviceCodeDeny(gomock.Any(), gomock.Any(), marker).Return(&signin.DeviceRequest{}, nil)
		}},
		{"device poll", sock.RequestMethodPost, base + "/device-codes/poll", `{"device_code":"SECRETVALUE","client_id":"c"}`, func(m *testMocks) {
			m.signin.EXPECT().DeviceCodePoll(gomock.Any(), gomock.Any(), marker, "c").Return(&signin.TokenGrant{RefreshToken: marker}, nil)
		}},
		{"rotate", sock.RequestMethodPost, base + "/refresh-tokens/rotate", `{"refresh_token":"SECRETVALUE","client_id":"c"}`, func(m *testMocks) {
			m.signin.EXPECT().RefreshTokenRotate(gomock.Any(), gomock.Any(), marker, "c", nil).Return(&signin.TokenGrant{RefreshToken: marker}, nil)
		}},
		{"revoke", sock.RequestMethodPost, base + "/refresh-tokens/revoke", `{"refresh_token":"SECRETVALUE","client_id":"c"}`, func(m *testMocks) {
			m.signin.EXPECT().RefreshTokenRevoke(gomock.Any(), gomock.Any(), marker, "c").Return(nil)
		}},
		{"grant", sock.RequestMethodGet, base + "/grants/" + testIDOther, "", func(m *testMocks) {
			m.signin.EXPECT().GrantGet(gomock.Any(), gomock.Any(), gomock.Any()).Return(&signin.Grant{PhoneNumber: marker}, nil)
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			h, m := newTestHandler(mc)
			tt.expect(m)

			hook := logtest.NewGlobal()
			defer hook.Reset()
			level := logrus.GetLevel()
			logrus.SetLevel(logrus.DebugLevel)
			defer logrus.SetLevel(level)

			res, err := h.processRequest(&sock.Request{URI: tt.uri, Method: tt.method, Data: []byte(tt.data)})
			if err != nil || res.StatusCode != http.StatusOK {
				t.Fatalf("Wrong response. got: %v, err: %v", res, err)
			}
			for _, e := range hook.AllEntries() {
				line, _ := e.String()
				if strings.Contains(line, marker) || e.Data["request"] != nil || e.Data["response"] != nil {
					t.Errorf("A body is logged. got: %s", line)
				}
			}
		})
	}
}
