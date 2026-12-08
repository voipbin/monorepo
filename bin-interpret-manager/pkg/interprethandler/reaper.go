package interprethandler

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	cmcall "monorepo/bin-call-manager/models/call"
	cucustomer "monorepo/bin-customer-manager/models/customer"
	tmtranscribe "monorepo/bin-transcribe-manager/models/transcribe"
	tmspeaking "monorepo/bin-tts-manager/models/speaking"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-interpret-manager/models/interpret"
	"monorepo/bin-interpret-manager/pkg/cachehandler"
)

// unboundRetryLimit is how many unbound peer rows one reaper pass tries to bind.
const unboundRetryLimit = 100

// Run runs the reaper loop of this replica until the context is done. The loop takes over the sessions
// that a crashed replica left, expires the sessions that were never answered, renews the speech
// recognition streams and removes the orphans.
func (h *interpretHandler) Run(ctx context.Context) {
	// the reconcile and the sweep make many RPC calls: a slow one must not delay the renewal of the streams
	go h.runEvery(ctx, reapInterval*reconcileEvery, h.reconcile)
	go h.runEvery(ctx, sweepInterval, h.sweep)

	h.runEvery(ctx, reapInterval, h.reapOnce)
}

// runEvery runs the function every interval until the context is done. A run never overlaps the next one.
func (h *interpretHandler) runEvery(ctx context.Context, interval time.Duration, fn func(context.Context)) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}

		fn(ctx)
	}
}

// reapOnce does one scan of the reaper.
func (h *interpretHandler) reapOnce(ctx context.Context) {
	log := logrus.WithField("func", "reapOnce")

	now := h.now()
	cands, err := h.db.InterpretReapCandidates(ctx, now.Add(-stuckTimeout), now, now.Add(-pendingTimeout))
	if err != nil {
		log.Errorf("Could not get the candidates. err: %v", err)
		return
	}

	// sessions that were left by a replica that stopped in the middle of a start or an end
	for _, row := range cands.Stuck {
		claimed, errClaim := h.db.InterpretClaimStuck(ctx, row.ID, now.Add(-stuckTimeout))
		if errClaim != nil || !claimed {
			continue
		}
		log.Infof("Taking over the stuck interpret. interpret_id: %s, status: %s", row.ID, row.Status)

		switch row.Status {
		case interpret.StatusStarting:
			_, _ = h.endAndCleanup(ctx, row.ID, interpret.EndReasonStartFailed, "the start did not finish", false)
		default:
			go h.cleanupDetached(row.ID) //nolint:gosec,contextcheck // the detached cleanup must outlive the request context
		}
	}

	// sessions that were never answered
	for _, row := range cands.Initiating {
		_, _ = h.endAndCleanup(ctx, row.ID, interpret.EndReasonStartFailed, "the calls were not answered in time", false)
	}

	var wg sync.WaitGroup

	// peer rows that wait for their call: bind them again. It runs after the expiry, so a row that has just
	// expired is not bound.
	for _, row := range h.unboundRows(ctx, now) {
		wg.Add(1)
		go func(row *interpret.Interpret) {
			defer wg.Done()
			if errBind := h.tryBind(ctx, row); errBind != nil {
				log.Errorf("Could not bind the interpret. interpret_id: %s, err: %v", row.ID, errBind)
			}
		}(row)
	}

	// transcribe streams that are due to be renewed
	for _, row := range cands.RotateDue {
		wg.Add(1)
		go func(row *interpret.Interpret) {
			defer wg.Done()
			h.rotate(ctx, row)
		}(row)
	}
	wg.Wait()
}

// unboundRows returns the unbound peer rows that are not yet expired.
func (h *interpretHandler) unboundRows(ctx context.Context, now time.Time) []*interpret.Interpret {
	rows, err := h.db.InterpretListUnbound(ctx, unboundRetryLimit)
	if err != nil {
		logrus.WithField("func", "unboundRows").Errorf("Could not list the unbound interprets. err: %v", err)
		return nil
	}

	res := make([]*interpret.Interpret, 0, len(rows))
	for _, row := range rows {
		if row.TMCreate != nil && row.TMCreate.Before(now.Add(-pendingTimeout)) {
			continue
		}
		res = append(res, row)
	}

	return res
}

// cleanupDetached runs the cleanup in its own context.
func (h *interpretHandler) cleanupDetached(id uuid.UUID) {
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()

	if err := h.cleanup(ctx, id); err != nil {
		logrus.WithField("interpret_id", id).Errorf("Could not clean up, the reaper retries. err: %v", err)
	}
}

