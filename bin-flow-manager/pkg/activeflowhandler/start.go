package activeflowhandler

import (
	"context"
	"monorepo/bin-flow-manager/models/activeflow"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
)

func (h *activeflowHandler) startOnCompleteFlow(ctx context.Context, af *activeflow.Activeflow) (*activeflow.Activeflow, error) {
	log := logrus.WithFields(logrus.Fields{
		"func": "startOnCompleteFlow",
	})

	// create a new activeflow
	// on_complete_flow-derived activeflow: no external initial variables (pass nil).
	// Inherited variables come from the reference activeflow via variableCreate.
	// The on-complete flow id override never propagates across the chain: the chained
	// activeflow follows only its own Flow definition's on_complete_flow_id.
	res, err := h.Create(
		ctx,
		uuid.Nil,
		af.CustomerID,
		af.ReferenceType,
		af.ReferenceID,
		af.ID,
		af.OnCompleteFlowID,
		uuid.Nil,
		nil,
		"",
		activeflow.WebhookMethodNone,
	)
	if err != nil {
		return nil, errors.Wrapf(err, "could not create on complete activeflow. flow_id: %s", af.OnCompleteFlowID)
	}
	log.WithField("activeflow", res).Debugf("Created a new activeflow. activeflow_id: %s", res.ID)

	// execute
	go func() { //nolint:contextcheck,gosec // fire-and-forget: the on-complete execution must outlive the caller ctx
		if errExecute := h.reqHandler.FlowV1ActiveflowExecute(context.Background(), res.ID); errExecute != nil {
			log.Errorf("could not execute the on complete activeflow. activeflow_id: %s, err: %v", res.ID, errExecute)
			return
		}
		log.Debugf("Executed the on complete activeflow. activeflow_id: %s", res.ID)
	}()

	return res, nil
}
