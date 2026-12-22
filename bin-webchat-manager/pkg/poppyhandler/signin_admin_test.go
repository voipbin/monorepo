package poppyhandler

import (
	"context"
	"testing"

	gomock "go.uber.org/mock/gomock"
)

// The revocation goes on when the caller stopped waiting.
func Test_GrantsRevoke_canceledCaller(t *testing.T) {
	mc := gomock.NewController(t)
	h, db, _ := newTestHandler(mc)
	p := testPoppy()

	ctx, cancel := context.WithCancel(context.Background())
	db.EXPECT().PoppyGetFresh(gomock.Any(), p.ID).Return(p, nil)
	db.EXPECT().SigninGrantRevokeByPoppy(gomock.Any(), p.ID).DoAndReturn(func(c context.Context, _ any) (int64, error) {
		cancel()
		return 1, c.Err()
	})

	res, err := h.GrantsRevoke(ctx, p.CustomerID, p.ID)
	if err != nil || res.Revoked != 1 {
		t.Errorf("Wrong result. got: %v, err: %v", res, err)
	}
}
