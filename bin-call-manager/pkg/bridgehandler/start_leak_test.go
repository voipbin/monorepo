package bridgehandler

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/bridge"
	"monorepo/bin-call-manager/pkg/dbhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
)

const (
	leakAsteriskID = "ast-test-1"
	leakBridgeID   = "6c1d2e3f-0001-11f0-8000-000000000002"
	leakBridgeName = "reference_type=call,reference_id=2e0b5a62-0001-11f0-8000-000000000003"
)

var leakTypes = []bridge.Type{bridge.TypeMixing, bridge.TypeVideoSFU}

// leakInsertedBridge is the row the pre-insert is expected to write.
func leakInsertedBridge() *bridge.Bridge {
	return &bridge.Bridge{
		AsteriskID:    leakAsteriskID,
		ID:            leakBridgeID,
		Name:          leakBridgeName,
		Type:          "mixing,video_sfu",
		ChannelIDs:    []string{},
		ReferenceType: bridge.ReferenceTypeCall,
	}
}

func Test_Start_no_wait(t *testing.T) {
	h, m := newCovHandler(t)
	ctx := context.Background()

	// the success path: one insert, one read-back from the database, one create request, no delete, no poll.
	gomock.InOrder(
		m.db.EXPECT().BridgeCreate(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, b *bridge.Bridge) error {
			if b.ID != leakBridgeID || b.AsteriskID != leakAsteriskID || b.Type != "mixing,video_sfu" || b.ChannelIDs == nil || len(b.ChannelIDs) != 0 || b.ReferenceType != bridge.ReferenceTypeCall {
				t.Errorf("Wrong match. inserted row: %v", b)
			}
			return nil
		}),
		m.db.EXPECT().BridgeGetFromDB(ctx, leakBridgeID).Return(leakInsertedBridge(), nil),
		m.req.EXPECT().AstBridgeCreate(ctx, leakAsteriskID, leakBridgeID, leakBridgeName, leakTypes).Return(nil),
	)

	// the mock order above is the check: one insert, one read from the database, one request, and nothing polls.
	res, err := h.Start(ctx, leakAsteriskID, leakBridgeID, leakBridgeName, leakTypes)
	if err != nil || res == nil || res.ID != leakBridgeID {
		t.Fatalf("Wrong match. got: (%v, %v)", res, err)
	}
	checkNoGetWithTimeoutGoroutine(t)
}

func Test_Start_failure_cleanup(t *testing.T) {
	notFound := fmt.Errorf("could not get: %w", requesthandler.ErrNotFound)

	tests := []struct {
		name string

		createErr error // AstBridgeCreate error
		deleteErr error // cleanup AstBridgeDelete error
		endErrs   []error
	}{
		{name: "create error", createErr: errCov, endErrs: []error{nil}},
		{name: "create response timeout, bridge was not created", createErr: errCov, deleteErr: notFound, endErrs: []error{nil}},
		{name: "delete error is only logged", createErr: errCov, deleteErr: errCov, endErrs: []error{nil}},
		{name: "end error does not stop the delete", createErr: errCov, endErrs: []error{errCov, errCov}},
		{name: "end error retried once", createErr: errCov, endErrs: []error{errCov, nil}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, m := newCovHandler(t)

			// the caller context is already cancelled. the cleanup must still run.
			ctx, cancel := context.WithCancel(context.Background())

			m.db.EXPECT().BridgeCreate(gomock.Any(), gomock.Any()).Return(nil)
			// the read-back of Start, then the row read of the cleanup.
			m.db.EXPECT().BridgeGetFromDB(gomock.Any(), leakBridgeID).Return(leakInsertedBridge(), nil).Times(2)
			m.req.EXPECT().AstBridgeCreate(gomock.Any(), leakAsteriskID, leakBridgeID, leakBridgeName, leakTypes).DoAndReturn(
				func(_ context.Context, _, _, _ string, _ []bridge.Type) error {
					cancel()
					return tt.createErr
				})

			var calls []string
			for _, endErr := range tt.endErrs {
				endErr := endErr
				m.db.EXPECT().BridgeEndIfOpen(gomock.Any(), leakBridgeID).DoAndReturn(func(c context.Context, _ string) (bool, error) {
					if c.Err() != nil {
						t.Errorf("Wrong match. the cleanup context is cancelled: %v", c.Err())
					}
					if _, ok := c.Deadline(); !ok {
						t.Errorf("Wrong match. the cleanup end has no deadline")
					}
					calls = append(calls, "end")
					return endErr == nil, endErr
				})
			}
			m.req.EXPECT().AstBridgeDelete(gomock.Any(), leakAsteriskID, leakBridgeID).DoAndReturn(func(c context.Context, _, _ string) error {
				if c.Err() != nil {
					t.Errorf("Wrong match. the cleanup context is cancelled: %v", c.Err())
				}
				if _, ok := c.Deadline(); !ok {
					t.Errorf("Wrong match. the cleanup delete has no deadline")
				}
				calls = append(calls, "delete")
				return tt.deleteErr
			})

			res, err := h.Start(ctx, leakAsteriskID, leakBridgeID, leakBridgeName, leakTypes)
			if res != nil || !errors.Is(err, tt.createErr) {
				t.Errorf("Wrong match. expect: (nil, %v), got: (%v, %v)", tt.createErr, res, err)
			}
			if len(calls) == 0 || calls[len(calls)-1] != "delete" {
				t.Errorf("Wrong match. the end must run before the delete, calls: %v", calls)
			}
		})
	}
}

