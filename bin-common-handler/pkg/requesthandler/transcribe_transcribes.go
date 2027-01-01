package requesthandler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"

	outline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"
	tmtranscribe "monorepo/bin-transcribe-manager/models/transcribe"
	tmrequest "monorepo/bin-transcribe-manager/pkg/listenhandler/models/request"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
)

// TranscribeV1TranscribeGet sends a request to transcribe-manager
// to getting a call.
// it returns given transcribe id's transcribe if it succeed.
func (r *requestHandler) TranscribeV1TranscribeGet(ctx context.Context, transcribeID uuid.UUID) (*tmtranscribe.Transcribe, error) {
	uri := fmt.Sprintf("/v1/transcribes/%s", transcribeID)

	tmp, err := r.sendRequestTranscribe(ctx, uri, sock.RequestMethodGet, "transcribe/transcribes/<transcribe-id>", requestTimeoutDefault, 0, ContentTypeJSON, nil)
	if err != nil {
		return nil, err
	}

	var res tmtranscribe.Transcribe
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// TranscribeV1TranscribeList sends a request to transcribe-manager
// to getting a list of transcribe info.
// it returns detail list of transcribe info if it succeed.
func (r *requestHandler) TranscribeV1TranscribeList(ctx context.Context, pageToken string, pageSize uint64, filters map[tmtranscribe.Field]any) ([]tmtranscribe.Transcribe, error) {
	uri := fmt.Sprintf("/v1/transcribes?page_token=%s&page_size=%d", url.QueryEscape(pageToken), pageSize)

	m, err := json.Marshal(filters)
	if err != nil {
		return nil, errors.Wrapf(err, "could not marshal filters")
	}

	tmp, err := r.sendRequestTranscribe(ctx, uri, sock.RequestMethodGet, "transcribe/transcribes", 30000, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res []tmtranscribe.Transcribe
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return res, nil
}

// TranscribeV1TranscribeStart sends a request to transcribe-manager
// to create and starts a transcribe.
// it returns created transcribe info if it succeed.
// For a recording it returns when the transcription completed.
func (r *requestHandler) TranscribeV1TranscribeStart(
	ctx context.Context,
	id uuid.UUID,
	customerID uuid.UUID,
	activeflowID uuid.UUID,
	onEndFlowID uuid.UUID,
	referenceType tmtranscribe.ReferenceType,
	referenceID uuid.UUID,
	language string,
	direction tmtranscribe.Direction,
	provider tmtranscribe.Provider,
	timeout int,
) (*tmtranscribe.Transcribe, error) {
	return r.transcribeStart(ctx, &tmrequest.V1DataTranscribesPost{
		ID:            id,
		CustomerID:    customerID,
		ActiveflowID:  activeflowID,
		OnEndFlowID:   onEndFlowID,
		ReferenceType: referenceType,
		ReferenceID:   referenceID,
		Language:      language,
		Direction:     direction,
		Provider:      provider,
	}, timeout)
}

// TranscribeV1TranscribeStartAsync is TranscribeV1TranscribeStart, except that for a recording
// it returns the progressing transcribe at once and the transcription completes later. The
// transcribe_done or transcribe_failed event tells the result.
func (r *requestHandler) TranscribeV1TranscribeStartAsync(
	ctx context.Context,
	id uuid.UUID,
	customerID uuid.UUID,
	activeflowID uuid.UUID,
	onEndFlowID uuid.UUID,
	referenceType tmtranscribe.ReferenceType,
	referenceID uuid.UUID,
	language string,
	direction tmtranscribe.Direction,
	provider tmtranscribe.Provider,
	timeout int,
) (*tmtranscribe.Transcribe, error) {
	return r.transcribeStart(ctx, &tmrequest.V1DataTranscribesPost{
		ID:            id,
		CustomerID:    customerID,
		ActiveflowID:  activeflowID,
		OnEndFlowID:   onEndFlowID,
		ReferenceType: referenceType,
		ReferenceID:   referenceID,
		Language:      language,
		Direction:     direction,
		Provider:      provider,
		Async:         true,
	}, timeout)
}

// transcribeStart sends the request to create and start a transcribe.
func (r *requestHandler) transcribeStart(ctx context.Context, data *tmrequest.V1DataTranscribesPost, timeout int) (*tmtranscribe.Transcribe, error) {
	uri := "/v1/transcribes"

	m, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestTranscribe(ctx, uri, sock.RequestMethodPost, "transcribe/transcribes", timeout, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res tmtranscribe.Transcribe
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// TranscribeV1TranscribeStop sends a request to transcribe-manager
// to stops a live transcribe.
// The request is routed to the owner pod's per-pod queue (hostID) rather
// than the shared request queue, since the live transcribe session only
// exists on that specific pod.
// it returns stopped transcribe info if it succeed.
func (r *requestHandler) TranscribeV1TranscribeStop(ctx context.Context, hostID uuid.UUID, transcribeID uuid.UUID) (*tmtranscribe.Transcribe, error) {
	uri := fmt.Sprintf("/v1/transcribes/%s/stop", transcribeID)

	queueName := fmt.Sprintf("bin-manager.transcribe-manager-%s.request", hostID)
	tmp, err := r.sendRequest(ctx, outline.QueueName(queueName), uri, sock.RequestMethodPost, "transcribe/transcribes", 30000, 0, ContentTypeJSON, nil)
	if err != nil {
		return nil, err
	}

	var res tmtranscribe.Transcribe
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// TranscribeV1TranscribeDelete sends a request to transcribe-manager
// to deleting the transcribe.
func (r *requestHandler) TranscribeV1TranscribeDelete(ctx context.Context, transcribeID uuid.UUID) (*tmtranscribe.Transcribe, error) {
	uri := fmt.Sprintf("/v1/transcribes/%s", transcribeID)

	tmp, err := r.sendRequestTranscribe(ctx, uri, sock.RequestMethodDelete, "transcribe/transcribes/<transcribe-id>", requestTimeoutDefault, 0, ContentTypeJSON, nil)
	if err != nil {
		return nil, err
	}

	var res tmtranscribe.Transcribe
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// TranscribeV1TranscribeHealthCheck sends the request to the transcribe-manager for transcribe health-check.
// The request is routed to the owner pod's per-pod queue (hostID) rather
// than the shared request queue, since the live transcribe session only
// exists on that specific pod.
//
// delay: milliseconds
func (r *requestHandler) TranscribeV1TranscribeHealthCheck(ctx context.Context, hostID uuid.UUID, id uuid.UUID, delay int, retryCount int) error {
	uri := fmt.Sprintf("/v1/transcribes/%s/health-check", id)

	type Data struct {
		RetryCount int `json:"retry_count,omitempty"`
	}

	m, err := json.Marshal(Data{
		RetryCount: retryCount,
	})
	if err != nil {
		return err
	}

	queueName := fmt.Sprintf("bin-manager.transcribe-manager-%s.request", hostID)
	tmp, err := r.sendRequest(ctx, outline.QueueName(queueName), uri, sock.RequestMethodPost, "transcribe/transcribes/<transcribe-id>/health-check", requestTimeoutDefault, delay, ContentTypeJSON, m)
	if err != nil {
		return err
	}

	if errParse := parseResponse(tmp, nil); errParse != nil {
		return errParse
	}

	return nil
}
