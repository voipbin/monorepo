package aicallhandler

import (
	"context"
	stderrors "errors"
	"time"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-ai-manager/models/aicall"
	cerrors "monorepo/bin-common-handler/models/errors"
	fmactiveflow "monorepo/bin-flow-manager/models/activeflow"
)

// autoAuditTriggerDelay is the publish delay (ms) for the auto-audit request. A non-zero
// delay selects the fire-and-forget async publish path and lets trailing state settle.
const autoAuditTriggerDelay = 1000

// terminateClaimReleaseTimeout bounds the release of the termination claim on a failed termination.
const terminateClaimReleaseTimeout = 3 * time.Second

// deleteTerminateWait is how long a delete waits for the termination of the aicall. The client
// waits 3 seconds for the whole delete request.
const deleteTerminateWait = 2 * time.Second

// ProcessStart starts a aicall process
func (h *aicallHandler) ProcessStart(ctx context.Context, ac *aicall.AIcall) (*aicall.AIcall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":      "ProcessStart",
		"aicall_id": ac.ID,
	})
	log.WithField("aicall_id", ac.ID).Debug("Starting aicall process")

	// update status
	res, err := h.UpdateStatus(ctx, ac.ID, aicall.StatusProgressing)
	if err != nil {
		log.Errorf("Could not update the status to start. err: %v", err)
		return nil, err
	}

	return res, nil
}

// terminateClaimLease is how long a termination claim is held while the winner runs the steps.
// It is longer than the sum of the RPC timeouts of the steps; a winner that dies releases the
// claim by lease expiry.
const terminateClaimLease = 5 * time.Minute

// terminateClaimKeep is how long the claim is kept after a successful termination, so that late
// triggers of other paths (hangup, pipecatcall_terminated, delayed timer) cannot repeat the effects.
const terminateClaimKeep = time.Hour

// ProcessTerminate terminates the aicall: it stops the service, terminates the pipecatcall and the
// confbridge, records terminated and enqueues the auto-audit.
//
// Several paths end here and their order is not guaranteed (REST and service stop, caller hangup,
// confbridge leaved, pipecatcall_terminated, the delayed duration request). A per-aicall claim makes
// the effects happen once: the path that takes the claim runs the steps, the others return the
// aicall as it is.
func (h *aicallHandler) ProcessTerminate(ctx context.Context, id uuid.UUID) (*aicall.AIcall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":      "ProcessTerminate",
		"aicall_id": id,
	})
	log.Debugf("Terminating the aicall. aicall_id: %s", id)

	// get aicall
	tmp, err := h.Get(ctx, id)
	if err != nil {
		return nil, errors.Wrapf(err, "could not get the aicall correctly")
	}

	if tmp.Status == aicall.StatusTerminated {
		log.Debugf("Aicall is already terminated. aicall_id: %s", id)
		return tmp, nil
	}

	return h.terminateWithClaim(ctx, tmp, h.isDedicatedActiveflow)
}

// terminateWithClaim runs the termination steps if this caller gets the termination claim, and
// returns the aicall as it is otherwise. dedicated is asked only by the owner of the claim.
func (h *aicallHandler) terminateWithClaim(ctx context.Context, tmp *aicall.AIcall, dedicated func(context.Context, *aicall.AIcall) bool) (*aicall.AIcall, error) {
	id := tmp.ID

	token, claimed := h.terminateClaimAcquire(ctx, id)
	if !claimed {
		logrus.WithFields(logrus.Fields{
			"func":      "terminateWithClaim",
			"aicall_id": id,
		}).Infof("Another path is terminating the aicall. Nothing to do. aicall_id: %s", id)
		return tmp, nil
	}

	res, err := h.processTerminate(ctx, tmp, dedicated(ctx, tmp))
	if err != nil {
		// give the claim back so that a retry can run the steps
		h.terminateClaimRelease(token, id) //nolint:contextcheck // the release is detached from ctx on purpose
		return nil, err
	}

	h.terminateClaimKeepAfterDone(token, id) //nolint:contextcheck // detached on purpose
	return res, nil
}