// rotate renews the transcribe streams of the session before the speech provider ends them: every flow that is due,
// one after the other. The new stream is started first and the old one is stopped after a short overlap (make
// before break). A flow that fails or was superseded does not stop the other flow.
func (h *interpretHandler) rotate(ctx context.Context, row *interpret.Interpret) {
	for _, f := range flowsOf(row) {
		if f.tmRotate != nil && f.tmRotate.After(h.now()) {
			// the flow is not due (the other flow of a both session is)
			continue
		}

		h.rotateFlow(ctx, row.ID, f.kind)
	}
}

// rotateFlow renews the transcribe stream of one flow of the session.
func (h *interpretHandler) rotateFlow(ctx context.Context, id uuid.UUID, kind interpret.Flow) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "rotateFlow",
		"interpret_id": id,
		"flow":         kind,
	})

	now := h.now()
	leased, err := h.db.InterpretRotateLease(ctx, id, kind, now, now.Add(rotationRetry))
	if err != nil || !leased {
		return
	}

	cur, errGet := h.db.InterpretGet(ctx, id)
	if errGet != nil || cur.Status != interpret.StatusProgressing {
		return
	}

	if errRotate := h.rotateTranscribe(ctx, cur, flowOf(cur, kind), h.now().Add(rotationAge)); errRotate != nil {
		if errors.Is(errRotate, errRotateSuperseded) {
			return
		}
		log.Errorf("Could not renew the transcribe. err: %v", errRotate)
	}
}

// errRotateSuperseded means that the session ended or another replica renewed the transcribe of the flow first.
var errRotateSuperseded = errors.New("the rotation was superseded")

// rotateTranscribe renews the transcribe of the flow if it is old enough.
func (h *interpretHandler) rotateTranscribe(ctx context.Context, row *interpret.Interpret, f flow, nextRotate time.Time) error {
	oldID, prevID, callID, lang := f.transcribeID, f.prevTranscribeID, row.CallID, f.speakerLang

	now := h.now()
	oldValue, err := h.transcribeGet(ctx, f.kind, oldID)
	age := rotationAge
	if err == nil && oldValue.SinceMilli > 0 {
		age = now.Sub(time.UnixMilli(oldValue.SinceMilli))
	} else if err != nil && !errors.Is(err, cachehandler.ErrNotFound) {
		return err
	}

	// the transcribe was already renewed
	if age < rotationAge-30*time.Second {
		return nil
	}
	if age >= rotationGiveUp {
		// the stream is older than the provider allows and cannot be renewed: end instead of staying deaf
		_, _ = h.endAndCleanup(ctx, row.ID, interpret.EndReasonFailure, "the speech recognition could not be renewed", false)
		return fmt.Errorf("the transcribe is too old to be renewed")
	}

	// a stale predecessor (its stop was lost) would collide with the new owner
	h.stopTranscribe(ctx, prevID, f.kind)

	// the owner alternates between two system customers so that the duplicate filter accepts the successor
	old, err := h.reqHandler.TranscribeV1TranscribeGet(ctx, oldID)
	if err != nil {
		return fmt.Errorf("could not get the old transcribe: %w", err)
	}
	owner := cucustomer.IDInterpretManager
	if old.CustomerID == cucustomer.IDInterpretManager {
		owner = cucustomer.IDInterpretManagerRotate
	}

	newID := h.utilHandler.UUIDCreate()

	// until the start returns, the boundary is the latest it can be: nothing of the new stream is used before it
	pending := now.Add(time.Duration(transcribeStartTimeout)*time.Millisecond + rotationOverlap)
	if errSet := h.transcribeSet(ctx, f.kind, newID, &cachehandler.TranscribeValue{
		Session: row.ID, State: cachehandler.TranscribeStateActive,
		SinceMilli: now.UnixMilli(), SwitchAtMilli: pending.UnixMilli(),
	}); errSet != nil {
		return errSet
	}

	if _, errStart := h.reqHandler.TranscribeV1TranscribeStart(ctx, newID, owner, uuid.Nil, uuid.Nil, f.transcribeReference(), callID, lang, tmtranscribe.DirectionIn, tmtranscribe.Provider(row.STTProvider), transcribeStartTimeout); errStart != nil {
		h.transcribeDelete(ctx, f.kind, newID)
		return fmt.Errorf("could not start the new transcribe: %w", errStart)
	}

	// the boundary follows the moment the new stream is live, so that no utterance falls between the streams
	switchAt := h.now().Add(rotationOverlap)
	if errSet := h.transcribeSet(ctx, f.kind, newID, &cachehandler.TranscribeValue{
		Session: row.ID, State: cachehandler.TranscribeStateActive,
		SinceMilli: now.UnixMilli(), SwitchAtMilli: switchAt.UnixMilli(),
	}); errSet != nil {
		h.stopTranscribe(ctx, newID, f.kind)
		return errSet
	}

	ok, errCommit := h.db.InterpretRotateCommit(ctx, row.ID, f.kind, f.generation, newID, oldID, nextRotate)
	if errCommit != nil || !ok {
		// the session ended or another replica won: the new stream is not needed
		h.stopTranscribe(ctx, newID, f.kind)
		if errCommit != nil {
			return errCommit
		}
		return errRotateSuperseded
	}

	// the old stream gets only the finals up to the boundary, then it is stopped
	retiring := &cachehandler.TranscribeValue{Session: row.ID, State: cachehandler.TranscribeStateRetiring, SwitchAtMilli: switchAt.UnixMilli()}
	if oldValue != nil {
		retiring.SinceMilli = oldValue.SinceMilli
	}
	if errSet := h.transcribeSet(ctx, f.kind, oldID, retiring); errSet != nil {
		logrus.Errorf("Could not mark the old transcribe as retiring. err: %v", errSet)
	}

	go func() { //nolint:gosec,contextcheck // the retirement must outlive the request context
		time.Sleep(rotationOverlap + rotationRetireDelay)

		bg, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
		defer cancel()
		h.stopTranscribe(bg, oldID, f.kind)
	}()

	return nil
}

