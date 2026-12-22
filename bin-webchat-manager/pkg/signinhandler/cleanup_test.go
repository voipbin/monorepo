package signinhandler

import (
	"context"
	"errors"
	"testing"

	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-webchat-manager/pkg/dbhandler"
	"monorepo/bin-webchat-manager/pkg/keyhandler"
)

// The key cleanup runs also when the cleanup of the sign-in items fails.
func Test_CleanupRun_independent(t *testing.T) {
	mc := gomock.NewController(t)
	db := dbhandler.NewMockDBHandler(mc)
	h := NewSigninHandler(db, keyhandler.NewMockKeyHandler(mc), testBaseURL)

	db.EXPECT().SigninCleanup(gomock.Any(), gomock.Any()).Return(errors.New("failure"))
	db.EXPECT().PoppyKeyCleanup(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil)

	h.CleanupRun(context.Background())
}