func Test_Start_insert_fail(t *testing.T) {
	h, m := newCovHandler(t)
	ctx := context.Background()

	// nothing is sent to the asterisk and nothing is cleaned when the insert itself failed.
	m.db.EXPECT().BridgeCreate(ctx, gomock.Any()).Return(errCov)

	res, err := h.Start(ctx, leakAsteriskID, leakBridgeID, leakBridgeName, leakTypes)
	if res != nil || err == nil {
		t.Errorf("Wrong match. expect: (nil, error), got: (%v, %v)", res, err)
	}
}

func Test_Start_readback_fail_cleans_up(t *testing.T) {
	h, m := newCovHandler(t)
	ctx := context.Background()

	m.db.EXPECT().BridgeCreate(ctx, gomock.Any()).Return(nil)
	m.db.EXPECT().BridgeGetFromDB(ctx, leakBridgeID).Return(nil, errCov)
	m.db.EXPECT().BridgeEndIfOpen(gomock.Any(), leakBridgeID).Return(true, nil)
	// the cleanup reads the row to find the asterisk id, and falls back to the argument when it cannot.
	m.db.EXPECT().BridgeGetFromDB(gomock.Any(), leakBridgeID).Return(nil, errCov)
	m.req.EXPECT().AstBridgeDelete(gomock.Any(), leakAsteriskID, leakBridgeID).Return(nil)

	res, err := h.Start(ctx, leakAsteriskID, leakBridgeID, leakBridgeName, leakTypes)
	if res != nil || err == nil {
		t.Errorf("Wrong match. expect: (nil, error), got: (%v, %v)", res, err)
	}
}

func Test_Start_cleanup_bounds(t *testing.T) {
	// the worker hold of the failure path is the create timeout (3 s) + 2 s + 3 s. pinned by value.
	if startCleanupEndTimeout != 2*time.Second || startCleanupDeleteTimeout != 3*time.Second {
		t.Errorf("Wrong match. end: %v, delete: %v", startCleanupEndTimeout, startCleanupDeleteTimeout)
	}
}

