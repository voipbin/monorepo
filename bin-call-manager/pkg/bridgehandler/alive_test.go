package bridgehandler

import (
	"context"
	"errors"
	"testing"

	"go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"monorepo/bin-call-manager/models/bridge"
	"monorepo/bin-call-manager/pkg/dbhandler"
	"monorepo/bin-call-manager/pkg/testhelper"
)

func newAliveHandler(t *testing.T) (*bridgeHandler, *dbhandler.MockDBHandler, *requesthandler.MockRequestHandler) {
	mc := gomock.NewController(t)
	mockDB := dbhandler.NewMockDBHandler(mc)
	mockReq := requesthandler.NewMockRequestHandler(mc)
	h := &bridgeHandler{
		utilHandler:   utilhandler.NewMockUtilHandler(mc),
		reqHandler:    mockReq,
		db:            mockDB,
		notifyHandler: notifyhandler.NewMockNotifyHandler(mc),
	}
	return h, mockDB, mockReq
}

func Test_IsAlive(t *testing.T) {
	const id = "b1862000-0000-4000-8000-000000000001"
	open := &bridge.Bridge{ID: id, AsteriskID: "ast-1"}
	errDB := errors.New("db failed")

	tests := []struct {
		name string

		row    *bridge.Bridge
		rowErr error
		astErr error
		cancel bool

		expectAlive bool
		expectErr   error
	}{
		{name: "exists", row: open, expectAlive: true},
		{name: "no row", rowErr: dbhandler.ErrNotFound},
		{name: "db error", rowErr: errDB, expectErr: errDB},
		{name: "ended row", row: &bridge.Bridge{ID: id, TMDelete: testhelper.TimePtr("2026-12-28T00:00:00.000000Z")}},
		{name: "asterisk has no such bridge", row: open, astErr: requesthandler.ErrNotFound},
		{name: "other asterisk error keeps the bridge", row: open, astErr: errors.New("timeout"), expectAlive: true},
		{name: "cancelled context is not alive", row: open, astErr: errors.New("canceled"), cancel: true, expectErr: context.Canceled},
		{name: "cancelled context with not found", row: open, astErr: requesthandler.ErrNotFound, cancel: true, expectErr: context.Canceled},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, mockDB, mockReq := newAliveHandler(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			mockDB.EXPECT().BridgeGetFromDB(ctx, id).Return(tt.row, tt.rowErr)
			if tt.row != nil && tt.row.TMDelete == nil {
				mockReq.EXPECT().AstBridgeGet(ctx, "ast-1", id).DoAndReturn(func(context.Context, string, string) (*bridge.Bridge, error) {
					if tt.cancel {
						cancel()
					}
					return nil, tt.astErr
				})
			}

			// no row is changed: the mock fails on any write.
			res, alive, err := h.IsAlive(ctx, id)
			if alive != tt.expectAlive || (res != nil) != tt.expectAlive {
				t.Errorf("wrong result. alive: %v, res: %v", alive, res)
			}
			if !errors.Is(err, tt.expectErr) {
				t.Errorf("wrong error. expect: %v, got: %v", tt.expectErr, err)
			}
		})
	}
}

func Test_Discard(t *testing.T) {
	const id = "b1862000-0000-4000-8000-000000000002"
	row := &bridge.Bridge{ID: id, AsteriskID: "ast-1", ReferenceType: bridge.ReferenceTypeConfbridge}
	errDelete := errors.New("delete failed")

	tests := []struct {
		name      string
		deleteErr error
		expectErr error
	}{
		{name: "ok"},
		{name: "the bridge is gone already", deleteErr: requesthandler.ErrNotFound},
		{name: "delete fails", deleteErr: errDelete, expectErr: errDelete},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, mockDB, mockReq := newAliveHandler(t)
			ctx := context.Background()

			// the row is ended before the asterisk is asked, so the destroy event is not passed on.
			gomock.InOrder(
				mockDB.EXPECT().BridgeEndIfOpen(ctx, id).Return(true, nil),
				mockDB.EXPECT().BridgeGetFromDB(ctx, id).Return(row, nil),
				mockReq.EXPECT().AstBridgeDelete(ctx, "ast-1", id).Return(tt.deleteErr),
			)

			if err := h.Discard(ctx, id); !errors.Is(err, tt.expectErr) {
				t.Errorf("wrong error. expect: %v, got: %v", tt.expectErr, err)
			}
		})
	}

	t.Run("the row cannot be ended", func(t *testing.T) {
		h, mockDB, mockReq := newAliveHandler(t)
		ctx := context.Background()

		mockDB.EXPECT().BridgeEndIfOpen(ctx, id).Return(false, errors.New("db failed"))
		mockDB.EXPECT().BridgeGet(gomock.Any(), id).Return(row, nil)
		mockReq.EXPECT().AstBridgeDelete(ctx, "ast-1", id).Return(nil)

		if err := h.Discard(ctx, id); err != nil {
			t.Errorf("wrong error: %v", err)
		}
	})
}
