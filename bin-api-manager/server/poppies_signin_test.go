package server

import (
	"testing"

	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/servicehandler"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"

	wcsignin "monorepo/bin-webchat-manager/models/signin"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"
)

func Test_PostPoppiesIdSignIn(t *testing.T) {
	const rotate = poppiesPath + "/" + poppyIDString + "/signing_key_rotate"
	const revoke = poppiesPath + "/" + poppyIDString + "/grants_revoke"
	id := uuid.FromStringOrNil(poppyIDString)

	rotated := func(revokePrevious bool) func(m *servicehandler.MockServiceHandler, a *auth.AuthIdentity) {
		return func(m *servicehandler.MockServiceHandler, a *auth.AuthIdentity) {
			m.EXPECT().WebchatPoppySigningKeyRotate(gomock.Any(), a, id, revokePrevious).Return(&wcsignin.KeyRotation{KID: "k"}, nil)
		}
	}

	s3Run(t, []s3Case{
		{name: "rotate without a body", method: "POST", path: rotate, setup: rotated(false), wantCode: 200, wantBody: `{"kid":"k"}`},
		{name: "rotate with an empty object", method: "POST", path: rotate, body: `{}`, setup: rotated(false), wantCode: 200, wantBody: `{"kid":"k"}`},
		{name: "rotate and drop", method: "POST", path: rotate, body: `{"revoke_previous":true}`, setup: rotated(true), wantCode: 200, wantBody: `{"kid":"k"}`},
		{name: "rotate with a bad body", method: "POST", path: rotate, body: `{"revoke_previous":"yes"}`, wantStatus: cerrors.StatusInvalidArgument, wantReason: "INVALID_JSON_BODY"},
		{name: "rotate with no auth", method: "POST", path: rotate, noAuth: true, wantStatus: cerrors.StatusUnauthenticated, wantReason: "AUTHENTICATION_REQUIRED"},
		{name: "rotate at the limit", method: "POST", path: rotate, setup: func(m *servicehandler.MockServiceHandler, a *auth.AuthIdentity) {
			m.EXPECT().WebchatPoppySigningKeyRotate(gomock.Any(), a, id, false).Return(nil, cerrors.FailedPrecondition(commonoutline.ServiceNameWebchatManager, "POPPY_SIGNING_KEY_LIMIT", "full"))
		}, wantStatus: cerrors.StatusFailedPrecondition, wantReason: "POPPY_SIGNING_KEY_LIMIT"},
		{name: "revoke", method: "POST", path: revoke, setup: func(m *servicehandler.MockServiceHandler, a *auth.AuthIdentity) {
			m.EXPECT().WebchatPoppyGrantsRevoke(gomock.Any(), a, id).Return(&wcsignin.GrantsRevocation{Revoked: 5}, nil)
		}, wantCode: 200, wantBody: `{"revoked":5}`},
		{name: "revoke with no auth", method: "POST", path: revoke, noAuth: true, wantStatus: cerrors.StatusUnauthenticated, wantReason: "AUTHENTICATION_REQUIRED"},
		{name: "revoke of the nil id", method: "POST", path: poppiesPath + "/" + poppyNilUUID + "/grants_revoke", wantStatus: cerrors.StatusInvalidArgument, wantReason: "INVALID_ID"},
	})
}