func Test_Create_branches(t *testing.T) {
	refID := "2e0b5a62-0001-11f0-8000-000000000003"
	open := &bridge.Bridge{AsteriskID: leakAsteriskID, ID: leakBridgeID, ChannelIDs: []string{"ch-1"}}
	endedAt := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	ended := &bridge.Bridge{AsteriskID: leakAsteriskID, ID: leakBridgeID, ChannelIDs: []string{}, TMDelete: &endedAt}

	call := func(h *bridgeHandler) (*bridge.Bridge, error) {
		return h.Create(context.Background(), leakAsteriskID, leakBridgeID, leakBridgeName, bridge.TypeMixing, bridge.TechSoftmix, "stasis", "Stasis", "", "", bridge.ReferenceTypeCall, mustUUID(refID))
	}

	t.Run("open row is updated only, nothing inserted, nothing deleted", func(t *testing.T) {
		h, m := newCovHandler(t)
		m.db.EXPECT().BridgeUpdateReported(gomock.Any(), leakBridgeID, gomock.Any(), bridge.TypeMixing, bridge.TechSoftmix, "stasis", "Stasis", "", "").Return(open, nil)

		res, err := call(h)
		if err != nil || res != open {
			t.Errorf("Wrong match. got: (%v, %v)", res, err)
		}
	})

	t.Run("ended row sends a delete and writes nothing", func(t *testing.T) {
		h, m := newCovHandler(t)
		m.db.EXPECT().BridgeUpdateReported(gomock.Any(), leakBridgeID, gomock.Any(), bridge.TypeMixing, bridge.TechSoftmix, "stasis", "Stasis", "", "").Return(ended, nil)
		m.req.EXPECT().AstBridgeDelete(gomock.Any(), leakAsteriskID, leakBridgeID).DoAndReturn(func(c context.Context, _, _ string) error {
			// the delete must not depend on the event context, and must be bounded.
			if c.Err() != nil {
				t.Errorf("Wrong match. the delete context is cancelled: %v", c.Err())
			}
			if _, ok := c.Deadline(); !ok {
				t.Errorf("Wrong match. the delete has no deadline")
			}
			return nil
		})

		// the event context is already cancelled.
		cancelled, cancel := context.WithCancel(context.Background())
		cancel()
		res, err := h.Create(cancelled, leakAsteriskID, leakBridgeID, leakBridgeName, bridge.TypeMixing, bridge.TechSoftmix, "stasis", "Stasis", "", "", bridge.ReferenceTypeCall, mustUUID(refID))
		if err != nil || res != ended {
			t.Errorf("Wrong match. got: (%v, %v)", res, err)
		}
	})

	t.Run("delete failure of an ended row is only logged", func(t *testing.T) {
		h, m := newCovHandler(t)
		m.db.EXPECT().BridgeUpdateReported(gomock.Any(), leakBridgeID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(ended, nil)
		m.req.EXPECT().AstBridgeDelete(gomock.Any(), leakAsteriskID, leakBridgeID).Return(errCov)

		if res, err := call(h); err != nil || res != ended {
			t.Errorf("Wrong match. got: (%v, %v)", res, err)
		}
	})

	t.Run("missing row is inserted", func(t *testing.T) {
		h, m := newCovHandler(t)
		inserted := &bridge.Bridge{AsteriskID: leakAsteriskID, ID: leakBridgeID, ChannelIDs: []string{}}
		m.db.EXPECT().BridgeUpdateReported(gomock.Any(), leakBridgeID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, dbhandler.ErrNotFound)
		m.db.EXPECT().BridgeCreate(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, b *bridge.Bridge) error {
			if b.ChannelIDs == nil || b.Type != bridge.TypeMixing || b.Tech != bridge.TechSoftmix || b.ReferenceID != mustUUID(refID) {
				t.Errorf("Wrong match. inserted: %v", b)
			}
			return nil
		})
		m.db.EXPECT().BridgeGetFromDB(gomock.Any(), leakBridgeID).Return(inserted, nil)

		res, err := call(h)
		if err != nil || res != inserted {
			t.Errorf("Wrong match. got: (%v, %v)", res, err)
		}
	})

	t.Run("insert race: the other instance inserted first", func(t *testing.T) {
		h, m := newCovHandler(t)
		gomock.InOrder(
			m.db.EXPECT().BridgeUpdateReported(gomock.Any(), leakBridgeID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, dbhandler.ErrNotFound),
			m.db.EXPECT().BridgeCreate(gomock.Any(), gomock.Any()).Return(errCov),
			m.db.EXPECT().BridgeUpdateReported(gomock.Any(), leakBridgeID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(open, nil),
		)

		res, err := call(h)
		if err != nil || res != open {
			t.Errorf("Wrong match. got: (%v, %v)", res, err)
		}
	})

	t.Run("insert failure without a row is returned", func(t *testing.T) {
		h, m := newCovHandler(t)
		gomock.InOrder(
			m.db.EXPECT().BridgeUpdateReported(gomock.Any(), leakBridgeID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, dbhandler.ErrNotFound),
			m.db.EXPECT().BridgeCreate(gomock.Any(), gomock.Any()).Return(errCov),
			m.db.EXPECT().BridgeUpdateReported(gomock.Any(), leakBridgeID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, dbhandler.ErrNotFound),
		)

		if res, err := call(h); res != nil || err == nil {
			t.Errorf("Wrong match. got: (%v, %v)", res, err)
		}
	})

	t.Run("update error other than not found", func(t *testing.T) {
		h, m := newCovHandler(t)
		m.db.EXPECT().BridgeUpdateReported(gomock.Any(), leakBridgeID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, errCov)

		if res, err := call(h); res != nil || err == nil {
			t.Errorf("Wrong match. got: (%v, %v)", res, err)
		}
	})
}

func Test_End_idempotent(t *testing.T) {
	endedAt := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	row := &bridge.Bridge{AsteriskID: leakAsteriskID, ID: leakBridgeID, ReferenceType: bridge.ReferenceTypeCall, TMDelete: &endedAt}

	tests := []struct {
		name string

		ended     bool
		endErr    error
		getErr    error
		expectEnd bool
		expectErr bool
	}{
		{name: "ended now", ended: true, expectEnd: true},
		{name: "already ended", ended: false, expectEnd: false},
		{name: "end error", endErr: errCov, expectErr: true},
		{name: "read error", ended: true, getErr: errCov, expectErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, m := newCovHandler(t)
			ctx := context.Background()

			m.db.EXPECT().BridgeEndIfOpen(ctx, leakBridgeID).Return(tt.ended, tt.endErr)
			if tt.endErr == nil {
				if tt.getErr != nil {
					m.db.EXPECT().BridgeGetFromDB(ctx, leakBridgeID).Return(nil, tt.getErr)
				} else {
					m.db.EXPECT().BridgeGetFromDB(ctx, leakBridgeID).Return(row, nil)
				}
			}

			before := destroyedCount(t, string(bridge.ReferenceTypeCall))
			res, ended, err := h.End(ctx, leakBridgeID)
			after := destroyedCount(t, string(bridge.ReferenceTypeCall))

			// the counter increases only for the call that ended the row.
			expectDelta := 0.0
			if tt.expectEnd && !tt.expectErr {
				expectDelta = 1
			}
			if after-before != expectDelta {
				t.Errorf("Wrong match. destroy counter delta expect: %v, got: %v", expectDelta, after-before)
			}
			if (err != nil) != tt.expectErr || (!tt.expectErr && ended != tt.expectEnd) {
				t.Errorf("Wrong match. got: (%v, %v, %v)", res, ended, err)
			}
			if !tt.expectErr && res != row {
				t.Errorf("Wrong match. row: %v", res)
			}
		})
	}
}