// reconcile repairs the helper keys of the progressing sessions from the database, and ends a session
// whose calls are gone although the hangup event was lost.
func (h *interpretHandler) reconcile(ctx context.Context) {
	log := logrus.WithField("func", "reconcile")

	filters := map[interpret.Field]any{
		interpret.FieldStatus:  interpret.StatusProgressing,
		interpret.FieldDeleted: false,
	}

	token := ""
	for page := 0; page < 10; page++ {
		rows, err := h.db.InterpretList(ctx, 100, token, filters)
		if err != nil {
			log.Errorf("Could not list the progressing interprets. err: %v", err)
			return
		}

		for _, row := range rows {
			h.reconcileOne(ctx, row)
		}

		if len(rows) < 100 || rows[len(rows)-1].TMCreate == nil {
			return
		}
		token = rows[len(rows)-1].TMCreate.UTC().Format("2006-01-02T15:04:05.000000Z")
	}
}

func (h *interpretHandler) reconcileOne(ctx context.Context, row *interpret.Interpret) {
	// the own call must still be up
	c, err := h.reqHandler.CallV1CallGet(ctx, row.CallID)
	if err != nil {
		if isNotFound(err) {
			_, _ = h.endAndCleanup(ctx, row.ID, interpret.EndReasonCallHangup, "", false)
		}
		return
	}
	if c.Status == cmcall.StatusHangup || c.Status == cmcall.StatusTerminating {
		_, _ = h.endAndCleanup(ctx, row.ID, interpret.EndReasonCallHangup, "", false)
		return
	}

	// the session may have ended while the call was read, an ended session must not get its keys back
	cur, err := h.db.InterpretGet(ctx, row.ID)
	if err != nil || cur.Status != interpret.StatusProgressing {
		return
	}
	row = cur // the transcribe may have been rotated since the list was read

	// the keys are helpers. A flushed cache is rebuilt from the row (the call column).
	ok, errAcquire := h.cache.CallSessionAcquire(ctx, row.CallID, row.ID)
	if errAcquire == nil && !ok {
		// another session holds the key of the call. It is not taken over here.
		logrus.WithFields(logrus.Fields{
			"func":         "reconcileOne",
			"interpret_id": row.ID,
			"call_id":      row.CallID,
		}).Warn("The call key is held by another session.")
	}
	h.reconcileFlowKeys(ctx, row)
	_ = h.confbridgeSetAdd(ctx, row)

	flows := flowsOf(row)
	for _, f := range flows {
		if f.transcribeID != uuid.Nil {
			if _, err := h.transcribeGet(ctx, f.kind, f.transcribeID); errors.Is(err, cachehandler.ErrNotFound) {
				_ = h.transcribeSet(ctx, f.kind, f.transcribeID, &cachehandler.TranscribeValue{
					Session: row.ID, State: cachehandler.TranscribeStateActive, SinceMilli: h.now().UnixMilli(),
				})
			}
		}
	}

	// the end may have released the keys after the check above: what was restored is taken back
	if after, errAfter := h.db.InterpretGet(ctx, row.ID); errAfter == nil && after.Status != interpret.StatusProgressing {
		h.release(ctx, row)
		for _, f := range flows {
			if f.transcribeID != uuid.Nil {
				h.transcribeDelete(ctx, f.kind, f.transcribeID)
			}
		}
	}
}