// terminateBeforeDelete terminates an aicall with a dedicated activeflow before it is deleted.
// It never fails the delete. The termination runs on its own goroutine because its requests can
// take longer than the delete request may: after deleteTerminateWait the delete goes on and the
// termination finishes behind it.
func (h *aicallHandler) terminateBeforeDelete(ctx context.Context, id uuid.UUID) {
	wait := h.deleteTerminateWait
	if wait <= 0 {
		wait = deleteTerminateWait
	}

	done := make(chan struct{})
	tctx := context.WithoutCancel(ctx)
	go func() {
		defer close(done)
		h.terminateDedicated(tctx, id)
	}()

	select {
	case <-done:
	case <-time.After(wait):
		logrus.WithFields(logrus.Fields{
			"func":      "terminateBeforeDelete",
			"aicall_id": id,
		}).Warnf("The termination is still running. Deleting the aicall anyway. aicall_id: %s", id)
	}
}

// terminateDedicated terminates the aicall if it is not terminated and its activeflow is
// dedicated to it. Any other aicall is left as it is: a session that a flow started keeps running
// when it is deleted.
func (h *aicallHandler) terminateDedicated(ctx context.Context, id uuid.UUID) {
	log := logrus.WithFields(logrus.Fields{
		"func":      "terminateDedicated",
		"aicall_id": id,
	})

	tmp, err := h.Get(ctx, id)
	if err != nil {
		log.Errorf("Could not get the aicall. Deleting it without termination. err: %v", err)
		return
	}

	if tmp.Status == aicall.StatusTerminated || !h.isDedicatedActiveflow(ctx, tmp) {
		return
	}

	known := func(context.Context, *aicall.AIcall) bool { return true }
	if _, errTerminate := h.terminateWithClaim(ctx, tmp, known); errTerminate != nil {
		log.Errorf("Could not terminate the aicall. Deleting it anyway. err: %v", errTerminate)
	}
}

// isDedicatedActiveflow reports whether the aicall's activeflow exists only for this aicall: the
// API creates such an activeflow, without a flow, to hold the variables of the session. A flow
// started through the API has the reference type api too, but it always has a flow id.
//
// A failed lookup reports false, so that a customer's flow is never stopped by mistake.
func (h *aicallHandler) isDedicatedActiveflow(ctx context.Context, c *aicall.AIcall) bool {
	if c.ActiveflowID == uuid.Nil {
		return false
	}

	// only flows create these
	if c.ReferenceType == aicall.ReferenceTypeTask || c.ReferenceType == aicall.ReferenceTypeConversation {
		return false
	}

	af, err := h.reqHandler.FlowV1ActiveflowGet(ctx, c.ActiveflowID)
	if err != nil {
		logrus.WithFields(logrus.Fields{
			"func":      "isDedicatedActiveflow",
			"aicall_id": c.ID,
		}).Warnf("Could not get the activeflow. Treating it as not dedicated. activeflow_id: %s, err: %v", c.ActiveflowID, err)
		return false
	}

	return af.ReferenceType == fmactiveflow.ReferenceTypeAPI && af.FlowID == uuid.Nil
}

// isEndedConversationActiveflow reports whether the activeflow of a conversation aicall has ended,
// so there is nothing to move on: flow-manager does not make a conversation wait when nothing
// follows its ai_talk. A failed lookup reports false.
func (h *aicallHandler) isEndedConversationActiveflow(ctx context.Context, c *aicall.AIcall) bool {
	if c.ReferenceType != aicall.ReferenceTypeConversation {
		return false
	}

	af, err := h.reqHandler.FlowV1ActiveflowGet(ctx, c.ActiveflowID)
	if err != nil {
		logrus.WithFields(logrus.Fields{
			"func":      "isEndedConversationActiveflow",
			"aicall_id": c.ID,
		}).Warnf("Could not get the activeflow. Treating it as not ended. activeflow_id: %s, err: %v", c.ActiveflowID, err)
		return false
	}

	return af.Status == fmactiveflow.StatusEnded
}