func Test_Destroy_empty_id(t *testing.T) {
	h, _ := newCovHandler(t)

	// no database call and no request: the mocks fail on any call.
	if err := h.Destroy(context.Background(), ""); err == nil {
		t.Errorf("Wrong match. expect: error, got: nil")
	}
}

func Test_Destroy_asterisk_not_found_ends_row(t *testing.T) {
	h, m := newCovHandler(t)
	ctx := context.Background()

	notFound := fmt.Errorf("could not get: %w", requesthandler.ErrNotFound)
	m.db.EXPECT().BridgeGet(gomock.Any(), leakBridgeID).Return(&bridge.Bridge{AsteriskID: leakAsteriskID, ID: leakBridgeID}, nil)
	m.req.EXPECT().AstBridgeDelete(ctx, leakAsteriskID, leakBridgeID).Return(notFound)
	m.db.EXPECT().BridgeEndIfOpen(gomock.Any(), leakBridgeID).Return(true, nil)

	// the error is still returned as before.
	if err := h.Destroy(ctx, leakBridgeID); !errors.Is(err, requesthandler.ErrNotFound) {
		t.Errorf("Wrong match. expect: not found, got: %v", err)
	}
}

func Test_Destroy_other_error_keeps_row(t *testing.T) {
	h, m := newCovHandler(t)
	ctx := context.Background()

	m.db.EXPECT().BridgeGet(gomock.Any(), leakBridgeID).Return(&bridge.Bridge{AsteriskID: leakAsteriskID, ID: leakBridgeID}, nil)
	m.req.EXPECT().AstBridgeDelete(ctx, leakAsteriskID, leakBridgeID).Return(errCov)

	if err := h.Destroy(ctx, leakBridgeID); err == nil {
		t.Errorf("Wrong match. expect: error, got: nil")
	}
}

