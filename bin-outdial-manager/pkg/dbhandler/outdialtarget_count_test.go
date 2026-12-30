package dbhandler

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-outdial-manager/models/outdial"
	"monorepo/bin-outdial-manager/models/outdialtarget"
	"monorepo/bin-outdial-manager/pkg/cachehandler"
)

func Test_OutdialTargetCountByOutdialIDs(t *testing.T) {
	mc := gomock.NewController(t)

	mockCache := cachehandler.NewMockCacheHandler(mc)
	mockCache.EXPECT().OutdialTargetSet(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	h := handler{
		db:          dbTest,
		cache:       mockCache,
		utilHandler: utilhandler.NewUtilHandler(),
	}
	ctx := context.Background()

	outdialMixed := uuid.Must(uuid.NewV4())
	outdialSecond := uuid.Must(uuid.NewV4())
	outdialEmpty := uuid.Must(uuid.NewV4())
	outdialNotAsked := uuid.Must(uuid.NewV4())

	tm := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	create := func(outdialID uuid.UUID, status outdialtarget.Status) uuid.UUID {
		t.Helper()
		id := uuid.Must(uuid.NewV4())
		if err := h.OutdialTargetCreate(ctx, &outdialtarget.OutdialTarget{ID: id, OutdialID: outdialID, Status: status, TMCreate: &tm}); err != nil {
			t.Fatalf("could not create the target. err: %v", err)
		}
		return id
	}

	idle := create(outdialMixed, outdialtarget.StatusIdle)
	create(outdialMixed, outdialtarget.StatusIdle)
	create(outdialMixed, outdialtarget.StatusIdle)
	progressing := create(outdialMixed, outdialtarget.StatusProgressing)
	create(outdialMixed, outdialtarget.StatusProgressing)
	create(outdialMixed, outdialtarget.StatusDone)
	create(outdialMixed, "unknown")
	withoutStatus := create(outdialMixed, outdialtarget.StatusIdle)
	if _, err := dbTest.Exec("update outdial_outdialtargets set status = null where id = ?", withoutStatus.Bytes()); err != nil {
		t.Fatalf("could not clear the status. err: %v", err)
	}
	deleted := create(outdialMixed, outdialtarget.StatusDone)
	if err := h.OutdialTargetDelete(ctx, deleted); err != nil {
		t.Fatalf("could not delete the target. err: %v", err)
	}
	create(outdialSecond, outdialtarget.StatusDone)
	create(outdialNotAsked, outdialtarget.StatusIdle)

	ids := []uuid.UUID{outdialMixed, outdialSecond, outdialEmpty}
	check := func(step string, mixed outdial.TargetCounts) {
		t.Helper()
		res, err := h.OutdialTargetCountByOutdialIDs(ctx, ids)
		if err != nil {
			t.Fatalf("%s: could not count. err: %v", step, err)
		}
		expect := map[uuid.UUID]*outdial.TargetCounts{
			outdialMixed:  &mixed,
			outdialSecond: {Total: 1, Done: 1},
			outdialEmpty:  {},
		}
		if !reflect.DeepEqual(expect, res) {
			t.Errorf("%s: wrong counts. expect: %+v, got: %+v", step, expect[outdialMixed], res[outdialMixed])
		}
	}

	check("initial", outdial.TargetCounts{Total: 6, Idle: 3, Progressing: 2, Done: 1})

	// the counts follow every kind of change at once
	create(outdialMixed, outdialtarget.StatusIdle)
	check("after create", outdial.TargetCounts{Total: 7, Idle: 4, Progressing: 2, Done: 1})

	if err := h.OutdialTargetUpdateProgressing(ctx, idle, 0); err != nil {
		t.Fatalf("could not set progressing. err: %v", err)
	}
	check("after progressing", outdial.TargetCounts{Total: 7, Idle: 3, Progressing: 3, Done: 1})

	if err := h.OutdialTargetUpdate(ctx, progressing, map[outdialtarget.Field]any{outdialtarget.FieldStatus: outdialtarget.StatusDone}); err != nil {
		t.Fatalf("could not set done. err: %v", err)
	}
	check("after done", outdial.TargetCounts{Total: 7, Idle: 3, Progressing: 2, Done: 2})

	if err := h.OutdialTargetDelete(ctx, progressing); err != nil {
		t.Fatalf("could not delete the target. err: %v", err)
	}
	check("after delete", outdial.TargetCounts{Total: 6, Idle: 3, Progressing: 2, Done: 1})
}

func Test_OutdialTargetCountByOutdialIDs_noIDs(t *testing.T) {
	// no database: an empty request must not query
	h := handler{}

	res, err := h.OutdialTargetCountByOutdialIDs(context.Background(), nil)
	if err != nil || len(res) != 0 {
		t.Errorf("wrong result. res: %v, err: %v", res, err)
	}
}

func Test_OutdialTargetCountByOutdialIDs_errors(t *testing.T) {
	id := uuid.FromStringOrNil("5d3c1f1e-9a0e-4c55-9d2c-0f4d8a9b6a11")
	columns := []string{"outdial_id", "status", "count(*)"}

	tests := []struct {
		name  string
		setup func(q *sqlmock.ExpectedQuery)
	}{
		{"query error", func(q *sqlmock.ExpectedQuery) { q.WillReturnError(errInjected) }},
		{"scan error", func(q *sqlmock.ExpectedQuery) {
			q.WillReturnRows(sqlmock.NewRows(columns).AddRow(id.Bytes(), "idle", "not a number"))
		}},
		{"unexpected outdial id", func(q *sqlmock.ExpectedQuery) {
			q.WillReturnRows(sqlmock.NewRows(columns).AddRow(uuid.Nil.Bytes(), "idle", 1))
		}},
		{"row iteration error", func(q *sqlmock.ExpectedQuery) {
			q.WillReturnRows(sqlmock.NewRows(columns).AddRow(id.Bytes(), "idle", 1).RowError(0, errInjected))
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, mock := newMockHandler(t, gomock.NewController(t))
			tt.setup(mock.ExpectQuery("(?i)select outdial_id, status, count"))

			res, err := h.OutdialTargetCountByOutdialIDs(context.Background(), []uuid.UUID{id})
			if err == nil || res != nil {
				t.Errorf("expected an error without a result. res: %v, err: %v", res, err)
			}
		})
	}
}

// The query ends with its context. The count limit of the caller depends on it.
func Test_OutdialTargetCountByOutdialIDs_canceled(t *testing.T) {
	h := handler{db: dbTest}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	res, err := h.OutdialTargetCountByOutdialIDs(ctx, []uuid.UUID{uuid.Must(uuid.NewV4())})
	if !errors.Is(err, context.Canceled) || res != nil {
		t.Errorf("wrong result. res: %v, err: %v", res, err)
	}
}
