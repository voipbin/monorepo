package interprethandler

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	commonidentity "monorepo/bin-common-handler/models/identity"
	tmtranscribe "monorepo/bin-transcribe-manager/models/transcribe"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	cerrors "monorepo/bin-common-handler/models/errors"

	"monorepo/bin-interpret-manager/models/interpret"
	"monorepo/bin-interpret-manager/models/utterance"
	"monorepo/bin-interpret-manager/pkg/cachehandler"
	"monorepo/bin-interpret-manager/pkg/dbhandler"
)

func testTranscribe(id uuid.UUID) *tmtranscribe.Transcribe {
	return &tmtranscribe.Transcribe{Identity: commonidentity.Identity{ID: id}, HostID: idHost}
}

func Test_Get(t *testing.T) {
	boom := errors.New("db down")

	tests := []struct {
		name string

		row *interpret.Interpret
		err error

		expectStatus cerrors.Status
		expectReason string
		expectWrap   bool
	}{
		{name: "normal", row: testRow(interpret.StatusProgressing)},
		{name: "not found", err: dbhandler.ErrNotFound, expectStatus: cerrors.StatusNotFound, expectReason: "INTERPRET_NOT_FOUND"},
		{name: "database error", err: boom, expectWrap: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(tt.row, tt.err)

			res, err := fx.h.Get(context.Background(), idSession)
			switch {
			case tt.expectWrap:
				if !errors.Is(err, boom) || res != nil {
					t.Errorf("Wrong match. got: %v, %v", res, err)
				}
			case tt.expectReason != "":
				assertErr(t, err, tt.expectStatus, tt.expectReason)
			default:
				if err != nil || res != tt.row {
					t.Errorf("Wrong match. got: %v, %v", res, err)
				}
			}
		})
	}
}

func Test_List(t *testing.T) {
	filters := map[interpret.Field]any{interpret.FieldCustomerID: idCustomer, interpret.FieldDeleted: false}

	t.Run("normal", func(t *testing.T) {
		fx := newFixture(t)
		rows := []*interpret.Interpret{testRow(interpret.StatusEnded)}
		fx.db.EXPECT().InterpretList(gomock.Any(), uint64(10), "token", filters).Return(rows, nil)

		res, err := fx.h.List(context.Background(), 10, "token", filters)
		if err != nil || !reflect.DeepEqual(res, rows) {
			t.Errorf("Wrong match. got: %v, %v", res, err)
		}
	})

	t.Run("error", func(t *testing.T) {
		fx := newFixture(t)
		boom := errors.New("db down")
		fx.db.EXPECT().InterpretList(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, boom)

		res, err := fx.h.List(context.Background(), 10, "", nil)
		if res != nil || !errors.Is(err, boom) {
			t.Errorf("Wrong match. got: %v, %v", res, err)
		}
	})
}

func Test_Stop(t *testing.T) {
	tests := []struct {
		name string

		call func(h *interpretHandler) (*interpret.Interpret, error)

		expectReason interpret.EndReason
	}{
		{"api stop", func(h *interpretHandler) (*interpret.Interpret, error) {
			return h.Stop(context.Background(), idSession)
		}, interpret.EndReasonAPIStop},
		{"stop by call", func(h *interpretHandler) (*interpret.Interpret, error) {
			return h.StopByCall(context.Background(), idOriginCall)
		}, interpret.EndReasonFlowStop},
		{"stop by confbridge", func(h *interpretHandler) (*interpret.Interpret, error) {
			return h.StopByConfbridge(context.Background(), idConfbridge)
		}, interpret.EndReasonFlowStop},
	}

	for _, tt := range tests {
		for _, st := range []interpret.Status{interpret.StatusInitiating, interpret.StatusStarting, interpret.StatusProgressing} {
			t.Run(tt.name+" "+string(st), func(t *testing.T) {
				fx := newFixture(t)
				fdb := fx.useFakeDB(testRowMedia(st))
				fc := fx.useFakeCache()
				fc.preload(idOriginCall, idSession)
				fc.preloadConfbridge(idConfbridge, idSession)
				fm := fx.useFakeMedia()
				done := make(chan struct{})
				fm.onEvent = func(string) { onceCloser(done)() }

				res, err := tt.call(fx.h)
				if err != nil {
					t.Fatalf("Wrong match. expect: ok, got: %v", err)
				}
				waitDone(t, done)

				if res.EndReason != tt.expectReason {
					t.Errorf("Wrong match. expect: %s, got: %s", tt.expectReason, res.EndReason)
				}
				if res.Status != interpret.StatusEnding && res.Status != interpret.StatusEnded {
					t.Errorf("Wrong match. expect: ending or ended, got: %s", res.Status)
				}
				if row := fdb.get(idSession); row.Status != interpret.StatusEnded {
					t.Errorf("Wrong match. expect: ended, got: %s", row.Status)
				}
			})
		}
	}
}