// stopDedicatedActiveflow ends the dedicated activeflow of a terminated aicall. A failure is only
// logged.
func (h *aicallHandler) stopDedicatedActiveflow(ctx context.Context, c *aicall.AIcall) {
	if _, err := h.reqHandler.FlowV1ActiveflowStop(ctx, c.ActiveflowID); err != nil {
		logrus.WithFields(logrus.Fields{
			"func":      "stopDedicatedActiveflow",
			"aicall_id": c.ID,
		}).Errorf("Could not stop the activeflow of the aicall. activeflow_id: %s, err: %v", c.ActiveflowID, err)
	}
}

// terminateClaimAcquire takes the termination claim. It returns the owner token and whether this
// caller owns the claim. Without a cache or when the cache fails the claim is skipped and the caller
// proceeds: the termination must still happen, as it did before the claim existed.
func (h *aicallHandler) terminateClaimAcquire(ctx context.Context, id uuid.UUID) (string, bool) {
	if h.cache == nil {
		return "", true
	}

	token := h.utilHandler.UUIDCreate().String()
	ok, err := h.cache.TerminateClaimAcquire(ctx, id, token, terminateClaimLease)
	if err != nil {
		logrus.WithField("aicall_id", id).Warnf("Could not take the termination claim. Proceeding without it. err: %v", err)
		return "", true
	}

	return token, ok
}

// terminateClaimRelease gives the claim back. The context is detached because the caller's context
// may be the reason the termination failed.
func (h *aicallHandler) terminateClaimRelease(token string, id uuid.UUID) {
	if h.cache == nil || token == "" {
		return
	}

	rctx, cancel := context.WithTimeout(context.Background(), terminateClaimReleaseTimeout)
	defer cancel()
	if err := h.cache.TerminateClaimRelease(rctx, id, token); err != nil {
		logrus.WithField("aicall_id", id).Warnf("Could not release the termination claim. err: %v", err)
	}
}

// terminateClaimKeepAfterDone extends the claim after a successful termination. A failure is only
// logged: the terminated status still stops a later path.
func (h *aicallHandler) terminateClaimKeepAfterDone(token string, id uuid.UUID) {
	if h.cache == nil || token == "" {
		return
	}

	// detached like the release: a cancelled caller context must not shorten the kept claim
	ectx, cancel := context.WithTimeout(context.Background(), terminateClaimReleaseTimeout)
	defer cancel()
	if err := h.cache.TerminateClaimExtend(ectx, id, token, terminateClaimKeep); err != nil {
		logrus.WithField("aicall_id", id).Warnf("Could not extend the termination claim. err: %v", err)
	}
}

