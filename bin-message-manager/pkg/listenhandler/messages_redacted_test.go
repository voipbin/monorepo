package listenhandler

import (
	"errors"
	"strings"
	"testing"

	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/logtest"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-message-manager/models/message"
	"monorepo/bin-message-manager/pkg/messagehandler"
)

const testRedactedText = "Your sign-in code is 482913 for the test."

func Test_processRequest_redactedPost(t *testing.T) {
	id := uuid.FromStringOrNil("5f00c9bc-f176-11ec-bda0-af0b8c9491f5")
	customerID := uuid.FromStringOrNil("fdca8fb4-a22b-11ec-8894-7bfd708fa894")
	source := &commonaddress.Address{Type: commonaddress.TypeTel, Target: "+15550100001"}
	destinations := []commonaddress.Address{{Type: commonaddress.TypeTel, Target: "+15550100002"}}

	valid := `{"id":"5f00c9bc-f176-11ec-bda0-af0b8c9491f5","customer_id":"fdca8fb4-a22b-11ec-8894-7bfd708fa894","source":{"type":"tel","target":"+15550100001"},"destinations":[{"type":"tel","target":"+15550100002"}],"text":"` + testRedactedText + `"}`

	tests := []struct {
		name string

		data    string
		sendErr error

		expectCall   bool
		expectStatus int
	}{
		{name: "normal", data: valid, expectCall: true, expectStatus: 200},
		{
			name:         "a typed error is answered with its own status",
			data:         valid,
			sendErr:      cerrors.PaymentRequired(commonoutline.ServiceNameMessageManager, "INSUFFICIENT_BALANCE", "no balance"),
			expectCall:   true,
			expectStatus: 402,
		},
		{name: "an untyped error is a server error", data: valid, sendErr: errors.New("boom"), expectCall: true, expectStatus: 500},
		{name: "broken json is a bad request and never reaches the handler", data: `{"text":"` + testRedactedText + `",`, expectStatus: 400},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lg := logtest.New(t)

			mc := gomock.NewController(t)
			defer mc.Finish()

			mockMessageHandler := messagehandler.NewMockMessageHandler(mc)
			h := &listenHandler{messageHandler: mockMessageHandler}

			if tt.expectCall {
				// the ordinary send must not be called: no expectation is set for it.
				mockMessageHandler.EXPECT().SendRedacted(gomock.Any(), id, customerID, source, destinations, testRedactedText).Return(&message.Message{
					Identity: commonidentity.Identity{ID: id},
					Text:     message.TextRedacted,
				}, tt.sendErr)
			}

			res, err := h.processRequest(&sock.Request{
				URI:      "/v1/messages/redacted",
				Method:   sock.RequestMethodPost,
				DataType: "application/json",
				Data:     []byte(tt.data),
			})
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res.StatusCode != tt.expectStatus {
				t.Errorf("Wrong status. expect: %d, got: %d", tt.expectStatus, res.StatusCode)
			}
			if tt.expectStatus == 200 && !strings.Contains(string(res.Data), message.TextRedacted) {
				t.Errorf("Wrong response. expect the placeholder, got: %s", res.Data)
			}

			// no entry of the request, the handler or the response carries the text
			lg.AssertAbsent(t, "482913", "sign-in code")
		})
	}
}

// Test_processRequest_redactedRouteIsSeparate checks that the ordinary send does not reach the redacted handler, that the
// redacted uri does not reach the ordinary send, and that only a POST is routed.
func Test_processRequest_redactedRouteIsSeparate(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	// no expectation: neither Send nor SendRedacted may be called by the GET.
	h := &listenHandler{messageHandler: messagehandler.NewMockMessageHandler(mc)}

	res, err := h.processRequest(&sock.Request{URI: "/v1/messages/redacted", Method: sock.RequestMethodGet})
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if res.StatusCode != 404 {
		t.Errorf("Wrong status. expect: 404, got: %d", res.StatusCode)
	}

	// the ordinary route keeps calling Send only
	mockMessageHandler := messagehandler.NewMockMessageHandler(mc)
	h = &listenHandler{messageHandler: mockMessageHandler}
	mockMessageHandler.EXPECT().Send(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), "hello").Return(&message.Message{}, nil)

	res, err = h.processRequest(&sock.Request{URI: "/v1/messages", Method: sock.RequestMethodPost, Data: []byte(`{"text":"hello"}`)})
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if res.StatusCode != 200 {
		t.Errorf("Wrong status. expect: 200, got: %d", res.StatusCode)
	}
}
