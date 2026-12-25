package server

import (
	"testing"

	cmcall "monorepo/bin-call-manager/models/call"
	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	fmaction "monorepo/bin-flow-manager/models/action"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/servicehandler"
)

// Test_dialTimeout_http: the request body value reaches the service handler and its 400 is returned as is.
func Test_dialTimeout_http(t *testing.T) {
	errInvalid := cerrors.InvalidArgument(commonoutline.ServiceNameCallManager, cmcall.ReasonInvalidDialTimeout, cmcall.MessageInvalidDialTimeout)

	s1Run(t, []s1Case{
		{
			name:   "calls",
			method: "POST",
			path:   "/calls",
			body:   `{"dial_timeout":30}`,
			setup: func(m *servicehandler.MockServiceHandler, a *auth.AuthIdentity) {
				m.EXPECT().CallCreate(gomock.Any(), a, uuid.Nil, []fmaction.Action{}, &commonaddress.Address{}, []commonaddress.Address{}, "", map[string]string(nil), 30).Return(nil, nil, errInvalid)
			},
			wantStatus: cerrors.StatusInvalidArgument,
			wantReason: cmcall.ReasonInvalidDialTimeout,
		},
		{
			name:   "groupcalls",
			method: "POST",
			path:   "/groupcalls",
			body:   `{"source":{},"destinations":[],"ring_method":"","answer_method":"","dial_timeout":30}`,
			setup: func(m *servicehandler.MockServiceHandler, a *auth.AuthIdentity) {
				m.EXPECT().GroupcallCreate(gomock.Any(), a, commonaddress.Address{}, []commonaddress.Address{}, uuid.Nil, []fmaction.Action{}, gomock.Any(), gomock.Any(), 30).Return(nil, errInvalid)
			},
			wantStatus: cerrors.StatusInvalidArgument,
			wantReason: cmcall.ReasonInvalidDialTimeout,
		},
	})
}
