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

// interpretOptions returns the interpretation options of the origin session and of the peer session of the
// connect option, and whether any interpretation was requested. A nil pointer means that side has no session.
//
// Both languages empty means that the connect asks for no interpretation. A single language is a request that
// the interpret-manager rejects with a failed session, so the reason stays visible. An unknown speakers value is
// a start failure too: it is sent as an origin session without languages, which the interpret-manager rejects.
func interpretOptions(opt *action.OptionConnect) (originOpts *interpret.Options, peerOpts *interpret.Options, requested bool) {
	if opt.InterpretOriginLanguage == "" && opt.InterpretPeerLanguage == "" {
		return nil, nil, false
	}

	// origin session: speaker is the call that runs the connect, the peer hears the peer voice
	origin := &interpret.Options{
		Language:              opt.InterpretOriginLanguage,
		PeerLanguage:          opt.InterpretPeerLanguage,
		KeepOriginalAudio:     opt.InterpretKeepOriginalAudio,
		OriginalAttenuationDB: opt.InterpretOriginalAttenuationDB,
		Provider:              opt.InterpretProvider,
		STTProvider:           opt.InterpretSTTProvider,
		PeerVoiceID:           opt.InterpretPeerVoiceID,
	}

	// peer session: speaker is the connected call, the origin hears the origin voice
	peer := &interpret.Options{
		Language:              opt.InterpretPeerLanguage,
		PeerLanguage:          opt.InterpretOriginLanguage,
		KeepOriginalAudio:     opt.InterpretKeepOriginalAudio,
		OriginalAttenuationDB: opt.InterpretOriginalAttenuationDB,
		Provider:              opt.InterpretProvider,
		STTProvider:           opt.InterpretSTTProvider,
		PeerVoiceID:           opt.InterpretOriginVoiceID,
	}

	switch opt.InterpretSpeakers {
	case "", action.InterpretSpeakersBoth:
		return origin, peer, true
	case action.InterpretSpeakersOrigin:
		return origin, nil, true
	case action.InterpretSpeakersPeer:
		return nil, peer, true
	default:
		return &interpret.Options{}, nil, true
	}
}

// connectInterpretStart creates the interpretation sessions of the connect. It returns right away: the
// sessions are created in the background and a failure is only logged. The returned channel is closed
// when the creation has finished, and it is nil when the connect asks for no interpretation.
func (h *activeflowHandler) connectInterpretStart(ctx context.Context, af *activeflow.Activeflow, confbridgeID uuid.UUID, opt *action.OptionConnect) <-chan struct{} {
	originOpts, peerOpts, requested := interpretOptions(opt)
	if !requested {
		return nil
	}

	done := make(chan struct{})

	customerID := af.CustomerID
	activeflowID := af.ID
	originCallID := af.ReferenceID

	runInterpretAsync(func() {
		defer close(done)

		// the request must not wait for it and its cancellation must not cancel it
		bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), interpretCreateTimeout)
		defer cancel()

		if _, err := h.reqHandler.InterpretV1InterpretCreateForConfbridge(bg, customerID, activeflowID, confbridgeID, originCallID, originOpts, peerOpts); err != nil {
			logrus.WithFields(logrus.Fields{
				"func":          "connectInterpretStart",
				"activeflow_id": activeflowID,
				"confbridge_id": confbridgeID,
			}).Errorf("Could not create the interpretation of the connect. err: %v", err)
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
	})
	if err != nil {
		log.Errorf("Could not start the interpretation. err: %v", err)
		return err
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
