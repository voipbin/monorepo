package diagnosishandler

import (
	"context"
	"time"

	"github.com/gofrs/uuid"

	cmcall "monorepo/bin-call-manager/models/call"
	cmrtpstat "monorepo/bin-call-manager/models/rtpstat"
	commonaddress "monorepo/bin-common-handler/models/address"
	fmaction "monorepo/bin-flow-manager/models/action"
	tmsipmessage "monorepo/bin-timeline-manager/models/sipmessage"

	"monorepo/bin-route-manager/models/diagnosis"
)

const (
	realCallPrompt          = "This is a VoIPBin provider test call. Speak and you will hear your voice. Then press any one key on your keypad."
	maxConsecutiveCallError = 5
)

// realCallActions are the actions of the temporary flow: a short prompt, one key press, the echo and the hangup.
func realCallActions() []fmaction.Action {
	return []fmaction.Action{
		{Type: fmaction.TypeTalk, Option: map[string]any{"text": realCallPrompt, "language": "en-US"}},
		{Type: fmaction.TypeDigitsReceive, Option: map[string]any{"length": 1, "duration": 10000}},
		{Type: fmaction.TypeEcho, Option: map[string]any{"duration": 20000}},
		{Type: fmaction.TypeHangup, Option: map[string]any{}},
	}
}

// callWatch is what the watcher learned about the real call.
type callWatch struct {
	read         bool // the call was read at least once
	answered     bool
	answeredAt   time.Time
	ringMs       int
	ended        bool
	hangupReason string
	digits       string
	stats        *cmrtpstat.Stats // the last good snapshot
}

// stepsRealCall places the real call and judges connect, dtmf and media.
func (r *run) stepsRealCall(ctx context.Context) {
	h := r.h

	idx := r.begin(ctx, diagnosis.StepRealCallConnect, diagnosis.ScenarioRealCall, nil)

	created := h.now()
	pc, err := h.providerCallHandler.Create(
		ctx,
		r.d.CustomerID,
		r.p.ID,
		uuid.Nil,
		realCallActions(),
		&commonaddress.Address{Type: commonaddress.TypeTel, Target: r.d.Source},
		[]commonaddress.Address{{Type: commonaddress.TypeTel, Target: r.d.Destination}},
		string(cmcall.AnonymousOptionNo),
		map[string]any{cmcall.MetadataKeyProviderDiagnosis: true},
	)
	if pc != nil {
		r.tempFlowID = pc.FlowID // whatever the answer is, the temporary flow goes at the end
		if len(pc.CallIDs) > 0 {
			// the call went out: the id is kept for the pcap of the step, also when the run is stopped from here on
			// (end keeps the evidence of the running step, and the final save of a stopped run does not use ctx)
			r.d.Steps[idx].Evidence = map[string]any{diagnosis.EvCallID: pc.CallIDs[0].String()}
			r.save(context.WithoutCancel(ctx))
		}
	}
	if err != nil || pc == nil || len(pc.CallIDs) == 0 {
		// No refund here: a failure after the call request was sent (a timeout, or the audit record that could
		// not be stored) does not prove that no call went out, and the hourly limit must hold.
		r.log().Errorf("Could not create the real call. err: %v", err)
		if pc != nil {
			// the calls went out but the audit record failed: the 60 and 90 second watch can not run without a call
			// to read, so the calls go down at once
			for _, id := range pc.CallIDs {
				if _, errHangup := r.h.reqHandler.CallV1CallHangup(context.WithoutCancel(ctx), id); errHangup != nil {
					r.log().Errorf("Could not hang up the call of the failed create. err: %v", errHangup)
				}
			}
		}
		r.deleteTempFlow(ctx)

		r.end(ctx, idx, skippedBy(hintCheckUnavailable, ""))
		r.record(ctx, diagnosis.StepRealCallDTMF, diagnosis.ScenarioRealCall, skippedBy(hintCheckUnavailable, ""))
		r.record(ctx, diagnosis.StepRealCallMedia, diagnosis.ScenarioRealCall, skippedBy(hintCheckUnavailable, ""))
		return
	}
	callID := pc.CallIDs[0]

	w := r.watchCall(ctx, callID, created)
	if ctx.Err() != nil {
		return // stopping: the cleanup hangs up and settles the report
	}

	rtcp := r.callQuality(ctx, callID, created)
	r.hangupLiveCall(ctx) // a call that did not end in time goes down before its flow is deleted
	r.deleteTempFlow(ctx)

	r.end(ctx, idx, ruleRealConnect(w.answered, w.hangupReason, w.ringMs, !w.read))
	r.record(ctx, diagnosis.StepRealCallDTMF, diagnosis.ScenarioRealCall, ruleRealDTMF(w.answered, w.digits))
	r.record(ctx, diagnosis.StepRealCallMedia, diagnosis.ScenarioRealCall, ruleRealMedia(w.answered, w.stats, rtcp, r.p.Codecs))
}