func Test_Stop_noOp(t *testing.T) {
	for _, st := range []interpret.Status{interpret.StatusEnding, interpret.StatusEnded, interpret.StatusFailed} {
		t.Run(string(st), func(t *testing.T) {
			// strict mocks: the state is returned without any transition
			fx := newFixture(t)
			row := testRow(st)
			fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(row, nil)

			res, err := fx.h.Stop(context.Background(), idSession)
			if err != nil || res != row {
				t.Errorf("Wrong match. got: %v, %v", res, err)
			}
		})
	}
}

func Test_Stop_errors(t *testing.T) {
	boom := errors.New("boom")

	t.Run("not found", func(t *testing.T) {
		fx := newFixture(t)
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(nil, dbhandler.ErrNotFound)
		_, err := fx.h.Stop(context.Background(), idSession)
		assertErr(t, err, cerrors.StatusNotFound, "INTERPRET_NOT_FOUND")
	})

	t.Run("cas error", func(t *testing.T) {
		fx := newFixture(t)
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(testRow(interpret.StatusProgressing), nil)
		fx.db.EXPECT().InterpretStatusCAS(gomock.Any(), idSession, gomock.Any(), interpret.StatusEnding, interpret.EndReasonAPIStop, gomock.Any()).Return(false, boom)
		res, err := fx.h.Stop(context.Background(), idSession)
		if res != nil || !errors.Is(err, boom) {
			t.Errorf("Wrong match. got: %v, %v", res, err)
		}
	})

	t.Run("call without session", func(t *testing.T) {
		fx := newFixture(t)
		fx.cache.EXPECT().CallSessionGet(gomock.Any(), idOriginCall).Return(uuid.Nil, cachehandler.ErrNotFound)
		_, err := fx.h.StopByCall(context.Background(), idOriginCall)
		assertErr(t, err, cerrors.StatusNotFound, "INTERPRET_NOT_FOUND")
	})

	t.Run("call cache error", func(t *testing.T) {
		fx := newFixture(t)
		fx.cache.EXPECT().CallSessionGet(gomock.Any(), idOriginCall).Return(uuid.Nil, boom)
		_, err := fx.h.StopByCall(context.Background(), idOriginCall)
		if !errors.Is(err, boom) {
			t.Errorf("Wrong match. got: %v", err)
		}
	})

	t.Run("call session row missing", func(t *testing.T) {
		fx := newFixture(t)
		fx.cache.EXPECT().CallSessionGet(gomock.Any(), idOriginCall).Return(idSession, nil)
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(nil, dbhandler.ErrNotFound)
		_, err := fx.h.StopByCall(context.Background(), idOriginCall)
		assertErr(t, err, cerrors.StatusNotFound, "INTERPRET_NOT_FOUND")
	})

	t.Run("confbridge without session", func(t *testing.T) {
		fx := newFixture(t)
		fx.cache.EXPECT().ConfbridgeSessionGet(gomock.Any(), idConfbridge).Return(uuid.Nil, cachehandler.ErrNotFound)
		_, err := fx.h.StopByConfbridge(context.Background(), idConfbridge)
		assertErr(t, err, cerrors.StatusNotFound, "INTERPRET_NOT_FOUND")
	})

	t.Run("confbridge cache error", func(t *testing.T) {
		fx := newFixture(t)
		fx.cache.EXPECT().ConfbridgeSessionGet(gomock.Any(), idConfbridge).Return(uuid.Nil, boom)
		_, err := fx.h.StopByConfbridge(context.Background(), idConfbridge)
		if !errors.Is(err, boom) {
			t.Errorf("Wrong match. got: %v", err)
		}
	})

	t.Run("confbridge session row missing", func(t *testing.T) {
		fx := newFixture(t)
		fx.cache.EXPECT().ConfbridgeSessionGet(gomock.Any(), idConfbridge).Return(idSession, nil)
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(nil, dbhandler.ErrNotFound)
		_, err := fx.h.StopByConfbridge(context.Background(), idConfbridge)
		assertErr(t, err, cerrors.StatusNotFound, "INTERPRET_NOT_FOUND")
	})
}

