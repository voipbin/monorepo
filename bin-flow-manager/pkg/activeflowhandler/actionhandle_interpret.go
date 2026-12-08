package activeflowhandler

import (
	"context"
	"encoding/json"
	"time"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"

	"monorepo/bin-interpret-manager/models/interpret"
)

// interpretCreateTimeout is how long the connect waits for the interpretation session to be created.
// The connect never waits for the interpretation and never fails because of it.
const interpretCreateTimeout = 2 * time.Second

// runInterpretAsync runs the function in its own goroutine. Tests replace it to run the function inline.
var runInterpretAsync = func(fn func()) { go fn() }

// interpretOptions returns the interpretation options of the one session of the connect and whether any
// interpretation was requested. The session always sits on the origin call (the call that runs the connect), and
// interpret_speakers selects its direction: both is direction both, origin is direction out (the peer hears the
// origin call interpreted), peer is direction in (the origin call hears the peer interpreted).
//
// Both languages empty means that the connect asks for no interpretation. A single language is a request that
// the interpret-manager rejects with a failed session, so the reason stays visible. An unknown speakers value is
// a start failure too: it is sent as a session without languages, which the interpret-manager rejects.
//
// The interpret-manager rejects a voice that the direction does not use, so only the voice that the direction
// uses is sent: both sends both voices, origin (out) sends only the peer voice and peer (in) only the origin voice.
func interpretOptions(opt *action.OptionConnect) (originOpts *interpret.Options, requested bool) {
	if opt.InterpretOriginLanguage == "" && opt.InterpretPeerLanguage == "" {
		return nil, false
	}

	originOpts = &interpret.Options{
		Language:              opt.InterpretOriginLanguage,
		PeerLanguage:          opt.InterpretPeerLanguage,
		KeepOriginalAudio:     opt.InterpretKeepOriginalAudio,
		OriginalAttenuationDB: opt.InterpretOriginalAttenuationDB,
		Provider:              opt.InterpretProvider,
		STTProvider:           opt.InterpretSTTProvider,
	}

	switch opt.InterpretSpeakers {
	case "", action.InterpretSpeakersBoth:
		originOpts.Direction = interpret.DirectionBoth
		originOpts.VoiceID = opt.InterpretOriginVoiceID
		originOpts.PeerVoiceID = opt.InterpretPeerVoiceID
	case action.InterpretSpeakersOrigin:
		originOpts.Direction = interpret.DirectionOut
		originOpts.PeerVoiceID = opt.InterpretPeerVoiceID
	case action.InterpretSpeakersPeer:
		originOpts.Direction = interpret.DirectionIn
		originOpts.VoiceID = opt.InterpretOriginVoiceID
	default:
		return &interpret.Options{}, true
	}

	return originOpts, true
}

// connectInterpretStart creates the interpretation session of the connect. It returns right away: the
// session is created in the background and a failure is only logged. The returned channel is closed
// when the creation has finished, and it is nil when the connect asks for no interpretation.
func (h *activeflowHandler) connectInterpretStart(ctx context.Context, af *activeflow.Activeflow, confbridgeID uuid.UUID, opt *action.OptionConnect) <-chan struct{} {
	originOpts, requested := interpretOptions(opt)
	if !requested {
		return nil
	}

	done := make(chan struct{})

	customerID := af.CustomerID
	activeflowID := af.ID
	originCallID := af.ReferenceID

	runInterpretAsync(func() {
		defer close(done)

		log := logrus.WithFields(logrus.Fields{
			"func":          "connectInterpretStart",
			"activeflow_id": activeflowID,
			"confbridge_id": confbridgeID,
		})

		// the request must not wait for it and its cancellation must not cancel it
		bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), interpretCreateTimeout)
		defer cancel()

		rows, err := h.reqHandler.InterpretV1InterpretCreateForConfbridge(bg, customerID, activeflowID, confbridgeID, originCallID, originOpts, nil)
		if err != nil {
			log.Errorf("Could not create the interpretation of the connect. err: %v", err)
			return
		}

		// fail closed: an interpret-manager that does not know the direction creates an out row. Stop what does not match.
		for _, row := range rows {
			if row == nil {
				continue
			}

			if row.Direction.Normalize() == originOpts.Direction.Normalize() && row.CallID == originCallID {
				continue
			}

			log.Errorf("The interpretation of the connect does not match the request. Stopping it. interpret_id: %s, direction: %s, expect_direction: %s, call_id: %s, expect_call_id: %s",
				row.ID, row.Direction.Normalize(), originOpts.Direction.Normalize(), row.CallID, originCallID)

			if _, errStop := h.reqHandler.InterpretV1InterpretStopByConfbridge(bg, confbridgeID); errStop != nil {
				log.Errorf("Could not stop the mismatched interpretation of the connect. err: %v", errStop)
			}
			return
		}
	})

	return done
}

