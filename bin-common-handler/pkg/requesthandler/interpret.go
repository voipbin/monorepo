package requesthandler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"

	"monorepo/bin-common-handler/models/sock"

	"monorepo/bin-interpret-manager/models/interpret"
	"monorepo/bin-interpret-manager/models/utterance"
)

// interpretDataInterpretsPost is the body of POST /v1/interprets.
type interpretDataInterpretsPost struct {
	CustomerID   uuid.UUID         `json:"customer_id"`
	ActiveflowID uuid.UUID         `json:"activeflow_id"`
	CallID       uuid.UUID         `json:"call_id"`
	Options      interpret.Options `json:"options"`
}

// interpretDataInterpretsConfbridgePost is the body of POST /v1/interprets/confbridge.
type interpretDataInterpretsConfbridgePost struct {
	CustomerID   uuid.UUID `json:"customer_id"`
	ActiveflowID uuid.UUID `json:"activeflow_id"`
	ConfbridgeID uuid.UUID `json:"confbridge_id"`
	OriginCallID uuid.UUID `json:"origin_call_id"`

	// a nil pointer means that side has no session
	OriginOptions *interpret.Options `json:"origin_options"`
	PeerOptions   *interpret.Options `json:"peer_options"`
}

// interpretDataInterpretsStopPost is the body of POST /v1/interprets/stop. Exactly one id is set;
// the other one is a nil pointer and is not sent.
type interpretDataInterpretsStopPost struct {
	CallID       *uuid.UUID `json:"call_id,omitempty"`
	ConfbridgeID *uuid.UUID `json:"confbridge_id,omitempty"`
}

// callDataCallsIDVolumePost is the body of POST /v1/calls/<id>/volume.
type callDataCallsIDVolumePost struct {
	RxGain float64 `json:"rx_gain"`
}

// callDataCallsIDJoinVolumePost is the body of POST /v1/calls/<id>/join_volume.
type callDataCallsIDJoinVolumePost struct {
	RxGain float64 `json:"rx_gain"`
}

