package server

import (
	"testing"

	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/servicehandler"
	cerrors "monorepo/bin-common-handler/models/errors"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"
)

// run_message_flow_after_session_flow is optional in the request. POST maps an
// omitted/null value to false; PUT keeps nil so webchat-manager leaves the
// stored value untouched.
func Test_PostWebchatWidgets_RunMessageFlowAfterSessionFlow(t *testing.T) {
	tests := []struct {
		name string
		body string
		want bool
	}{
		{"omitted", `{"name":"n"}`, false},
		{"null", `{"name":"n","run_message_flow_after_session_flow":null}`, false},
		{"true", `{"name":"n","run_message_flow_after_session_flow":true}`, true},
		{"false", `{"name":"n","run_message_flow_after_session_flow":false}`, false},
	}

	var cases []s3Case
	for _, tt := range tests {
		want := tt.want
		cases = append(cases, s3Case{
			name: tt.name, method: "POST", path: "/webchat_widgets", body: tt.body,
			setup: func(m *servicehandler.MockServiceHandler, a *auth.AuthIdentity) {
				m.EXPECT().WebchatWidgetCreate(gomock.Any(), a, "n", uuid.Nil, uuid.Nil, 0, want, nil).Return(nil, s3SvcErr())
			},
			wantStatus: cerrors.StatusNotFound, wantReason: "S3_SVC_NOT_FOUND",
		})
	}
	s3Run(t, cases)
}

func Test_PutWebchatWidgetsId_RunMessageFlowAfterSessionFlow(t *testing.T) {
	valTrue := true
	valFalse := false

	tests := []struct {
		name string
		body string
		want *bool
	}{
		{"omitted", `{"name":"n"}`, nil},
		{"null", `{"name":"n","run_message_flow_after_session_flow":null}`, nil},
		{"true", `{"name":"n","run_message_flow_after_session_flow":true}`, &valTrue},
		{"false", `{"name":"n","run_message_flow_after_session_flow":false}`, &valFalse},
	}

	var cases []s3Case
	for _, tt := range tests {
		want := tt.want
		cases = append(cases, s3Case{
			name: tt.name, method: "PUT", path: "/webchat_widgets/00000000-0000-4000-8000-0000000000a1", body: tt.body,
			setup: func(m *servicehandler.MockServiceHandler, a *auth.AuthIdentity) {
				m.EXPECT().WebchatWidgetUpdate(gomock.Any(), a, s3UUID1, "n", uuid.Nil, uuid.Nil, 0, want, nil).Return(nil, s3SvcErr())
			},
			wantStatus: cerrors.StatusNotFound, wantReason: "S3_SVC_NOT_FOUND",
		})
	}
	s3Run(t, cases)
}