// watchCall polls the call until it ends. It hangs up 60s after the answer and in any case 90s after the creation.
func (r *run) watchCall(ctx context.Context, callID uuid.UUID, created time.Time) callWatch {
	h := r.h
	log := r.log()

	var w callWatch
	r.liveCallID = callID

	hangupRequested := false
	var hangupRequestedAt time.Time
	errCount := 0

	for {
		now := h.now()

		c, err := h.reqHandler.CallV1CallGet(ctx, callID)
		switch {
		case err != nil:
			if ctx.Err() != nil {
				return w
			}
			errCount++
			log.Errorf("Could not read the call. err: %v", err)
			if errCount >= maxConsecutiveCallError {
				return w
			}
		default:
			errCount = 0
			w.read = true

			if c.TMProgressing != nil && !w.answered {
				w.answered = true
				w.answeredAt = now
				if c.TMCreate != nil {
					w.ringMs = int(c.TMProgressing.Sub(*c.TMCreate).Milliseconds())
				}
			}

			if w.answered && now.Sub(w.answeredAt) >= h.t.statsAfterAnswer {
				r.pollMedia(ctx, callID, &w)
			}

			if c.Status == cmcall.StatusHangup {
				r.pollMediaIfShort(ctx, callID, &w, now)
				w.ended = true
				w.hangupReason = string(c.HangupReason)
				r.liveCallID = uuid.Nil
				return w
			}
		}

		if !hangupRequested &&
			((w.answered && now.Sub(w.answeredAt) >= h.t.hangupAfterAnswer) || now.Sub(created) >= h.t.hangupAfterCreate) {
			if _, errHangup := h.reqHandler.CallV1CallHangup(ctx, callID); errHangup != nil {
				log.Errorf("Could not hang up the call. err: %v", errHangup)
			}
			hangupRequested = true
			hangupRequestedAt = now
		}
		if hangupRequested && now.Sub(hangupRequestedAt) >= h.t.hangupWait {
			return w
		}

		if !sleep(ctx, h.t.callPoll) {
			return w
		}
	}
}

// pollMedia reads the RTP counters and the digits. A failed read keeps the last good value.
// pollMediaIfShort reads the media of a call that ended before the regular read: the last read is the only one.
func (r *run) pollMediaIfShort(ctx context.Context, callID uuid.UUID, w *callWatch, now time.Time) {
	if w.answered && now.Sub(w.answeredAt) < r.h.t.statsAfterAnswer {
		r.pollMedia(ctx, callID, w)
	}
}

func (r *run) pollMedia(ctx context.Context, callID uuid.UUID, w *callWatch) {
	if st, err := r.h.reqHandler.CallV1CallRTPStats(ctx, callID); err == nil && st != nil && st.Available {
		w.stats = st
	}
	if digits, err := r.h.reqHandler.CallV1CallGetDigits(ctx, callID); err == nil && digits != "" {
		w.digits = digits
	}
}

// callQuality reads the RTCP quality of the call from the timeline. It is best effort: any failure is ignored.
func (r *run) callQuality(ctx context.Context, callID uuid.UUID, created time.Time) *tmsipmessage.RTCPStats {
	if ctx.Err() != nil {
		return nil
	}

	from := created.Add(-time.Minute).UTC().Format(time.RFC3339)
	to := r.h.now().Add(time.Minute).UTC().Format(time.RFC3339)

	res, err := r.h.reqHandler.TimelineV1SIPAnalysisGet(ctx, callID, "", from, to)
	if err != nil || res == nil {
		return nil
	}

	return res.RTCPStats
}

// hangupLiveCall hangs up a real call that may be up. It is the cleanup of a stopped runner.
func (r *run) hangupLiveCall(ctx context.Context) {
	if r.liveCallID == uuid.Nil {
		return
	}

	if _, err := r.h.reqHandler.CallV1CallHangup(ctx, r.liveCallID); err != nil {
		r.log().Errorf("Could not hang up the call at the cleanup. err: %v", err)
		return // the id stays, so a later cleanup can try again
	}
	r.liveCallID = uuid.Nil
}

// deleteTempFlow deletes the temporary flow of the real call. A failure is only logged.
func (r *run) deleteTempFlow(ctx context.Context) {
	if r.tempFlowID == uuid.Nil {
		return
	}

	// a fresh context: the run context may be done while the flow still has to go
	dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), r.h.t.cleanup)
	defer cancel()

	if _, err := r.h.reqHandler.FlowV1FlowDelete(dctx, r.tempFlowID); err != nil {
		r.log().Errorf("Could not delete the temporary flow. flow_id: %s, err: %v", r.tempFlowID, err)
	}
	r.tempFlowID = uuid.Nil
}
