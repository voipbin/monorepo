package listenhandler

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
	"go.uber.org/mock/gomock"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"

	"monorepo/bin-email-manager/models/email"
	"monorepo/bin-email-manager/pkg/emailhandler"
)

func Test_processRequest_emailsRedactedPost(t *testing.T) {
	body := []byte(`{"customer_id":"11111111-0000-11f0-8000-000000000001","destinations":[{"type":"email","target":"visitor@example.com"}],"subject":"Code 482913","content":"482913"}`)

	tests := []struct {
		name   string
		uri    string
		data   []byte
		err    error
		calls  int
		status int
	}{
		{"sent", "/v1/emails/redacted", body, nil, 1, 200},
		{"refused", "/v1/emails/redacted", body, cerrors.FailedPrecondition(commonoutline.ServiceNameEmailManager, "X", "x"), 1, 409},
		{"error with an address", "/v1/emails/redacted", body, errors.New("refused visitor@example.com"), 1, 400},
		{"broken body", "/v1/emails/redacted", []byte(`{"content":"482913"`), nil, 0, 400},
		{"attachments", "/v1/emails/redacted", []byte(`{"content":"482913","attachments":[{}]}`), nil, 0, 400},
		{"unknown route", "/v1/unknown", body, nil, 0, 404},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := &bytes.Buffer{}
			logrus.SetOutput(logs)
			logrus.SetLevel(logrus.DebugLevel)
			t.Cleanup(func() {
				logrus.SetOutput(os.Stderr)
				logrus.SetLevel(logrus.InfoLevel)
			})

			mc := gomock.NewController(t)
			mockEmail := emailhandler.NewMockEmailHandler(mc)
			h := &listenHandler{emailHandler: mockEmail}

			mockEmail.EXPECT().CreateRedacted(gomock.Any(), uuid.FromStringOrNil("11111111-0000-11f0-8000-000000000001"), uuid.Nil, gomock.Any(), "Code 482913", "482913").
				Return(&email.Email{Subject: email.SubjectRedacted}, tt.err).Times(tt.calls)

			res, err := h.processRequest(&sock.Request{URI: tt.uri, Method: sock.RequestMethodPost, DataType: "application/json", Data: tt.data})
			if err != nil || res.StatusCode != tt.status {
				t.Errorf("Wrong match. expect: %d, got: %+v, %v", tt.status, res, err)
			}
			for _, secret := range []string{"482913", "visitor@example.com"} {
				if strings.Contains(logs.String(), secret) {
					t.Errorf("Wrong match. the log holds %q: %s", secret, logs.String())
				}
			}
		})
	}
}
