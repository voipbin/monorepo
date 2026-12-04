package interprethandler

import (
	"context"
	"errors"
	"fmt"

	"github.com/gofrs/uuid"

	"monorepo/bin-interpret-manager/models/interpret"
	"monorepo/bin-interpret-manager/models/utterance"
	"monorepo/bin-interpret-manager/pkg/cachehandler"
	"monorepo/bin-interpret-manager/pkg/dbhandler"
)

// Get returns the session.
func (h *interpretHandler) Get(ctx context.Context, id uuid.UUID) (*interpret.Interpret, error) {
	res, err := h.db.InterpretGet(ctx, id)
	if err != nil {
		if errors.Is(err, dbhandler.ErrNotFound) {
			return nil, errNotFound("INTERPRET_NOT_FOUND", "the interpret does not exist")
		}
		return nil, fmt.Errorf("could not get the interpret: %w", err)
	}

	return res, nil
}

// List returns the sessions.
func (h *interpretHandler) List(ctx context.Context, size uint64, token string, filters map[interpret.Field]any) ([]*interpret.Interpret, error) {
	res, err := h.db.InterpretList(ctx, clampPageSize(size), token, filters)
	if err != nil {
		return nil, fmt.Errorf("could not list the interprets: %w", err)
	}

	return res, nil
}

// stop ends the session of the row and returns the row.
func (h *interpretHandler) stop(ctx context.Context, row *interpret.Interpret, reason interpret.EndReason) (*interpret.Interpret, error) {
	if row.Status.IsTerminal() || row.Status == interpret.StatusEnding {
		return row, nil
	}

	if _, err := h.endAndCleanup(ctx, row.ID, reason, "", false); err != nil {
		return nil, err
	}

	return h.db.InterpretGet(ctx, row.ID)
}

// Stop ends the session. The session is returned in the ending status, the interpret_ended event
// follows when the cleanup is finished.
func (h *interpretHandler) Stop(ctx context.Context, id uuid.UUID) (*interpret.Interpret, error) {
	row, err := h.Get(ctx, id)
	if err != nil {
		return nil, err
	}

	return h.stop(ctx, row, interpret.EndReasonAPIStop)
}

// StopByCall ends the session of the call.
func (h *interpretHandler) StopByCall(ctx context.Context, callID uuid.UUID) (*interpret.Interpret, error) {
	id, err := h.cache.CallSessionGet(ctx, callID)
	if err != nil {
		if errors.Is(err, cachehandler.ErrNotFound) {
			return nil, errNotFound("INTERPRET_NOT_FOUND", "the call has no interpretation")
		}
		return nil, fmt.Errorf("could not get the session of the call: %w", err)
	}

	row, err := h.Get(ctx, id)
	if err != nil {
		return nil, err
	}

	return h.stop(ctx, row, interpret.EndReasonFlowStop)
}

// StopByConfbridge ends every active session of the confbridge and returns them. A confbridge without
// a session returns an empty list. A failure of one session does not keep the others from ending.
func (h *interpretHandler) StopByConfbridge(ctx context.Context, confbridgeID uuid.UUID) ([]*interpret.Interpret, error) {
	rows, err := h.sessionsByConfbridge(ctx, confbridgeID)
	if err != nil {
		return nil, fmt.Errorf("could not get the sessions of the confbridge: %w", err)
	}

	res := make([]*interpret.Interpret, 0, len(rows))
	var firstErr error
	for _, row := range rows {
		if !row.Status.IsActive() {
			continue
		}

		stopped, errStop := h.stop(ctx, row, interpret.EndReasonFlowStop)
		if errStop != nil {
			if firstErr == nil {
				firstErr = errStop
			}
			continue
		}
		res = append(res, stopped)
	}

	return res, firstErr
}

// Delete soft deletes the ended session. A session that is still active must be stopped first.
func (h *interpretHandler) Delete(ctx context.Context, id uuid.UUID) (*interpret.Interpret, error) {
	row, err := h.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if row.TMDelete != nil && row.TMDelete.Year() < 9000 {
		// already deleted
		return row, nil
	}
	if !row.Status.IsTerminal() {
		return nil, errPrecondition("INTERPRET_ACTIVE", "stop the interpretation before deleting it")
	}

	return h.deleteRow(ctx, id)
}

// deleteRow soft deletes the session and its utterances, and publishes the event.
func (h *interpretHandler) deleteRow(ctx context.Context, id uuid.UUID) (*interpret.Interpret, error) {
	if err := h.db.InterpretDelete(ctx, id); err != nil {
		return nil, fmt.Errorf("could not delete the interpret: %w", err)
	}

	res, err := h.db.InterpretGet(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("could not get the deleted interpret: %w", err)
	}
	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, interpret.EventTypeInterpretDeleted, res)

	return res, nil
}

// UtteranceList returns the utterances of the session.
func (h *interpretHandler) UtteranceList(ctx context.Context, interpretID uuid.UUID, size uint64, token string) ([]*utterance.Utterance, error) {
	filters := map[utterance.Field]any{
		utterance.FieldInterpretID: interpretID,
		utterance.FieldDeleted:     false,
	}

	res, err := h.db.UtteranceList(ctx, clampPageSize(size), token, filters)
	if err != nil {
		return nil, fmt.Errorf("could not list the utterances: %w", err)
	}

	return res, nil
}

// maxPageSize is the largest page and the page of a list that asks for none.
const maxPageSize = 100

// clampPageSize keeps the page size in 1..maxPageSize, a size of 0 or above the bound is the bound.
func clampPageSize(size uint64) uint64 {
	if size == 0 || size > maxPageSize {
		return maxPageSize
	}

	return size
}
