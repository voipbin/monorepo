package dbhandler

import (
	"context"
	"errors"
	"testing"

	"monorepo/bin-common-handler/pkg/utilhandler"
	"monorepo/bin-tts-manager/models/speaking"
	"monorepo/bin-tts-manager/models/streaming"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gofrs/uuid"
)

var errTestSQL = errors.New("test sql failure")

func Test_SpeakingUpdateStatus(t *testing.T) {
	id := uuid.Must(uuid.NewV4())
	// only a row in one of the given statuses is changed
	query := `UPDATE .+ SET status = \?, tm_update = \? WHERE id = \? AND status IN \(\?,\?\)`

	tests := []struct {
		name      string
		setup     func(mock sqlmock.Sqlmock)
		expectRes bool
		expectErr bool
	}{
		{
			name:      "changed",
			setup:     func(mock sqlmock.Sqlmock) { mock.ExpectExec(query).WillReturnResult(sqlmock.NewResult(0, 1)) },
			expectRes: true,
		},
		{
			name:  "not in the status",
			setup: func(mock sqlmock.Sqlmock) { mock.ExpectExec(query).WillReturnResult(sqlmock.NewResult(0, 0)) },
		},
		{
			name:      "query failure",
			setup:     func(mock sqlmock.Sqlmock) { mock.ExpectExec(query).WillReturnError(errTestSQL) },
			expectErr: true,
		},
		{
			name: "affected rows failure",
			setup: func(mock sqlmock.Sqlmock) {
				mock.ExpectExec(query).WillReturnResult(sqlmock.NewErrorResult(errTestSQL))
			},
			expectErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatalf("could not create mock: %v", err)
			}
			defer func() { _ = db.Close() }()
			tt.setup(mock)
			h := &dbHandler{db: db, util: utilhandler.NewUtilHandler()}

			res, err := h.SpeakingUpdateStatus(context.Background(), id, []speaking.Status{speaking.StatusInitiating, speaking.StatusActive}, speaking.StatusStopped)
			if res != tt.expectRes || tt.expectErr != (err != nil) {
				t.Errorf("Wrong result. res: %v, err: %v", res, err)
			}
			if errMock := mock.ExpectationsWereMet(); errMock != nil {
				t.Errorf("unfulfilled expectations: %v", errMock)
			}
		})
	}
}

func Test_SpeakingGetsByReference(t *testing.T) {
	referenceID := uuid.Must(uuid.NewV4())
	types := []streaming.ReferenceType{streaming.ReferenceTypeCall, streaming.ReferenceTypeCallJoin}
	// deleted rows are included and there is no limit
	query := `SELECT .+ WHERE reference_type IN \(\?,\?\) AND reference_id = \? AND status IN \(\?,\?\)$`

	tests := []struct {
		name      string
		setup     func(mock sqlmock.Sqlmock)
		expectErr bool
	}{
		{
			name:  "none",
			setup: func(mock sqlmock.Sqlmock) { mock.ExpectQuery(query).WillReturnRows(sqlmock.NewRows([]string{"id"})) },
		},
		{
			name:      "query failure",
			setup:     func(mock sqlmock.Sqlmock) { mock.ExpectQuery(query).WillReturnError(errTestSQL) },
			expectErr: true,
		},
		{
			name: "scan failure",
			setup: func(mock sqlmock.Sqlmock) {
				mock.ExpectQuery(query).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("x"))
			},
			expectErr: true,
		},
		{
			name: "rows failure",
			setup: func(mock sqlmock.Sqlmock) {
				mock.ExpectQuery(query).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("x").RowError(0, errTestSQL))
			},
			expectErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatalf("could not create mock: %v", err)
			}
			defer func() { _ = db.Close() }()
			tt.setup(mock)
			h := &dbHandler{db: db, util: utilhandler.NewUtilHandler()}

			res, err := h.SpeakingGetsByReference(context.Background(), types, referenceID)
			if tt.expectErr != (err != nil) || (err == nil && len(res) != 0) {
				t.Errorf("Wrong result. res: %v, err: %v", res, err)
			}
			if errMock := mock.ExpectationsWereMet(); errMock != nil {
				t.Errorf("unfulfilled expectations: %v", errMock)
			}
		})
	}
}