// reconcileFlowKeys takes the flow keys of the row again after a flushed cache, like the call key: a key that
// another live session holds is a warning, a cache error is logged and the next pass tries again.
func (h *interpretHandler) reconcileFlowKeys(ctx context.Context, row *interpret.Interpret) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "reconcileFlowKeys",
		"interpret_id": row.ID,
	})

	for _, k := range flowKeysOf(row) {
		ok, err := h.cache.FlowSessionAcquire(ctx, k.speaker, k.listener, row.ID)
		if err != nil {
			log.Errorf("Could not take the voice flow key again. err: %v", err)
			continue
		}
		if !ok {
			log.Warnf("The voice flow key is held by another session. speaker_call_id: %s, listener_call_id: %s", k.speaker, k.listener)
		}
	}
}

// sweep removes the internal transcribes and speakings that belong to no live session. It runs on one
// replica at a time.
func (h *interpretHandler) sweep(ctx context.Context) {
	log := logrus.WithField("func", "sweep")

	ok, err := h.cache.SweepLockAcquire(ctx, sweepInterval-reapInterval)
	if err != nil || !ok {
		return
	}

	liveTranscribes := map[uuid.UUID]bool{}
	liveSpeakings := map[uuid.UUID]bool{}
	for _, status := range []interpret.Status{interpret.StatusStarting, interpret.StatusProgressing, interpret.StatusEnding} {
		rows, errList := h.db.InterpretList(ctx, 1000, "", map[interpret.Field]any{interpret.FieldStatus: status})
		if errList != nil {
			log.Errorf("Could not list the interprets. err: %v", errList)
			return
		}
		for _, row := range rows {
			liveTranscribes[row.TranscribeID] = true
			liveTranscribes[row.PrevTranscribeID] = true
			liveSpeakings[row.SpeakingID] = true
			liveTranscribes[row.InTranscribeID] = true
			liveTranscribes[row.InPrevTranscribeID] = true
			liveSpeakings[row.InSpeakingID] = true
		}
	}

	limit := h.now().Add(-sweepOrphanAge)
	for _, owner := range []uuid.UUID{cucustomer.IDInterpretManager, cucustomer.IDInterpretManagerRotate} {
		transcribes, errList := h.reqHandler.TranscribeV1TranscribeList(ctx, "", 100, map[tmtranscribe.Field]any{
			tmtranscribe.FieldCustomerID: owner,
			tmtranscribe.FieldStatus:     tmtranscribe.StatusProgressing,
			tmtranscribe.FieldDeleted:    false,
		})
		if errList != nil {
			log.Errorf("Could not list the transcribes. err: %v", errList)
			continue
		}
		for _, t := range transcribes {
			if liveTranscribes[t.ID] || t.TMCreate == nil || t.TMCreate.After(limit) {
				continue
			}
			log.Infof("Removing the orphan transcribe. transcribe_id: %s", t.ID)
			h.stopTranscribe(ctx, t.ID, "")
		}
	}

	speakings, err := h.reqHandler.TTSV1SpeakingGets(ctx, "", 100, map[tmspeaking.Field]any{
		tmspeaking.FieldCustomerID: cucustomer.IDInterpretManager,
		tmspeaking.FieldDeleted:    false,
	})
	if err != nil {
		log.Errorf("Could not list the speakings. err: %v", err)
		return
	}
	for _, s := range speakings {
		if liveSpeakings[s.ID] || s.TMCreate == nil || s.TMCreate.After(limit) {
			continue
		}
		log.Infof("Removing the orphan speaking. speaking_id: %s", s.ID)
		if s.PodID != "" {
			_, _ = h.reqHandler.TTSV1SpeakingStop(ctx, s.PodID, s.ID)
		}
		_, _ = h.reqHandler.TTSV1SpeakingDelete(ctx, s.ID)
	}
}
