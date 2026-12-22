package poppyhandler

import (
	"context"
	stderrors "errors"
	"time"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"

	"monorepo/bin-conversation-manager/models/poppy"
	"monorepo/bin-conversation-manager/pkg/dbhandler"
)

// EventList returns the events of the conversation after the cursor, oldest first, together with
// the state of the conversation. The cursor is the id of the last event the caller has read.
func (h *poppyHandler) EventList(ctx context.Context, owner poppy.Owner, conversationID uuid.UUID, cursor string, size int) (*poppy.EventList, error) {
	if err := owner.Validate(); err != nil {
		return nil, poppy.ErrInvalidRequest(err.Error())
	}

	// the state is read before the events: a state that is older than the events returned only
	// keeps working true a little longer, while a newer state could report the work as done
	// without the answer in the list.
	st, _, err := h.getOwned(ctx, &owner, conversationID)
	if err != nil {
		return nil, err
	}

	if size <= 0 {
		size = poppy.EventListSizeDefault
	}
	if size > poppy.EventListSizeMax {
		size = poppy.EventListSizeMax
	}

	var afterSeq int64
	if cursor != "" {
		eventConvID, seq, _, err := h.db.PoppyEventGetByID(ctx, cursor)
		if err != nil {
			if stderrors.Is(err, dbhandler.ErrNotFound) {
				return nil, poppy.ErrInvalidCursor().Wrap(err)
			}
			return nil, errors.Wrapf(err, "could not get the cursor event")
		}
		if eventConvID != conversationID {
			return nil, poppy.ErrInvalidCursor()
		}
		afterSeq = seq
	}

	events, err := h.db.PoppyEventList(ctx, conversationID, afterSeq, size+1)
	if err != nil {
		return nil, errors.Wrapf(err, "could not list the events")
	}
	if events == nil {
		events = []*poppy.Event{}
	}

	// a request of another account can bind the conversation while the events are read: the account
	// rules apply to the events that are returned.
	if st.AccountPhoneNumber == "" {
		current, errState := h.db.PoppyStateGet(ctx, conversationID)
		if errState != nil {
			return nil, errors.Wrapf(errState, "could not get the poppy state")
		}
		if errAccount := checkAccount(&owner, current); errAccount != nil {
			return nil, errAccount
		}
	}

	hasMore := len(events) > size
	if hasMore {
		events = events[:size]
	}

	next := cursor
	if len(events) > 0 {
		next = events[len(events)-1].ID
	}

	return &poppy.EventList{
		ConversationID: conversationID.String(),
		Events:         events,
		Cursor:         next,
		HasMore:        hasMore,
		Working:        st.Working(time.Now().UTC()),
		Handoff:        st.Handoff,
		Responder:      st.Responder,
		Closed:         st.Closed,
	}, nil
}
