package outdialtargethandler

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-outdial-manager/models/outdial"
	"monorepo/bin-outdial-manager/pkg/dbhandler"
)

func newCountTestHandler(t *testing.T) (*outdialTargetHandler, *dbhandler.MockDBHandler) {
	t.Helper()
	mc := gomock.NewController(t)
	mockDB := dbhandler.NewMockDBHandler(mc)
	h := NewOutdialTargetHandler(mockDB, requesthandler.NewMockRequestHandler(mc), notifyhandler.NewMockNotifyHandler(mc))
	return h.(*outdialTargetHandler), mockDB
}

func countReason(err error) (cerrors.Status, string) {
	var ve *cerrors.VoipbinError
	if !errors.As(err, &ve) {
		return "", ""
	}
	return ve.Status, ve.Reason
}

// waitPlaces waits until the given number of places are taken.
func waitPlaces(t *testing.T, h *outdialTargetHandler, taken int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for len(h.countSlots) != taken {
		if time.Now().After(deadline) {
			t.Fatalf("wrong number of taken places. expect: %d, got: %d", taken, len(h.countSlots))
		}
		time.Sleep(time.Millisecond)
	}
}

func Test_CountByOutdialIDs(t *testing.T) {
	ids := []uuid.UUID{uuid.FromStringOrNil("7b0f7a52-1f43-4f39-8f64-0a1f9b9d3a10")}
	counts := map[uuid.UUID]*outdial.TargetCounts{ids[0]: {Total: 1, Idle: 1}}

	h, mockDB := newCountTestHandler(t)
	if cap(h.countSlots) != 4 || h.countWaitTimeout != 2*time.Second || h.countQueryTimeout != 30*time.Second {
		t.Errorf("wrong limits. places: %d, wait: %v, query: %v", cap(h.countSlots), h.countWaitTimeout, h.countQueryTimeout)
	}

	mockDB.EXPECT().OutdialTargetCountByOutdialIDs(gomock.Any(), ids).Return(counts, nil)
	res, err := h.CountByOutdialIDs(context.Background(), ids)
	if err != nil || !reflect.DeepEqual(res, counts) {
		t.Errorf("wrong result. res: %v, err: %v", res, err)
	}
	waitPlaces(t, h, 0)

	errDB := errors.New("db failure")
	mockDB.EXPECT().OutdialTargetCountByOutdialIDs(gomock.Any(), ids).Return(nil, errDB)
	res, err = h.CountByOutdialIDs(context.Background(), ids)
	if res != nil || !errors.Is(err, errDB) {
		t.Errorf("wrong result. res: %v, err: %v", res, err)
	}
	waitPlaces(t, h, 0)
}

func Test_CountByOutdialIDs_busyAndTimeout(t *testing.T) {
	ids := []uuid.UUID{uuid.FromStringOrNil("7b0f7a52-1f43-4f39-8f64-0a1f9b9d3a10")}

	h, mockDB := newCountTestHandler(t)
	h.countWaitTimeout = 20 * time.Millisecond

	release := make(chan struct{})
	mockDB.EXPECT().OutdialTargetCountByOutdialIDs(gomock.Any(), ids).DoAndReturn(
		func(context.Context, []uuid.UUID) (map[uuid.UUID]*outdial.TargetCounts, error) {
			<-release
			return nil, nil
		}).Times(countConcurrency)

	// the caller gets a timeout while the statement keeps its place
	for i := 1; i <= countConcurrency; i++ {
		res, err := h.CountByOutdialIDs(context.Background(), ids)
		status, reason := countReason(err)
		if res != nil || status != cerrors.StatusUnavailable || reason != "OUTDIAL_TARGET_COUNT_TIMEOUT" {
			t.Fatalf("wrong result. res: %v, err: %v", res, err)
		}
		waitPlaces(t, h, i)
	}

	// no place left: refused without a query
	res, err := h.CountByOutdialIDs(context.Background(), ids)
	status, reason := countReason(err)
	if res != nil || status != cerrors.StatusUnavailable || reason != "OUTDIAL_TARGET_COUNT_BUSY" {
		t.Errorf("wrong result. res: %v, err: %v", res, err)
	}

	// the places are free again once the statements have returned
	close(release)
	waitPlaces(t, h, 0)
	mockDB.EXPECT().OutdialTargetCountByOutdialIDs(gomock.Any(), ids).Return(map[uuid.UUID]*outdial.TargetCounts{}, nil)
	h.countWaitTimeout = 5 * time.Second
	if _, err := h.CountByOutdialIDs(context.Background(), ids); err != nil {
		t.Errorf("expected no error. err: %v", err)
	}
}

func Test_CountByOutdialIDs_queryLimit(t *testing.T) {
	ids := []uuid.UUID{uuid.FromStringOrNil("7b0f7a52-1f43-4f39-8f64-0a1f9b9d3a10")}

	h, mockDB := newCountTestHandler(t)
	h.countWaitTimeout = 5 * time.Second
	h.countQueryTimeout = 20 * time.Millisecond

	type key struct{}
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), key{}, "v"))
	cancel() // the query does not end with the request

	mockDB.EXPECT().OutdialTargetCountByOutdialIDs(gomock.Any(), ids).DoAndReturn(
		func(qctx context.Context, _ []uuid.UUID) (map[uuid.UUID]*outdial.TargetCounts, error) {
			if errStart := qctx.Err(); errStart != nil {
				return nil, errStart
			}
			<-qctx.Done() // only the query limit ends this
			return nil, qctx.Err()
		})

	_, err := h.CountByOutdialIDs(ctx, ids)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("wrong error. expect: deadline exceeded, got: %v", err)
	}
	waitPlaces(t, h, 0)
}