// processTerminate runs the termination steps. The caller holds the termination claim.
//
// dedicated tells that the activeflow exists only for this aicall: no flow waits for the aicall,
// so the activeflow is stopped instead of being moved on.
func (h *aicallHandler) processTerminate(ctx context.Context, tmp *aicall.AIcall, dedicated bool) (*aicall.AIcall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":      "processTerminate",
		"aicall_id": tmp.ID,
	})
	id := tmp.ID

	// Release any listening state this AIcall holds. The agent closed the panel,
	// the session idled out, or the turn cap tripped -- either way the live call
	// may still be running, and an owned STT session must not be left behind
	// with its handle about to be forgotten.
	//
	// This is the AIcall-is-ending path reusing the same helper; it is not a
	// call TO ProcessTerminate from stopListening, which would be a loop.
	if listenTerminateNeedsStop(tmp) {
		h.stopListening(ctx, tmp)
	}

	if !dedicated && !h.isEndedConversationActiveflow(ctx, tmp) {
		// stop the aicall service
		log.Debugf("Stopping activeflow service. activeflow_id: %s", tmp.ActiveflowID)
		if errStop := h.reqHandler.FlowV1ActiveflowServiceStop(ctx, tmp.ActiveflowID, tmp.ID, 0); errStop != nil {
			log.Infof("Could not stop the service. But stopping the aicall anyways. err: %v", errStop)
		}

		if tmp.ReferenceType != aicall.ReferenceTypeCall {
			// trigger the activeflow execution to continue the flow
			log.WithField("aicall_id", tmp.ID).Debugf("The aicall is not a call reference type. Executing the activeflow again. activeflow_id: %s", tmp.ActiveflowID)
			if errExecute := h.reqHandler.FlowV1ActiveflowContinue(ctx, tmp.ActiveflowID, tmp.ID); errExecute != nil {
				log.Infof("Could not execute the activeflow after stopping the service. err: %v", errExecute)
			}
		}
	}

	if tmp.PipecatcallID != uuid.Nil {
		// terminate the pipecatcall
		log.Debugf("Getting pipecatcall. pipecatcall_id: %s", tmp.PipecatcallID)
		pc, err := h.reqHandler.PipecatV1PipecatcallGet(ctx, tmp.PipecatcallID)
		if err != nil {
			var ve *cerrors.VoipbinError
			if stderrors.As(err, &ve) && ve.Status == cerrors.StatusNotFound {
				// pipecat call already gone (e.g. stale aicall); treat as already terminated
				log.Debugf("Pipecatcall not found, treating as already terminated. pipecatcall_id: %s", tmp.PipecatcallID)
			} else {
				return nil, errors.Wrap(err, "could not get the pipecatcall correctly")
			}
		} else {
			log.Debugf("Got pipecatcall. Sending terminate RPC. pipecatcall_id: %s, host_id: %s", pc.ID, pc.HostID)
			tmpPC, err := h.reqHandler.PipecatV1PipecatcallTerminate(ctx, pc.HostID, pc.ID)
			if err != nil {
				var ve *cerrors.VoipbinError
				if stderrors.As(err, &ve) && ve.Status == cerrors.StatusNotFound {
					// pipecatcall already gone by the time the terminate RPC arrived; benign
					log.Debugf("Pipecatcall already gone during terminate RPC. pipecatcall_id: %s", pc.ID)
				} else {
					log.Errorf("Could not terminate the pipecatcall. err: %v", err)
				}
			} else {
				log.Debugf("Pipecatcall terminate RPC completed. pipecatcall_id: %s", tmpPC.ID)
			}
		}
	}

	if tmp.ConfbridgeID != uuid.Nil {
		// terminate the confbridge
		cb, err := h.reqHandler.CallV1ConfbridgeTerminate(ctx, tmp.ConfbridgeID)
		if err != nil {
			// we could not terminate the confbridge, but we don't return the error here.
			// just log and continue
			log.Errorf("Could not terminate the confbridge. err: %v", err)
		} else {
			log.WithField("confbridge", cb).Debugf("Terminated the confbridge. confbridge_id: %s", cb.ID)
		}
	}

	res, err := h.UpdateStatus(ctx, id, aicall.StatusTerminated)
	if err != nil {
		return nil, errors.Wrap(err, "could not terminate the aicall")
	}

	// stopped only now: a session that is not saved as terminated must keep a running activeflow
	if dedicated {
		h.stopDedicatedActiveflow(ctx, tmp)
	}

	// Best-effort: if auto-audit was enabled at call creation, fire-and-forget an audit
	// request through the queue. Any failure here must never affect call termination.
	if enabled, _ := res.Metadata[aicall.MetaKeyAutoAuditEnabled].(bool); enabled {
		if errAudit := h.reqHandler.AIV1AIAuditCreateWithDelay(ctx, res.CustomerID, res.ID, "", autoAuditTriggerDelay); errAudit != nil {
			log.Errorf("Could not enqueue the auto aicall audit. Continuing anyway. aicall_id: %s, err: %v", res.ID, errAudit)
		}
	}

	return res, nil
}
