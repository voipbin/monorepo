package requesthandler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"

	"monorepo/bin-common-handler/models/sock"
	fmaction "monorepo/bin-flow-manager/models/action"
	fmactiveflow "monorepo/bin-flow-manager/models/activeflow"
	fmrequest "monorepo/bin-flow-manager/pkg/listenhandler/models/request"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
)

// FlowV1ActiveflowCreate creates a new activeflow.
func (r *requestHandler) FlowV1ActiveflowCreate(
	ctx context.Context,
	activeflowID uuid.UUID,
	customerID uuid.UUID,
	flowID uuid.UUID,
	referenceType fmactiveflow.ReferenceType,
	referenceID uuid.UUID,
	referenceActiveflowID uuid.UUID,
	variables map[string]string,
	webhookURI string,
	webhookMethod fmactiveflow.WebhookMethod,
) (*fmactiveflow.Activeflow, error) {

	uri := "/v1/activeflows"

	m, err := json.Marshal(fmrequest.V1DataActiveFlowsPost{
		ID:                    activeflowID,
		CustomerID:            customerID,
		FlowID:                flowID,
		ReferenceType:         referenceType,
		ReferenceID:           referenceID,
		ReferenceActiveflowID: referenceActiveflowID,
		Variables:             variables,
		WebhookURI:            webhookURI,
		WebhookMethod:         webhookMethod,
	})
	if err != nil {
		return nil, errors.Wrapf(err, "could not marshal the request")
	}

	tmp, err := r.sendRequestFlow(ctx, uri, sock.RequestMethodPost, "flow/actions", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res fmactiveflow.Activeflow
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// FlowV1ActiveflowCreateWithOnCompleteFlow creates a new activeflow with an explicit
// on_complete_flow_id override. The override replaces the Flow definition's own
// on_complete_flow_id for this activeflow only; it is never propagated to a chained
// on-complete activeflow (flow-manager's startOnCompleteFlow always passes uuid.Nil).
// Used by bin-conversation-manager's CreateAndExecuteFlow for the webchat
// "run Message Flow after Session Flow" widget option. See bin-webchat-manager
// docs/plans/2026-12-21-webchat-message-flow-after-session-flow-design.md.
func (r *requestHandler) FlowV1ActiveflowCreateWithOnCompleteFlow(
	ctx context.Context,
	activeflowID uuid.UUID,
	customerID uuid.UUID,
	flowID uuid.UUID,
	referenceType fmactiveflow.ReferenceType,
	referenceID uuid.UUID,
	referenceActiveflowID uuid.UUID,
	onCompleteFlowID uuid.UUID,
	variables map[string]string,
	webhookURI string,
	webhookMethod fmactiveflow.WebhookMethod,
) (*fmactiveflow.Activeflow, error) {

	uri := "/v1/activeflows"

	m, err := json.Marshal(fmrequest.V1DataActiveFlowsPost{
		ID:                    activeflowID,
		CustomerID:            customerID,
		FlowID:                flowID,
		ReferenceType:         referenceType,
		ReferenceID:           referenceID,
		ReferenceActiveflowID: referenceActiveflowID,
		OnCompleteFlowID:      onCompleteFlowID,
		Variables:             variables,
		WebhookURI:            webhookURI,
		WebhookMethod:         webhookMethod,
	})
	if err != nil {
		return nil, errors.Wrapf(err, "could not marshal the request")
	}

	tmp, err := r.sendRequestFlow(ctx, uri, sock.RequestMethodPost, "flow/actions", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res fmactiveflow.Activeflow
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// FlowV1ActiveflowGet sends a request to flow-manager
// to getting a detail activeflow info.
// it returns detail activeflow info if it succeed.
func (r *requestHandler) FlowV1ActiveflowGet(ctx context.Context, activeflowID uuid.UUID) (*fmactiveflow.Activeflow, error) {
	uri := fmt.Sprintf("/v1/activeflows/%s", activeflowID)

	tmp, err := r.sendRequestFlow(ctx, uri, sock.RequestMethodGet, "flow/activeflows", requestTimeoutDefault, 0, ContentTypeNone, nil)
	if err != nil {
		return nil, err
	}

	var res fmactiveflow.Activeflow
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// FlowV1ActiveflowList sends a request to flow-manager
// to getting a list of activeflow info.
// it returns detail list of activeflow info if it succeed.
func (r *requestHandler) FlowV1ActiveflowList(ctx context.Context, pageToken string, pageSize uint64, filters map[fmactiveflow.Field]any) ([]fmactiveflow.Activeflow, error) {
	uri := fmt.Sprintf("/v1/activeflows?page_token=%s&page_size=%d", url.QueryEscape(pageToken), pageSize)

	m, err := json.Marshal(filters)
	if err != nil {
		return nil, errors.Wrapf(err, "could not marshal filters")
	}

	tmp, err := r.sendRequestFlow(ctx, uri, sock.RequestMethodGet, "call/calls", 30000, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res []fmactiveflow.Activeflow
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return res, nil
}

// FlowV1ActiveflowDelete delets activeflow.
func (r *requestHandler) FlowV1ActiveflowDelete(ctx context.Context, activeflowID uuid.UUID) (*fmactiveflow.Activeflow, error) {

	uri := fmt.Sprintf("/v1/activeflows/%s", activeflowID)

	tmp, err := r.sendRequestFlow(ctx, uri, sock.RequestMethodDelete, "flow/actions", requestTimeoutDefault, 0, ContentTypeJSON, nil)
	if err != nil {
		return nil, err
	}

	var res fmactiveflow.Activeflow
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// FlowV1ActiveflowGetNextAction gets the next action.
func (r *requestHandler) FlowV1ActiveflowGetNextAction(ctx context.Context, activeflowID, currentActionID uuid.UUID) (*fmaction.Action, error) {

	uri := fmt.Sprintf("/v1/activeflows/%s/next", activeflowID)

	m, err := json.Marshal(fmrequest.V1DataActiveFlowsIDNextGet{
		CurrentActionID: currentActionID,
	})
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestFlow(ctx, uri, sock.RequestMethodGet, "flow/actions", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res fmaction.Action
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// FlowV1ActiveflowUpdateForwardActionID updates the forward action id.
func (r *requestHandler) FlowV1ActiveflowUpdateForwardActionID(ctx context.Context, activeflowID, forwardActionID uuid.UUID, forwardNow bool) error {

	uri := fmt.Sprintf("/v1/activeflows/%s/forward_action_id", activeflowID)

	m, err := json.Marshal(fmrequest.V1DataActiveFlowsIDForwardActionIDPut{
		ForwardActionID: forwardActionID,
		ForwardNow:      forwardNow,
	})
	if err != nil {
		return err
	}

	tmp, err := r.sendRequestFlow(ctx, uri, sock.RequestMethodPut, "flow/activeflows", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return err
	}

	if errParse := parseResponse(tmp, nil); errParse != nil {
		return errParse
	}

	return nil
}

// FlowV1ActiveflowExecute executes the activeflow
func (r *requestHandler) FlowV1ActiveflowExecute(ctx context.Context, activeflowID uuid.UUID) error {

	uri := fmt.Sprintf("/v1/activeflows/%s/execute", activeflowID)

	tmp, err := r.sendRequestFlow(ctx, uri, sock.RequestMethodPost, "flow/activeflows/<activeflow-id>/execute", requestTimeoutDefault, 0, ContentTypeNone, nil)
	if err != nil {
		return err
	}

	if errParse := parseResponse(tmp, nil); errParse != nil {
		return errParse
	}

	return nil
}

// FlowV1ActiveflowContinue continues the blocked activeflow
func (r *requestHandler) FlowV1ActiveflowContinue(ctx context.Context, activeflowID uuid.UUID, currentActionID uuid.UUID) error {

	uri := fmt.Sprintf("/v1/activeflows/%s/continue", activeflowID)

	m, err := json.Marshal(fmrequest.V1DataActiveFlowsIDContinuePost{
		CurrentActionID: currentActionID,
	})
	if err != nil {
		return err
	}

	tmp, err := r.sendRequestFlow(ctx, uri, sock.RequestMethodPost, "flow/activeflows/<activeflow-id>/continue", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return err
	}

	if errParse := parseResponse(tmp, nil); errParse != nil {
		return errParse
	}

	return nil
}

// FlowV1ActiveflowStop stops activeflow.
func (r *requestHandler) FlowV1ActiveflowStop(ctx context.Context, activeflowID uuid.UUID) (*fmactiveflow.Activeflow, error) {

	uri := fmt.Sprintf("/v1/activeflows/%s/stop", activeflowID)

	tmp, err := r.sendRequestFlow(ctx, uri, sock.RequestMethodPost, "flow/actions", requestTimeoutDefault, 0, ContentTypeNone, nil)
	if err != nil {
		return nil, err
	}

	var res fmactiveflow.Activeflow
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// FlowV1ActiveflowAddActions adds actions to next to the current action and current stack of the given activeflow.
func (r *requestHandler) FlowV1ActiveflowAddActions(ctx context.Context, activeflowID uuid.UUID, actions []fmaction.Action) (*fmactiveflow.Activeflow, error) {

	uri := fmt.Sprintf("/v1/activeflows/%s/add_actions", activeflowID)

	m, err := json.Marshal(fmrequest.V1DataActiveFlowsIDAddActionPost{
		Actions: actions,
	})
	if err != nil {
		return nil, errors.Wrapf(err, "could not marshal the request")
	}

	tmp, err := r.sendRequestFlow(ctx, uri, sock.RequestMethodPost, "flow/activeflows/<activeflow-id>/add_actions", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res fmactiveflow.Activeflow
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// FlowV1ActiveflowPushActions pushes actions to next to the current action of the given activeflow.
func (r *requestHandler) FlowV1ActiveflowPushActions(ctx context.Context, activeflowID uuid.UUID, actions []fmaction.Action) (*fmactiveflow.Activeflow, error) {

	uri := fmt.Sprintf("/v1/activeflows/%s/push_actions", activeflowID)

	m, err := json.Marshal(fmrequest.V1DataActiveFlowsIDPushActionPost{
		Actions: actions,
	})
	if err != nil {
		return nil, errors.Wrapf(err, "could not marshal the request")
	}

	tmp, err := r.sendRequestFlow(ctx, uri, sock.RequestMethodPost, "flow/activeflows/<activeflow-id>/push_actions", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res fmactiveflow.Activeflow
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// FlowV1ActiveflowPushActions pushes actions to next to the current action of the given activeflow.
func (r *requestHandler) FlowV1ActiveflowServiceStop(ctx context.Context, activeflowID uuid.UUID, serviceID uuid.UUID, delay int) error {

	uri := fmt.Sprintf("/v1/activeflows/%s/service_stop", activeflowID)

	m, err := json.Marshal(fmrequest.V1DataActiveFlowsIDServiceStopPost{
		ServiceID: serviceID,
	})
	if err != nil {
		return errors.Wrapf(err, "could not marshal the request")
	}

	tmp, err := r.sendRequestFlow(ctx, uri, sock.RequestMethodPost, "flow/activeflows/<activeflow-id>/service_stop", requestTimeoutDefault, delay, ContentTypeJSON, m)
	if err != nil {
		return err
	}

	if errParse := parseResponse(tmp, nil); errParse != nil {
		return errParse
	}

	return nil
}

// FlowV1ActiveflowServiceExit sends a request to move the activeflow out of the given service's stack
// wherever the current position is. It returns true when the activeflow has already left the service.
func (r *requestHandler) FlowV1ActiveflowServiceExit(ctx context.Context, activeflowID uuid.UUID, serviceID uuid.UUID) (bool, error) {
	uri := fmt.Sprintf("/v1/activeflows/%s/service_exit", activeflowID)

	m, err := json.Marshal(fmrequest.V1DataActiveFlowsIDServiceStopPost{
		ServiceID: serviceID,
	})
	if err != nil {
		return false, errors.Wrapf(err, "could not marshal the request")
	}

	tmp, err := r.sendRequestFlow(ctx, uri, sock.RequestMethodPost, "flow/activeflows/<activeflow-id>/service_exit", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return false, err
	}

	var res fmactiveflow.ServiceExitResult
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return false, errParse
	}

	return res.Exited, nil
}
