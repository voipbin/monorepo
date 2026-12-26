package groupcallhandler

import (
	"context"
	"fmt"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-call-manager/models/groupcall"
	"monorepo/bin-call-manager/pkg/dbhandler"
)

// AnswerCall handles the answered call.
func (h *groupcallHandler) AnswerCall(ctx context.Context, id uuid.UUID, answerCallID uuid.UUID) error {
	log := logrus.WithFields(logrus.Fields{
		"func":           "AnswerCall",
		"groupcall_id":   id,
		"answer_call_id": answerCallID,
	})

	// update answer call id
	gc, err := h.UpdateAnswerCallID(ctx, id, answerCallID)
	if errors.Is(err, dbhandler.ErrGroupcallNotUpdated) {
		return h.answerCallRefused(ctx, id, answerCallID)
	} else if err != nil {
		log.Errorf("Could not update the answer call id. err: %v", err)
		return errors.Wrap(err, "Could not update the answer call id.")
	}

	_, err = h.answerCommon(ctx, gc)
	if err != nil {
		log.Errorf("Could not handle the answerCommon process correctly. err: %v", err)
		return errors.Wrap(err, "could not handle the answerCommon process correctly")
	}

	return nil
}

// answerCallRefused handles an answered call which the groupcall did not take, because another call or chained
// groupcall answered first or the groupcall is ending. The late call is hung up.
func (h *groupcallHandler) answerCallRefused(ctx context.Context, id uuid.UUID, answerCallID uuid.UUID) error {
	log := logrus.WithFields(logrus.Fields{
		"func":           "answerCallRefused",
		"groupcall_id":   id,
		"answer_call_id": answerCallID,
	})

	gc, err := h.Get(ctx, id)
	if err != nil {
		log.Errorf("Could not get the groupcall. err: %v", err)
		return errors.Wrap(err, "could not get the groupcall")
	}

	if gc.AnswerCallID == answerCallID || gc.AnswerMethod != groupcall.AnswerMethodHangupOthers {
		// the same call reported its answer again, or the groupcall hangs up nothing on answer.
		return nil
	}

	log.Infof("The groupcall does not take the answer. Hanging up the call. groupcall_id: %s, call_id: %s", id, answerCallID)
	if _, errHangup := h.reqHandler.CallV1CallHangup(ctx, answerCallID); errHangup != nil {
		log.Errorf("Could not hang up the late answered call. err: %v", errHangup)
		return errors.Wrap(errHangup, "could not hang up the late answered call")
	}

	return nil
}

// AnswerGroupcall handles the answered groupcall id.
func (h *groupcallHandler) AnswerGroupcall(ctx context.Context, id uuid.UUID, answerGroupcallID uuid.UUID) (*groupcall.Groupcall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":                "AnswerGroupcall",
		"groupcall_id":        id,
		"answer_groupcall_id": answerGroupcallID,
	})

	// the chained groupcall has the id of the call which answered. every master copies it, so each level holds
	// the call which really answered however deep it is.
	chained, err := h.Get(ctx, answerGroupcallID)
	if err != nil {
		log.Errorf("Could not get the answered groupcall. err: %v", err)
		return nil, errors.Wrap(err, "could not get the answered groupcall")
	}

	// update answer groupcall id
	gc, err := h.UpdateAnswerGroupcallID(ctx, id, answerGroupcallID, chained.AnswerCallID)
	if errors.Is(err, dbhandler.ErrGroupcallNotUpdated) {
		return h.answerGroupcallRefused(ctx, id, answerGroupcallID)
	} else if err != nil {
		log.Errorf("Could not update the answer groupcall id. err: %v", err)
		return nil, errors.Wrap(err, "Could not update the answer groupcall id.")
	}

	if gc.MasterGroupcallID == uuid.Nil && gc.AnswerMethod != groupcall.AnswerMethodHangupOthers {
		// nothing to hang up. an error here would make the chained groupcall treat its delivered notice as lost.
		return gc, nil
	}

	res, err := h.answerCommon(ctx, gc)
	if err != nil {
		log.Errorf("Could not handle the answerCommon process correctly. err: %v", err)
		return nil, errors.Wrap(err, "could not handle the common answer")
	}

	return res, nil
}

// answerGroupcallRefused handles an answered chained groupcall which the master did not take, because another
// call or chained groupcall answered first or the master is ending. The late branch is hung up.
func (h *groupcallHandler) answerGroupcallRefused(ctx context.Context, id uuid.UUID, answerGroupcallID uuid.UUID) (*groupcall.Groupcall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":                "answerGroupcallRefused",
		"groupcall_id":        id,
		"answer_groupcall_id": answerGroupcallID,
	})

	gc, err := h.Get(ctx, id)
	if err != nil {
		log.Errorf("Could not get the groupcall. err: %v", err)
		return nil, errors.Wrap(err, "could not get the groupcall")
	}

	if gc.AnswerGroupcallID == answerGroupcallID || gc.AnswerMethod != groupcall.AnswerMethodHangupOthers {
		return gc, nil
	}

	log.Infof("The groupcall does not take the answer. Hanging up the chained groupcall. groupcall_id: %s, answer_groupcall_id: %s", id, answerGroupcallID)
	// the chained groupcall waits for this reply, so do not wait for its hangup here.
	go func() {
		if _, errHangup := h.reqHandler.CallV1GroupcallHangup(ctx, answerGroupcallID); errHangup != nil {
			log.Errorf("Could not hang up the late answered groupcall. err: %v", errHangup)
		}
	}()

	return gc, nil
}

// answerCommon handles common process for groupcall answered by groupcall/call.
func (h *groupcallHandler) answerCommon(ctx context.Context, gc *groupcall.Groupcall) (*groupcall.Groupcall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":      "answerCommon",
		"groupcall": gc,
	})

	// check the master groupcall id
	if gc.MasterGroupcallID != uuid.Nil {
		// we have master groupcall id. need to update the answer groupcall id of the master groupcall id
		log.Debugf("The groupcal has master groupcall id. Updating the answer groupcall id. master_groupcall_id: %s, answer_groupcall_id: %s", gc.MasterGroupcallID, gc.ID)
		_, err := h.reqHandler.CallV1GroupcallUpdateAnswerGroupcallID(ctx, gc.MasterGroupcallID, gc.ID)
		if err != nil {
			log.Errorf("Could not update the answer groupcall id. err: %v", err)

			// the master does not know the answer, so its hangup others request may never come.
			if gc.AnswerMethod == groupcall.AnswerMethodHangupOthers {
				if errHangup := h.HangingupOthers(ctx, gc); errHangup != nil {
					log.Errorf("Could not hang up the other calls correctly. err: %v", errHangup)
				}
			}
			return nil, errors.Wrap(err, "could not update the answer groupcall id")
		}

		// we don't do anything more here.
		// because hangup others request will come up from the master groupcall's hangup request.
		return gc, nil
	}

	if gc.AnswerMethod != groupcall.AnswerMethodHangupOthers {
		log.Debugf("Unsupported answer method. answer_method: %s", gc.AnswerMethod)
		return nil, fmt.Errorf("unsupported answer method")
	}

	// hangup others
	if errHangup := h.HangingupOthers(ctx, gc); errHangup != nil {
		// could not hangup the other calls. but we don't do any other actions here.
		log.Errorf("Could not hang up the other calls correctly. err: %v", errHangup)
	}

	return gc, nil

}
