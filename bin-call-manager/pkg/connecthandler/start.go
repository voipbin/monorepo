package connecthandler

import (
	"context"

	fmaction "monorepo/bin-flow-manager/models/action"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-call-manager/models/connectwait"
)

func (h *connectHandler) Start(ctx context.Context, masterCallID, flowID uuid.UUID, callIDs, groupcallIDs []uuid.UUID, joinTimeout int) {
	log := logrus.WithFields(logrus.Fields{
		"func":           "Start",
		"master_call_id": masterCallID,
		"flow_id":        flowID,
	})

	customerID, confbridgeID, err := h.getFlowTarget(ctx, flowID)
	if err != nil {
		log.Errorf("Could not get the confbridge of the connect. The wait ends with the dial timeout. err: %v", err)
		return
	}

	master, err := h.db.CallGetFromDB(ctx, masterCallID)
	if err != nil {
		log.Errorf("Could not get the master call. The wait ends with the dial timeout. err: %v", err)
		return
	}

	if errSet := h.cache.ConnectWaitSet(ctx, &connectwait.Wait{
		CustomerID:     customerID,
		FlowID:         flowID,
		MasterCallID:   masterCallID,
		MasterActionID: master.Action.ID,
		ConfbridgeID:   confbridgeID,
		CallIDs:        callIDs,
		GroupcallIDs:   groupcallIDs,
	}); errSet != nil {
		log.Errorf("Could not record the connect. The wait ends with the dial timeout. err: %v", errSet)
		return
	}

	// only after the record: a longer wait without the judgement would keep the caller for nothing.
	if joinTimeout > 0 {
		if errSet := h.cache.ConnectJoinTimeoutSet(ctx, confbridgeID, masterCallID, joinTimeout); errSet != nil {
			log.Errorf("Could not store the join timeout. The wait ends with the dial timeout. err: %v", errSet)
		}
	}

	// a leg which ended before the record was written has not been judged yet.
	h.LegEnded(ctx, flowID)
}

func (h *connectHandler) LegEnded(ctx context.Context, flowID uuid.UUID) {
	ctx = context.WithoutCancel(ctx)

	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		if err := h.Judge(ctx, flowID); err != nil {
			logrus.WithFields(logrus.Fields{"func": "LegEnded", "flow_id": flowID}).Errorf("Could not judge the connect. err: %v", err)
		}
	}()
}

func (h *connectHandler) JoinTimeout(ctx context.Context, confbridgeID, callID uuid.UUID) int {
	res, err := h.cache.ConnectJoinTimeoutGet(ctx, confbridgeID, callID)
	if err != nil {
		logrus.WithFields(logrus.Fields{
			"func":          "JoinTimeout",
			"confbridge_id": confbridgeID,
			"call_id":       callID,
		}).Errorf("Could not get the join timeout. err: %v", err)
		return 0
	}

	return res
}

// getFlowTarget returns the customer of the flow and the confbridge which the legs of the flow join.
func (h *connectHandler) getFlowTarget(ctx context.Context, flowID uuid.UUID) (uuid.UUID, uuid.UUID, error) {
	f, err := h.reqHandler.FlowV1FlowGet(ctx, flowID)
	if err != nil {
		return uuid.Nil, uuid.Nil, errors.Wrap(err, "could not get the flow")
	}

	for _, a := range f.Actions {
		if id := joinedConfbridgeID(a); id != uuid.Nil {
			return f.CustomerID, id, nil
		}
	}

	return uuid.Nil, uuid.Nil, errors.New("the flow does not join a confbridge")
}

// joinedConfbridgeID returns the confbridge of a confbridge_join action.
func joinedConfbridgeID(a fmaction.Action) uuid.UUID {
	if a.Type != fmaction.TypeConfbridgeJoin {
		return uuid.Nil
	}

	var opt fmaction.OptionConfbridgeJoin
	if err := fmaction.ParseOption(a.Option, &opt); err != nil {
		return uuid.Nil
	}

	return opt.ConfbridgeID
}
