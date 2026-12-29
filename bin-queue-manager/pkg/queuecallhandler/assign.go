package queuecallhandler

import (
	"context"
	stderrors "errors"
	"math/rand"
	"slices"
	"time"

	amagent "monorepo/bin-agent-manager/models/agent"
	cmconfbridge "monorepo/bin-call-manager/models/confbridge"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-queue-manager/models/queue"
	"monorepo/bin-queue-manager/models/queuecall"
)

var (
	// errAgentNotReservable means another queuecall has the agent.
	errAgentNotReservable = stderrors.New("the agent is not reservable")

	// errAssignInProgress means another dial for the queuecall is being made.
	errAssignInProgress = stderrors.New("an assignment of the queuecall is in progress")
)

// waitExpired returns true if the queuecall waited longer than its wait timeout.
func (h *queuecallHandler) waitExpired(qc *queuecall.Queuecall) bool {
	if qc.TimeoutWait <= 0 || qc.TMCreate == nil {
		return false
	}

	deadline := qc.TMCreate.Add(time.Duration(qc.TimeoutWait) * time.Millisecond)

	return !h.utilHandler.TimeNow().Before(deadline)
}

// assignable returns true if an agent can be dialed for the waiting queuecall. A queuecall which can not be
// served anymore (wait timeout passed, confbridge gone) is ended.
func (h *queuecallHandler) assignable(ctx context.Context, qc *queuecall.Queuecall) bool {
	log := logrus.WithFields(logrus.Fields{
		"func":         "assignable",
		"queuecall_id": qc.ID,
	})

	if qc.Status != queuecall.StatusWaiting {
		return false
	}

	if h.waitExpired(qc) {
		log.Infof("The wait timeout has passed.")
		if _, err := h.end(ctx, qc); err != nil {
			log.Errorf("Could not end the queuecall. err: %v", err)
		}
		return false
	}

	cb, err := h.reqHandler.CallV1ConfbridgeGet(ctx, qc.ConfbridgeID)
	if err != nil {
		log.Errorf("Could not get the confbridge. err: %v", err)
		return false
	}

	if cb.Status != cmconfbridge.StatusProgressing || cb.TMDelete != nil {
		log.Infof("The confbridge is not usable anymore. confbridge_id: %s, status: %s", cb.ID, cb.Status)
		if _, errEnd := h.end(ctx, qc); errEnd != nil {
			log.Errorf("Could not end the queuecall. err: %v", errEnd)
		}
		return false
	}

	return true
}

// assign dials an available agent for the waiting queuecall. It returns true if a dial was made.
func (h *queuecallHandler) assign(ctx context.Context, id uuid.UUID) bool {
	log := logrus.WithFields(logrus.Fields{
		"func":         "assign",
		"queuecall_id": id,
	})

	qc, err := h.Get(ctx, id)
	if err != nil {
		log.Errorf("Could not get the queuecall. err: %v", err)
		return false
	}

	if qc.Status != queuecall.StatusWaiting {
		return false
	}

	// the wait timeout is applied even if no agent is available.
	if h.waitExpired(qc) {
		if _, errEnd := h.end(ctx, qc); errEnd != nil {
			log.Errorf("Could not end the queuecall. err: %v", errEnd)
		}
		return false
	}

	agents, err := h.queueHandler.GetAgents(ctx, qc.QueueID, amagent.StatusAvailable)
	if err != nil {
		log.Errorf("Could not get available agents. err: %v", err)
		return false
	}
	if len(agents) == 0 {
		return false
	}

	if !h.assignable(ctx, qc) {
		return false
	}

	for _, agentID := range h.orderAgents(ctx, qc, agents) {
		_, errExec := h.Execute(ctx, qc.ID, agentID)
		if stderrors.Is(errExec, errAgentNotReservable) {
			continue
		}
		if errExec != nil {
			// a failed dial may still ring. the next trigger tries the next agent.
			log.Debugf("Could not execute the match. agent_id: %s, err: %v", agentID, errExec)
			return false
		}
		return true
	}

	return false
}

// orderAgents drops the agents in cooldown, and orders the agents not rung for this queuecall yet first,
// then the others by the oldest ring.
func (h *queuecallHandler) orderAgents(ctx context.Context, qc *queuecall.Queuecall, agents []amagent.Agent) []uuid.UUID {
	tried := h.triedAgents(ctx, qc.ID)

	fresh := []uuid.UUID{}
	again := []uuid.UUID{}
	for _, a := range agents {
		if h.storeGet(ctx, keyCooldown(a.ID)) != "" {
			continue
		}
		if _, ok := tried[a.ID.String()]; ok {
			again = append(again, a.ID)
			continue
		}
		fresh = append(fresh, a.ID)
	}

	if len(fresh) > 1 {
		if q, err := h.queueHandler.Get(ctx, qc.QueueID); err == nil && q.RoutingMethod == queue.RoutingMethodRandom {
			rand.Shuffle(len(fresh), func(i, j int) { fresh[i], fresh[j] = fresh[j], fresh[i] }) //nolint:gosec // G404: load spreading, not a security decision
		}
	}

	slices.SortStableFunc(again, func(a, b uuid.UUID) int {
		return int(tried[a.String()] - tried[b.String()])
	})

	return append(fresh, again...)
}