func Test_Delete(t *testing.T) {
	deleted := testNow.Add(-time.Hour)
	sentinel := time.Date(9999, time.January, 1, 0, 0, 0, 0, time.UTC)

	t.Run("not found", func(t *testing.T) {
		fx := newFixture(t)
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(nil, dbhandler.ErrNotFound)
		_, err := fx.h.Delete(context.Background(), idSession)
		assertErr(t, err, cerrors.StatusNotFound, "INTERPRET_NOT_FOUND")
	})

	t.Run("already deleted returns the row", func(t *testing.T) {
		fx := newFixture(t)
		row := testRow(interpret.StatusEnded)
		row.TMDelete = &deleted
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(row, nil)
		res, err := fx.h.Delete(context.Background(), idSession)
		if err != nil || res != row {
			t.Errorf("Wrong match. got: %v, %v", res, err)
		}
	})

	for _, st := range []interpret.Status{interpret.StatusInitiating, interpret.StatusStarting, interpret.StatusProgressing, interpret.StatusEnding} {
		t.Run("active "+string(st)+" must be stopped first", func(t *testing.T) {
			fx := newFixture(t)
			fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(testRow(st), nil)
			_, err := fx.h.Delete(context.Background(), idSession)
			assertErr(t, err, cerrors.StatusFailedPrecondition, "INTERPRET_ACTIVE")
		})
	}

	for _, st := range []interpret.Status{interpret.StatusEnded, interpret.StatusFailed} {
		t.Run("terminal "+string(st), func(t *testing.T) {
			fx := newFixture(t)
			row := testRow(st)
			row.TMDelete = &sentinel
			after := testRow(st)
			after.TMDelete = &deleted
			gomock.InOrder(
				fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(row, nil),
				fx.db.EXPECT().InterpretDelete(gomock.Any(), idSession).Return(nil),
				fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(after, nil),
				fx.notify.EXPECT().PublishWebhookEvent(gomock.Any(), idCustomer, interpret.EventTypeInterpretDeleted, after),
			)

			res, err := fx.h.Delete(context.Background(), idSession)
			if err != nil || res != after {
				t.Errorf("Wrong match. got: %v, %v", res, err)
			}
		})
	}

	t.Run("delete error", func(t *testing.T) {
		fx := newFixture(t)
		boom := errors.New("tx failed")
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(testRow(interpret.StatusEnded), nil)
		fx.db.EXPECT().InterpretDelete(gomock.Any(), idSession).Return(boom)
		_, err := fx.h.Delete(context.Background(), idSession)
		if !errors.Is(err, boom) {
			t.Errorf("Wrong match. got: %v", err)
		}
	})

	t.Run("get after delete error", func(t *testing.T) {
		fx := newFixture(t)
		boom := errors.New("get failed")
		gomock.InOrder(
			fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(testRow(interpret.StatusEnded), nil),
			fx.db.EXPECT().InterpretDelete(gomock.Any(), idSession).Return(nil),
			fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(nil, boom),
		)
		_, err := fx.h.Delete(context.Background(), idSession)
		if !errors.Is(err, boom) {
			t.Errorf("Wrong match. got: %v", err)
		}
	})
}

func Test_UtteranceList(t *testing.T) {
	filters := map[utterance.Field]any{utterance.FieldInterpretID: idSession, utterance.FieldDeleted: false}

	t.Run("normal", func(t *testing.T) {
		fx := newFixture(t)
		rows := []*utterance.Utterance{{InterpretID: idSession}}
		fx.db.EXPECT().UtteranceList(gomock.Any(), uint64(5), "tok", filters).Return(rows, nil)
		res, err := fx.h.UtteranceList(context.Background(), idSession, 5, "tok")
		if err != nil || !reflect.DeepEqual(res, rows) {
			t.Errorf("Wrong match. got: %v, %v", res, err)
		}
	})

	t.Run("error", func(t *testing.T) {
		fx := newFixture(t)
		boom := errors.New("db down")
		fx.db.EXPECT().UtteranceList(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, boom)
		res, err := fx.h.UtteranceList(context.Background(), idSession, 5, "")
		if res != nil || !errors.Is(err, boom) {
			t.Errorf("Wrong match. got: %v, %v", res, err)
		}
	})
}