// interpretSend sends the request to interpret-manager and parses a single interpret.
func (r *requestHandler) interpretSend(ctx context.Context, uri string, method sock.RequestMethod, resource string, dataType string, data []byte) (*interpret.Interpret, error) {
	tmp, err := r.sendRequestInterpret(ctx, uri, method, resource, requestTimeoutDefault, 0, dataType, data)
	if err != nil {
		return nil, err
	}

	var res interpret.Interpret
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// interpretSendList sends the request to interpret-manager and parses an array of interprets.
func (r *requestHandler) interpretSendList(ctx context.Context, uri string, method sock.RequestMethod, resource string, dataType string, data []byte) ([]*interpret.Interpret, error) {
	tmp, err := r.sendRequestInterpret(ctx, uri, method, resource, requestTimeoutDefault, 0, dataType, data)
	if err != nil {
		return nil, err
	}

	var res []*interpret.Interpret
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return res, nil
}

// InterpretV1InterpretCreate sends a request to interpret-manager to start an interpret on the call.
// it returns the progressing interpret if it succeed.
func (r *requestHandler) InterpretV1InterpretCreate(ctx context.Context, customerID, activeflowID, callID uuid.UUID, opts interpret.Options) (*interpret.Interpret, error) {
	m, err := json.Marshal(&interpretDataInterpretsPost{
		CustomerID:   customerID,
		ActiveflowID: activeflowID,
		CallID:       callID,
		Options:      opts,
	})
	if err != nil {
		return nil, err
	}

	return r.interpretSend(ctx, "/v1/interprets", sock.RequestMethodPost, "interpret/interprets", ContentTypeJSON, m)
}

// InterpretV1InterpretCreateForConfbridge sends a request to interpret-manager to create the interpret
// sessions of the confbridge. originOpts is the session of the origin call and peerOpts is the session
// of the connected call; a nil pointer means that side has no session. The created sessions are returned.
func (r *requestHandler) InterpretV1InterpretCreateForConfbridge(ctx context.Context, customerID, activeflowID, confbridgeID, originCallID uuid.UUID, originOpts *interpret.Options, peerOpts *interpret.Options) ([]*interpret.Interpret, error) {
	m, err := json.Marshal(&interpretDataInterpretsConfbridgePost{
		CustomerID:    customerID,
		ActiveflowID:  activeflowID,
		ConfbridgeID:  confbridgeID,
		OriginCallID:  originCallID,
		OriginOptions: originOpts,
		PeerOptions:   peerOpts,
	})
	if err != nil {
		return nil, err
	}

	return r.interpretSendList(ctx, "/v1/interprets/confbridge", sock.RequestMethodPost, "interpret/interprets/confbridge", ContentTypeJSON, m)
}

// InterpretV1InterpretGet sends a request to interpret-manager to get the interpret.
func (r *requestHandler) InterpretV1InterpretGet(ctx context.Context, id uuid.UUID) (*interpret.Interpret, error) {
	uri := fmt.Sprintf("/v1/interprets/%s", id)

	return r.interpretSend(ctx, uri, sock.RequestMethodGet, "interpret/interprets/<interpret-id>", ContentTypeNone, nil)
}

// InterpretV1InterpretList sends a request to interpret-manager to get a list of interprets.
func (r *requestHandler) InterpretV1InterpretList(ctx context.Context, pageToken string, pageSize uint64, filters map[interpret.Field]any) ([]interpret.Interpret, error) {
	uri := fmt.Sprintf("/v1/interprets?page_token=%s&page_size=%d", url.QueryEscape(pageToken), pageSize)

	m, err := json.Marshal(filters)
	if err != nil {
		return nil, errors.Wrapf(err, "could not marshal filters")
	}

	tmp, err := r.sendRequestInterpret(ctx, uri, sock.RequestMethodGet, "interpret/interprets", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res []interpret.Interpret
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return res, nil
}

// InterpretV1InterpretStop sends a request to interpret-manager to stop the interpret.
func (r *requestHandler) InterpretV1InterpretStop(ctx context.Context, id uuid.UUID) (*interpret.Interpret, error) {
	uri := fmt.Sprintf("/v1/interprets/%s/stop", id)

	return r.interpretSend(ctx, uri, sock.RequestMethodPost, "interpret/interprets/<interpret-id>/stop", ContentTypeNone, nil)
}

// InterpretV1InterpretStopByCall sends a request to interpret-manager to stop the interpret of the call.
func (r *requestHandler) InterpretV1InterpretStopByCall(ctx context.Context, callID uuid.UUID) (*interpret.Interpret, error) {
	m, err := json.Marshal(&interpretDataInterpretsStopPost{CallID: &callID})
	if err != nil {
		return nil, err
	}

	return r.interpretSend(ctx, "/v1/interprets/stop", sock.RequestMethodPost, "interpret/interprets/stop", ContentTypeJSON, m)
}

// InterpretV1InterpretStopByConfbridge sends a request to interpret-manager to stop every active interpret of the confbridge.
// The stopped interprets are returned.
func (r *requestHandler) InterpretV1InterpretStopByConfbridge(ctx context.Context, confbridgeID uuid.UUID) ([]*interpret.Interpret, error) {
	m, err := json.Marshal(&interpretDataInterpretsStopPost{ConfbridgeID: &confbridgeID})
	if err != nil {
		return nil, err
	}

	return r.interpretSendList(ctx, "/v1/interprets/stop", sock.RequestMethodPost, "interpret/interprets/stop", ContentTypeJSON, m)
}

// InterpretV1InterpretDelete sends a request to interpret-manager to delete the interpret.
func (r *requestHandler) InterpretV1InterpretDelete(ctx context.Context, id uuid.UUID) (*interpret.Interpret, error) {
	uri := fmt.Sprintf("/v1/interprets/%s", id)

	return r.interpretSend(ctx, uri, sock.RequestMethodDelete, "interpret/interprets/<interpret-id>", ContentTypeNone, nil)
}

// InterpretV1UtteranceList sends a request to interpret-manager to get the utterances of the interpret.
func (r *requestHandler) InterpretV1UtteranceList(ctx context.Context, interpretID uuid.UUID, pageToken string, pageSize uint64) ([]utterance.Utterance, error) {
	uri := fmt.Sprintf("/v1/interprets/%s/utterances?page_token=%s&page_size=%d", interpretID, url.QueryEscape(pageToken), pageSize)

	tmp, err := r.sendRequestInterpret(ctx, uri, sock.RequestMethodGet, "interpret/interprets/<interpret-id>/utterances", requestTimeoutDefault, 0, ContentTypeNone, nil)
	if err != nil {
		return nil, err
	}

	var res []utterance.Utterance
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return res, nil
}

// CallV1CallVolumeSet sends a request to call-manager to set the receive gain (VOLUME(RX)) of the call.
// 0 restores, positive multiplies, negative divides by |rxGain|. A call already hung up is a success.
func (r *requestHandler) CallV1CallVolumeSet(ctx context.Context, callID uuid.UUID, rxGain float64) error {
	uri := fmt.Sprintf("/v1/calls/%s/volume", callID)

	m, err := json.Marshal(&callDataCallsIDVolumePost{RxGain: rxGain})
	if err != nil {
		return err
	}

	tmp, err := r.sendRequestCall(ctx, uri, sock.RequestMethodPost, "call/calls/<call-id>/volume", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return err
	}

	return parseResponse(tmp, nil)
}

// CallV1CallJoinVolumeSet sends a request to call-manager to set the receive gain (VOLUME(RX)) of the join channel
// of the call: the audio that comes from the confbridge side towards the call. 0 restores, positive multiplies,
// negative divides by |rxGain|. A new route on purpose: a call-manager that does not know it answers 404, so the
// caller fails closed instead of a field being ignored.
func (r *requestHandler) CallV1CallJoinVolumeSet(ctx context.Context, callID uuid.UUID, rxGain float64) error {
	uri := fmt.Sprintf("/v1/calls/%s/join_volume", callID)

	m, err := json.Marshal(&callDataCallsIDJoinVolumePost{RxGain: rxGain})
	if err != nil {
		return err
	}

	tmp, err := r.sendRequestCall(ctx, uri, sock.RequestMethodPost, "call/calls/<call-id>/join_volume", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return err
	}

	return parseResponse(tmp, nil)
}