// connectInterpretAbort ends the interpretation session of a connect that could not be set up.
// It waits for a creation that is still running (at most interpretCreateTimeout), otherwise the stop
// would find no session and the created one would stay on the failed connect.
func (h *activeflowHandler) connectInterpretAbort(ctx context.Context, confbridgeID uuid.UUID, created <-chan struct{}) {
	<-created

	if _, err := h.reqHandler.InterpretV1InterpretStopByConfbridge(ctx, confbridgeID); err != nil {
		logrus.WithFields(logrus.Fields{
			"func":          "connectInterpretAbort",
			"confbridge_id": confbridgeID,
		}).Debugf("Could not stop the interpretation of the connect. err: %v", err)
	}
}

// actionHandleInterpretStart handles interpret_start. Only the call of the activeflow is interpreted.
func (h *activeflowHandler) actionHandleInterpretStart(ctx context.Context, af *activeflow.Activeflow) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleInterpretStart",
		"activeflow_id": af.ID,
	})
	log.WithField("action", af.CurrentAction).Debugf("Executing action handle. type: %s, action_id: %s", af.CurrentAction.Type, af.CurrentAction.ID)

	if af.ReferenceType != activeflow.ReferenceTypeCall {
		log.Errorf("Unsupported reference type. reference_type: %s", af.ReferenceType)
		return nil
	}

	tmpOption, err := json.Marshal(af.CurrentAction.Option)
	if err != nil {
		return errors.Wrapf(err, "could not marshal the option. err: %v", err)
	}

	var opt action.OptionInterpretStart
	if errUnmarshal := json.Unmarshal(tmpOption, &opt); errUnmarshal != nil {
		log.Errorf("Could not unmarshal the interpret_start option. err: %v", errUnmarshal)
		return errUnmarshal
	}

	res, err := h.reqHandler.InterpretV1InterpretCreate(ctx, af.CustomerID, af.ID, af.ReferenceID, interpret.Options{
		Language:              opt.Language,
		PeerLanguage:          opt.PeerLanguage,
		KeepOriginalAudio:     opt.KeepOriginalAudio,
		OriginalAttenuationDB: opt.OriginalAttenuationDB,
		Provider:              opt.Provider,
		STTProvider:           opt.STTProvider,
		PeerVoiceID:           opt.PeerVoiceID,
		Direction:             interpret.Direction(opt.Direction),
		VoiceID:               opt.VoiceID,
	})
	if err != nil {
		log.Errorf("Could not start the interpretation. err: %v", err)
		return err
	}

	if res == nil {
		return errors.New("the interpretation start returned no interpretation")
	}

	// fail closed: an interpret-manager that does not know the direction creates an out row. Stop that row.
	if want := interpret.Direction(opt.Direction); res.Direction.Normalize() != want.Normalize() {
		log.Errorf("The interpretation does not match the requested direction. Stopping it. interpret_id: %s, direction: %s, expect_direction: %s", res.ID, res.Direction.Normalize(), want.Normalize())
		if _, errStop := h.reqHandler.InterpretV1InterpretStop(ctx, res.ID); errStop != nil {
			log.Errorf("Could not stop the mismatched interpretation. err: %v", errStop)
		}
		return errors.Errorf("the interpretation direction does not match the request. interpret_id: %s", res.ID)
	}

	log.Debugf("The interpretation has started. interpret_id: %s", res.ID)
	return nil
}

// actionHandleInterpretStop handles interpret_stop. It stops the interpretation of the call of the activeflow.
func (h *activeflowHandler) actionHandleInterpretStop(ctx context.Context, af *activeflow.Activeflow) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleInterpretStop",
		"activeflow_id": af.ID,
	})

	if af.ReferenceType != activeflow.ReferenceTypeCall {
		log.Errorf("Unsupported reference type. reference_type: %s", af.ReferenceType)
		return nil
	}

	if _, err := h.reqHandler.InterpretV1InterpretStopByCall(ctx, af.ReferenceID); err != nil {
		log.Errorf("Could not stop the interpretation. err: %v", err)
		return err
	}

	return nil
}
