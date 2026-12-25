package listenhandler

import (
	"fmt"
	"strings"
	"testing"

	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/logtest"
	"monorepo/bin-customer-manager/models/accesskey"
	"monorepo/bin-customer-manager/models/customer"
	"monorepo/bin-customer-manager/pkg/accesskeyhandler"
	"monorepo/bin-customer-manager/pkg/customerhandler"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
	"go.uber.org/mock/gomock"
)

const (
	logTestSecret   = "fake-signing-secret-0123456789"
	logTestRawToken = "vb_fake_raw_token_0123456789abcdef"
)

// sendingResponseEntry returns the only "Sending response" entry, or fails.
func sendingResponseEntry(t *testing.T, c *logtest.Capture) *logrus.Entry {
	t.Helper()

	var found []*logrus.Entry
	for _, e := range c.Entries() {
		if strings.HasPrefix(e.Message, "Sending response.") {
			found = append(found, e)
		}
	}
	if len(found) != 1 {
		t.Fatalf("Wrong number of the sending response entries. expect: 1, got: %d", len(found))
	}

	return found[0]
}

// assertResponseLogFields checks the fields of the sending response entry.
func assertResponseLogFields(t *testing.T, e *logrus.Entry, res *sock.Response) {
	t.Helper()

	if _, ok := e.Data["response"]; ok {
		t.Errorf("The log carries the whole response.")
	}
	if e.Data["status_code"] != res.StatusCode {
		t.Errorf("Wrong status_code. expect: %v, got: %v", res.StatusCode, e.Data["status_code"])
	}
	if e.Data["data_type"] != res.DataType {
		t.Errorf("Wrong data_type. expect: %v, got: %v", res.DataType, e.Data["data_type"])
	}
	if e.Data["data_len"] != len(res.Data) {
		t.Errorf("Wrong data_len. expect: %v, got: %v", len(res.Data), e.Data["data_len"])
	}
}

func Test_sendingResponseLog_customerGet(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockCustomer := customerhandler.NewMockCustomerHandler(mc)
	h := &listenHandler{customerHandler: mockCustomer}

	id := uuid.FromStringOrNil("4cd23368-7cb7-11ec-9466-8318ef5a7125")
	mockCustomer.EXPECT().Get(gomock.Any(), id).Return(&customer.Customer{
		ID:            id,
		WebhookURI:    "https://example.com/hook",
		WebhookSecret: logTestSecret,
	}, nil)

	c := logtest.New(t)

	res, err := h.processRequest(&sock.Request{
		URI:    "/v1/customers/" + id.String(),
		Method: sock.RequestMethodGet,
	})
	if err != nil {
		t.Fatalf("processRequest failed. err: %v", err)
	}

	// the RPC response keeps the secret
	if !strings.Contains(string(res.Data), logTestSecret) {
		t.Errorf("The response lost the webhook secret.")
	}
	if !strings.Contains(string(res.Data), `"webhook_secret"`) {
		t.Errorf("The response lost the webhook_secret key.")
	}

	assertResponseLogFields(t, sendingResponseEntry(t, c), res)
	c.AssertAbsent(t, logTestSecret, "webhook_secret")
}

func Test_sendingResponseLog_accesskeyCreate(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockAccesskey := accesskeyhandler.NewMockAccesskeyHandler(mc)
	h := &listenHandler{accesskeyHandler: mockAccesskey}

	customerID := uuid.FromStringOrNil("0324e804-ab36-11ef-8a73-971d5f0ad5ee")
	mockAccesskey.EXPECT().Create(gomock.Any(), customerID, "name", "detail", gomock.Any()).Return(&accesskey.Accesskey{
		ID:       uuid.FromStringOrNil("bd461f74-ab35-11ef-80dd-67cc72d376f4"),
		RawToken: logTestRawToken,
	}, nil)

	c := logtest.New(t)

	res, err := h.processRequest(&sock.Request{
		URI:      "/v1/accesskeys",
		Method:   sock.RequestMethodPost,
		DataType: "application/json",
		Data:     []byte(fmt.Sprintf(`{"customer_id":"%s","name":"name","detail":"detail","expire":86400}`, customerID)),
	})
	if err != nil {
		t.Fatalf("processRequest failed. err: %v", err)
	}

	// the response carries the one-time token
	if !strings.Contains(string(res.Data), logTestRawToken) {
		t.Errorf("The response lost the raw token.")
	}

	assertResponseLogFields(t, sendingResponseEntry(t, c), res)
	c.AssertAbsent(t, logTestRawToken, "raw_token")
}

func Test_sendingResponseLog_errorResponse(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockCustomer := customerhandler.NewMockCustomerHandler(mc)
	h := &listenHandler{customerHandler: mockCustomer}

	id := uuid.FromStringOrNil("4cd23368-7cb7-11ec-9466-8318ef5a7125")
	mockCustomer.EXPECT().Get(gomock.Any(), id).Return(nil, fmt.Errorf("fake error"))

	c := logtest.New(t)

	res, err := h.processRequest(&sock.Request{
		URI:    "/v1/customers/" + id.String(),
		Method: sock.RequestMethodGet,
	})
	if err != nil {
		t.Fatalf("processRequest failed. err: %v", err)
	}
	if res.StatusCode != 400 {
		t.Fatalf("Wrong status code. expect: 400, got: %d", res.StatusCode)
	}

	// the status code is the clue of an error response, and it stays in the log
	e := sendingResponseEntry(t, c)
	assertResponseLogFields(t, e, res)
	if e.Data["status_code"] != 400 || e.Data["data_len"] != 0 {
		t.Errorf("Wrong error response fields: %v", e.Data)
	}
}

func Test_responseLogFields(t *testing.T) {
	tests := []struct {
		name     string
		response *sock.Response
		expect   logrus.Fields
	}{
		{
			name:     "nil",
			response: nil,
			expect:   logrus.Fields{},
		},
		{
			name:     "no body",
			response: &sock.Response{StatusCode: 404},
			expect:   logrus.Fields{"status_code": 404, "data_type": "", "data_len": 0},
		},
		{
			name:     "with body",
			response: &sock.Response{StatusCode: 200, DataType: "application/json", Data: []byte(`{"a":1}`)},
			expect:   logrus.Fields{"status_code": 200, "data_type": "application/json", "data_len": 7},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := responseLogFields(tt.response)

			if fmt.Sprint(got) != fmt.Sprint(tt.expect) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expect, got)
			}
		})
	}
}