func Test_ChannelJoin_after_Start_no_wait(t *testing.T) {
	h, m := newCovHandler(t)
	ctx := context.Background()

	// the row exists from the insert of Start, so the join finds it on the first read (no 150 ms poll).
	m.db.EXPECT().BridgeGet(gomock.Any(), leakBridgeID).Return(leakInsertedBridge(), nil).Times(1)
	m.req.EXPECT().AstBridgeAddChannel(ctx, leakAsteriskID, leakBridgeID, "ch-1", "", false, false).Return(nil)

	began := time.Now()
	if err := h.ChannelJoin(ctx, leakBridgeID, "ch-1", "", false, false); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
	if time.Since(began) > 100*time.Millisecond {
		t.Errorf("Wrong match. the join waited %v", time.Since(began))
	}
}

func mustUUID(s string) uuid.UUID {
	return uuid.FromStringOrNil(s)
}

// destroyedCount returns the current value of bridge_destroy_total for the given reference type.
func destroyedCount(t *testing.T, referenceType string) float64 {
	mfs, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		t.Fatalf("Wrong match. could not gather the metrics: %v", err)
	}
	for _, mf := range mfs {
		if !strings.HasSuffix(mf.GetName(), "bridge_destroy_total") {
			continue
		}
		for _, m := range mf.GetMetric() {
			for _, l := range m.GetLabel() {
				if l.GetName() == "reference_type" && l.GetValue() == referenceType {
					return m.GetCounter().GetValue()
				}
			}
		}
	}
	return 0
}

func Test_Start_cleanup_deletes_to_row_asterisk_id(t *testing.T) {
	// the confbridge path starts with a routing alias. when BridgeCreated was handled before the failure, the row holds
	// the real id and the cleanup must send the delete there.
	const alias = "conference"
	const realID = "00:11:22:33:44:55"

	tests := []struct {
		name string

		rowAsteriskID string
		rowErr        error
		expectDelete  string
	}{
		{name: "row has the reported id", rowAsteriskID: realID, expectDelete: realID},
		{name: "row still has the alias", rowAsteriskID: alias, expectDelete: alias},
		{name: "row has no asterisk id", rowAsteriskID: "", expectDelete: alias},
		{name: "row read fails, argument is used", rowErr: errCov, expectDelete: alias},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, m := newCovHandler(t)
			ctx := context.Background()

			inserted := leakInsertedBridge()
			inserted.AsteriskID = alias

			m.db.EXPECT().BridgeCreate(ctx, gomock.Any()).Return(nil)
			gomock.InOrder(
				m.db.EXPECT().BridgeGetFromDB(ctx, leakBridgeID).Return(inserted, nil),
				m.req.EXPECT().AstBridgeCreate(ctx, alias, leakBridgeID, leakBridgeName, leakTypes).Return(errCov),
				m.db.EXPECT().BridgeEndIfOpen(gomock.Any(), leakBridgeID).Return(true, nil),
			)
			if tt.rowErr != nil {
				m.db.EXPECT().BridgeGetFromDB(gomock.Any(), leakBridgeID).Return(nil, tt.rowErr)
			} else {
				row := leakInsertedBridge()
				row.AsteriskID = tt.rowAsteriskID
				m.db.EXPECT().BridgeGetFromDB(gomock.Any(), leakBridgeID).Return(row, nil)
			}
			m.req.EXPECT().AstBridgeDelete(gomock.Any(), tt.expectDelete, leakBridgeID).Return(nil)

			if _, err := h.Start(ctx, alias, leakBridgeID, leakBridgeName, leakTypes); err == nil {
				t.Errorf("Wrong match. expect an error")
			}
		})
	}
}

