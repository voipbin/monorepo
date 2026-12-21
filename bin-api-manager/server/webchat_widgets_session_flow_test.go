package server

import (
	"testing"

	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/servicehandler"
	cerrors "monorepo/bin-common-handler/models/errors"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"
)

// session_flow_id is optional in the request. The cases below pin which
// session flow id reaches the service handler for each way of sending it.
// The empty and malformed string cases pin the current FromStringOrNil
// behavior; they are not part of the API contract.
var sessionFlowTestCases = []struct {
	name string
	body string
	want uuid.UUID
}{
	{"omitted", `{"name":"n"}`, uuid.Nil},
	{"null", `{"name":"n","session_flow_id":null}`, uuid.Nil},
	{"nil_uuid", `{"name":"n","session_flow_id":"00000000-0000-0000-0000-000000000000"}`, uuid.Nil},
	{"empty_string", `{"name":"n","session_flow_id":""}`, uuid.Nil},
	{"malformed", `{"name":"n","session_flow_id":"not-a-uuid"}`, uuid.Nil},
	{"valid", `{"name":"n","session_flow_id":"00000000-0000-4000-8000-0000000000b1"}`, uuid.FromStringOrNil("00000000-0000-4000-8000-0000000000b1")},
}

func Test_PostWebchatWidgets_SessionFlowID(t *testing.T) {
	var cases []s3Case
	for _, tc := range sessionFlowTestCases {
		want := tc.want
		cases = append(cases, s3Case{
			name: tc.name, method: "POST", path: "/webchat_widgets", body: tc.body,
			setup: func(m *servicehandler.MockServiceHandler, a *auth.AuthIdentity) {
				m.EXPECT().WebchatWidgetCreate(gomock.Any(), a, "n", want, uuid.Nil, 0, false, nil).Return(nil, s3SvcErr())
			},
			wantStatus: cerrors.StatusNotFound, wantReason: "S3_SVC_NOT_FOUND",
		})
	}
	s3Run(t, cases)
}

func Test_PutWebchatWidgetsId_SessionFlowID(t *testing.T) {
	var cases []s3Case
	for _, tc := range sessionFlowTestCases {
		want := tc.want
		cases = append(cases, s3Case{
			name: tc.name, method: "PUT", path: "/webchat_widgets/00000000-0000-4000-8000-0000000000a1", body: tc.body,
			setup: func(m *servicehandler.MockServiceHandler, a *auth.AuthIdentity) {
				m.EXPECT().WebchatWidgetUpdate(gomock.Any(), a, s3UUID1, "n", want, uuid.Nil, 0, nil, nil).Return(nil, s3SvcErr())
			},
			wantStatus: cerrors.StatusNotFound, wantReason: "S3_SVC_NOT_FOUND",
		})
	}
	s3Run(t, cases)
}