func Test_Create_passes_event_asterisk_id(t *testing.T) {
	const realID = "00:11:22:33:44:55"
	refID := "2e0b5a62-0001-11f0-8000-000000000003"
	open := &bridge.Bridge{AsteriskID: realID, ID: leakBridgeID, ChannelIDs: []string{}}

	t.Run("update", func(t *testing.T) {
		h, m := newCovHandler(t)
		m.db.EXPECT().BridgeUpdateReported(gomock.Any(), leakBridgeID, realID, bridge.TypeMixing, bridge.TechSoftmix, "stasis", "Stasis", "", "").Return(open, nil)

		res, err := h.Create(context.Background(), realID, leakBridgeID, leakBridgeName, bridge.TypeMixing, bridge.TechSoftmix, "stasis", "Stasis", "", "", bridge.ReferenceTypeCall, mustUUID(refID))
		if err != nil || res != open {
			t.Errorf("Wrong match. got: (%v, %v)", res, err)
		}
	})

	t.Run("insert race uses the event id in the second update too", func(t *testing.T) {
		h, m := newCovHandler(t)
		gomock.InOrder(
			m.db.EXPECT().BridgeUpdateReported(gomock.Any(), leakBridgeID, realID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, dbhandler.ErrNotFound),
			m.db.EXPECT().BridgeCreate(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, b *bridge.Bridge) error {
				if b.AsteriskID != realID {
					t.Errorf("Wrong match. the inserted row has asterisk id %q", b.AsteriskID)
				}
				return errCov
			}),
			m.db.EXPECT().BridgeUpdateReported(gomock.Any(), leakBridgeID, realID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(open, nil),
		)

		if res, err := h.Create(context.Background(), realID, leakBridgeID, leakBridgeName, bridge.TypeMixing, bridge.TechSoftmix, "stasis", "Stasis", "", "", bridge.ReferenceTypeCall, mustUUID(refID)); err != nil || res != open {
			t.Errorf("Wrong match. got: (%v, %v)", res, err)
		}
	})
}

func Test_Create_ended_row_deletes_with_event_asterisk_id(t *testing.T) {
	const alias = "conference"
	const realID = "00:11:22:33:44:55"
	refID := "2e0b5a62-0001-11f0-8000-000000000003"
	endedAt := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)

	// an ended row is not updated, so it may still hold the alias. the delete goes to the instance that reported the bridge.
	ended := &bridge.Bridge{AsteriskID: alias, ID: leakBridgeID, ChannelIDs: []string{}, TMDelete: &endedAt}

	h, m := newCovHandler(t)
	m.db.EXPECT().BridgeUpdateReported(gomock.Any(), leakBridgeID, realID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(ended, nil)
	m.req.EXPECT().AstBridgeDelete(gomock.Any(), realID, leakBridgeID).Return(nil)

	if _, err := h.Create(context.Background(), realID, leakBridgeID, leakBridgeName, bridge.TypeMixing, bridge.TechSoftmix, "stasis", "Stasis", "", "", bridge.ReferenceTypeCall, mustUUID(refID)); err != nil {
		t.Errorf("Wrong match. got: %v", err)
	}
}
