package interprethandler

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"

	cmcall "monorepo/bin-call-manager/models/call"
	cmconfbridge "monorepo/bin-call-manager/models/confbridge"
	cucustomer "monorepo/bin-customer-manager/models/customer"
	tmtranscribe "monorepo/bin-transcribe-manager/models/transcribe"
	ttsstreaming "monorepo/bin-tts-manager/models/streaming"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-interpret-manager/models/interpret"
	"monorepo/bin-interpret-manager/models/language"
	"monorepo/bin-interpret-manager/pkg/cachehandler"
)

// transcribeStartTimeout is the request timeout (milliseconds) of the transcribe start.
const transcribeStartTimeout = 10000

// validateOptions validates the options and returns them with the defaults filled in.
func validateOptions(opts interpret.Options) (interpret.Options, error) {
	if !language.IsSupported(opts.OriginLanguage) {
		return opts, errInvalid("INVALID_LANGUAGE", "origin_language is not a supported language")
	}
	if !language.IsSupported(opts.PeerLanguage) {
		return opts, errInvalid("INVALID_LANGUAGE", "peer_language is not a supported language")
	}
	if opts.OriginLanguage == opts.PeerLanguage {
		return opts, errInvalid("SAME_LANGUAGE", "origin_language and peer_language must be different")
	}

	if !supportedProviders[opts.Provider] {
		return opts, errInvalid("INVALID_PROVIDER", "provider does not support realtime streaming. supported: elevenlabs, gcp, aws")
	}

	for _, v := range []struct{ voice, lang string }{{opts.OriginVoiceID, opts.OriginLanguage}, {opts.PeerVoiceID, opts.PeerLanguage}} {
		if v.voice == "" {
			continue
		}
		if !reVoice.MatchString(v.voice) {
			return opts, errInvalid("INVALID_VOICE", "voice id has invalid characters or length")
		}
		// the voice names of gcp start with the language of the voice
		if opts.Provider == "gcp" && !strings.HasPrefix(v.voice, v.lang+"-") {
			return opts, errInvalid("INVALID_VOICE", "the gcp voice does not match the language of the side")
		}
	}

	if opts.KeepOriginalAudio {
		if opts.OriginalAttenuationDB == 0 {
			opts.OriginalAttenuationDB = defaultAttenuationDB
		}
		if opts.OriginalAttenuationDB < minAttenuationDB || opts.OriginalAttenuationDB > maxAttenuationDB {
			return opts, errInvalid("INVALID_ATTENUATION", fmt.Sprintf("original_attenuation_db must be between %d and %d", minAttenuationDB, maxAttenuationDB))
		}
	} else {
		opts.OriginalAttenuationDB = 0
	}

	return opts, nil
}

// rxGain returns the value of VOLUME(RX) that the speaker call gets: a negative value divides.
// The delete mode divides by 10000 (-80 dB), the keep mode divides by 10^(db/20).
func rxGain(i *interpret.Interpret) float64 {
	if !i.KeepOriginalAudio {
		return -deleteDivisor
	}

	return -math.Round(math.Pow(10, float64(i.OriginalAttenuationDB)/20))
}

// pair is the resolved two party call of a connect confbridge.
type pair struct {
	origin     *cmcall.Call
	peer       *cmcall.Call
	confbridge *cmconfbridge.Confbridge
}

// joinedCallIDs returns the distinct call ids that are joined to the confbridge, sorted.
func joinedCallIDs(cb *cmconfbridge.Confbridge) []uuid.UUID {
	seen := map[uuid.UUID]bool{}
	res := []uuid.UUID{}
	for _, id := range cb.ChannelCallIDs {
		if id == uuid.Nil || seen[id] {
			continue
		}
		seen[id] = true
		res = append(res, id)
	}
	sort.Slice(res, func(a, b int) bool { return res[a].String() < res[b].String() })

	return res
}

// lookupError maps a failed lookup of a call or a confbridge. Only a missing resource is a not found: any other
// failure is a transient error of the call-manager and must not be taken as a gone call.
func lookupError(err error, reason string, message string) error {
	if isNotFound(err) {
		return errNotFound(reason, message)
	}

	return fmt.Errorf("could not look up the call: %w", err)
}

// resolvePair resolves the two party call of the origin call. ready is false when the calls
// are not yet in the state to be interpreted, with the reason in notReady.
func (h *interpretHandler) resolvePair(ctx context.Context, customerID uuid.UUID, originCallID uuid.UUID) (res *pair, notReady string, err error) {
	origin, err := h.reqHandler.CallV1CallGet(ctx, originCallID)
	if err != nil {
		return nil, "", lookupError(err, "CALL_NOT_FOUND", "the call does not exist")
	}
	if origin.CustomerID != customerID {
		return nil, "", errNotFound("CALL_NOT_FOUND", "the call does not exist")
	}
	if origin.Status != cmcall.StatusProgressing {
		return nil, "the call is not progressing", nil
	}
	if origin.ConfbridgeID == uuid.Nil {
		return nil, "the call is not joined to a confbridge", nil
	}

	cb, err := h.reqHandler.CallV1ConfbridgeGet(ctx, origin.ConfbridgeID)
	if err != nil {
		return nil, "", lookupError(err, "CONFBRIDGE_NOT_FOUND", "the confbridge of the call does not exist")
	}
	if cb.Type != cmconfbridge.TypeConnect {
		return nil, "", errPrecondition("NOT_TWO_PARTY", "only a two party connect call can be interpreted")
	}
	if cb.Status != cmconfbridge.StatusProgressing {
		return nil, "the confbridge is not progressing", nil
	}

	ids := joinedCallIDs(cb)
	if len(ids) != 2 {
		return nil, "the confbridge does not have exactly two calls", nil
	}

	var peerID uuid.UUID
	switch originCallID {
	case ids[0]:
		peerID = ids[1]
	case ids[1]:
		peerID = ids[0]
	default:
		return nil, "the call is not joined to its confbridge", nil
	}

	peer, err := h.reqHandler.CallV1CallGet(ctx, peerID)
	if err != nil {
		return nil, "", lookupError(err, "CALL_NOT_FOUND", "the connected call does not exist")
	}
	if peer.CustomerID != customerID {
		return nil, "", errPrecondition("NOT_TWO_PARTY", "the connected call belongs to another customer")
	}
	if peer.Status != cmcall.StatusProgressing {
		return nil, "the connected call is not progressing", nil
	}

	return &pair{origin: origin, peer: peer, confbridge: cb}, "", nil
}

// Create starts an interpretation on an already connected call.
func (h *interpretHandler) Create(ctx context.Context, customerID uuid.UUID, activeflowID uuid.UUID, callID uuid.UUID, opts interpret.Options) (*interpret.Interpret, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "Create",
		"customer_id": customerID,
		"call_id":     callID,
	})

	if !h.keyConfigured() {
		return nil, errUnavailable("TRANSLATE_NOT_CONFIGURED", "the translation provider is not configured")
	}

	opts, err := validateOptions(opts)
	if err != nil {
		return nil, err
	}

	p, notReady, err := h.resolvePair(ctx, customerID, callID)
	if err != nil {
		return nil, err
	}
	if notReady != "" {
		return nil, errPrecondition("CALL_NOT_READY", notReady)
	}

	if errLimit := h.checkLimit(ctx, customerID); errLimit != nil {
		return nil, errLimit
	}

	row := h.newRow(customerID, activeflowID, p.confbridge.ID, callID, opts)
	row.PeerCallID = p.peer.ID

	if errReserve := h.reserve(ctx, row, p.peer.ID); errReserve != nil {
		return nil, errReserve
	}

	if errCreate := h.db.InterpretCreate(ctx, row); errCreate != nil {
		log.Errorf("Could not create the interpret. err: %v", errCreate)
		h.release(ctx, row)
		return nil, fmt.Errorf("could not create the interpret: %w", errCreate)
	}

	res, err := h.tryPromote(ctx, row.ID)
	if err != nil {
		return nil, err
	}
	if res.Status != interpret.StatusProgressing {
		// the caller is told that it failed, so the session must not start later on its own
		if res.Status == interpret.StatusInitiating || res.Status == interpret.StatusStarting {
			if _, errEnd := h.endAndCleanup(ctx, res.ID, interpret.EndReasonStartFailed, "the calls were not ready", true); errEnd != nil {
				log.Errorf("Could not end the interpret that could not be started. err: %v", errEnd)
			}
		}
		return nil, errUnavailable("START_FAILED", "the interpretation could not be started")
	}

	return res, nil
}

// CreateForConfbridge creates the session of a connect that is being set up.
func (h *interpretHandler) CreateForConfbridge(ctx context.Context, customerID uuid.UUID, activeflowID uuid.UUID, confbridgeID uuid.UUID, originCallID uuid.UUID, opts interpret.Options) (*interpret.Interpret, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "CreateForConfbridge",
		"customer_id":   customerID,
		"confbridge_id": confbridgeID,
	})

	normalized, errValidate := validateOptions(opts)
	if errValidate == nil && !h.keyConfigured() {
		errValidate = errUnavailable("TRANSLATE_NOT_CONFIGURED", "the translation provider is not configured")
	}
	if errValidate == nil {
		errValidate = h.checkLimit(ctx, customerID)
	}

	row := h.newRow(customerID, activeflowID, confbridgeID, originCallID, normalized)
	if errValidate != nil {
		// the connect continues unchanged. A failed session makes the reason visible.
		return h.createFailed(ctx, row, opts, errValidate)
	}

	if errReserve := h.reserve(ctx, row, uuid.Nil); errReserve != nil {
		return h.createFailed(ctx, row, opts, errReserve)
	}

	if errCreate := h.db.InterpretCreate(ctx, row); errCreate != nil {
		log.Errorf("Could not create the interpret. err: %v", errCreate)
		h.release(ctx, row)
		return nil, fmt.Errorf("could not create the interpret: %w", errCreate)
	}

	// the calls may already be answered when the row is created
	res, err := h.tryPromote(ctx, row.ID)
	if err != nil {
		log.Infof("Could not promote the interpret right away. err: %v", err)
		return h.db.InterpretGet(ctx, row.ID)
	}

	return res, nil
}

// createFailed stores a failed session that explains why the interpretation did not start.
func (h *interpretHandler) createFailed(ctx context.Context, row *interpret.Interpret, original interpret.Options, cause error) (*interpret.Interpret, error) {
	// keep what the caller asked for, the normalized values are not trustworthy after a validation error
	row.OriginLanguage = original.OriginLanguage
	row.PeerLanguage = original.PeerLanguage
	row.KeepOriginalAudio = original.KeepOriginalAudio
	row.OriginalAttenuationDB = original.OriginalAttenuationDB
	row.Provider = original.Provider
	row.OriginVoiceID = original.OriginVoiceID
	row.PeerVoiceID = original.PeerVoiceID

	now := h.utilHandler.TimeNow()
	row.Status = interpret.StatusFailed
	row.EndReason = interpret.EndReasonStartFailed
	row.ErrorMessage = cause.Error()
	row.TMEnd = now

	if err := h.db.InterpretCreate(ctx, row); err != nil {
		return nil, fmt.Errorf("could not create the failed interpret: %w", err)
	}

	res, err := h.db.InterpretGet(ctx, row.ID)
	if err != nil {
		return nil, err
	}
	promSessionTotal.WithLabelValues("failed").Inc()
	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, interpret.EventTypeInterpretEnded, res)

	return res, nil
}

// checkLimit returns an error when the customer has too many active sessions.
func (h *interpretHandler) checkLimit(ctx context.Context, customerID uuid.UUID) error {
	count, err := h.db.InterpretCountActiveByCustomer(ctx, customerID)
	if err != nil {
		return fmt.Errorf("could not count the active interprets: %w", err)
	}
	if count >= h.maxSessions {
		return errExhausted("TOO_MANY_SESSIONS", "the concurrent interpretation limit of the customer is reached")
	}

	return nil
}

// newRow builds a new initiating session row.
func (h *interpretHandler) newRow(customerID uuid.UUID, activeflowID uuid.UUID, confbridgeID uuid.UUID, originCallID uuid.UUID, opts interpret.Options) *interpret.Interpret {
	row := &interpret.Interpret{
		ActiveflowID: activeflowID,
		ConfbridgeID: confbridgeID,
		OriginCallID: originCallID,

		OriginLanguage:        opts.OriginLanguage,
		PeerLanguage:          opts.PeerLanguage,
		KeepOriginalAudio:     opts.KeepOriginalAudio,
		OriginalAttenuationDB: opts.OriginalAttenuationDB,
		Provider:              opts.Provider,
		OriginVoiceID:         opts.OriginVoiceID,
		PeerVoiceID:           opts.PeerVoiceID,

		Status: interpret.StatusInitiating,
	}
	row.ID = h.utilHandler.UUIDCreate()
	row.CustomerID = customerID

	return row
}

// reserve takes the call and confbridge keys of the session. A key that is already held means that the
// call (or the confbridge) already has a session. The peer call is reserved when it is known.
func (h *interpretHandler) reserve(ctx context.Context, row *interpret.Interpret, peerCallID uuid.UUID) error {
	ok, err := h.cache.CallSessionAcquire(ctx, row.OriginCallID, row.ID)
	if err != nil {
		return fmt.Errorf("could not reserve the call: %w", err)
	}
	if !ok {
		return errConflict("ALREADY_INTERPRETING", "the call already has an interpretation")
	}

	if peerCallID != uuid.Nil {
		ok, err = h.cache.CallSessionAcquire(ctx, peerCallID, row.ID)
		if err != nil || !ok {
			h.release(ctx, row)
			if err != nil {
				return fmt.Errorf("could not reserve the connected call: %w", err)
			}
			return errConflict("ALREADY_INTERPRETING", "the connected call already has an interpretation")
		}
	}

	ok, err = h.cache.ConfbridgeSessionAcquire(ctx, row.ConfbridgeID, row.ID)
	if err != nil || !ok {
		_ = h.cache.CallSessionRelease(ctx, row.OriginCallID, row.ID)
		if peerCallID != uuid.Nil {
			_ = h.cache.CallSessionRelease(ctx, peerCallID, row.ID)
		}
		if err != nil {
			return fmt.Errorf("could not reserve the confbridge: %w", err)
		}
		return errConflict("ALREADY_INTERPRETING", "the confbridge already has an interpretation")
	}

	return nil
}

// release deletes the call and confbridge keys of the session.
func (h *interpretHandler) release(ctx context.Context, row *interpret.Interpret) {
	for _, id := range []uuid.UUID{row.OriginCallID, row.PeerCallID} {
		if id != uuid.Nil {
			_ = h.cache.CallSessionRelease(ctx, id, row.ID)
		}
	}
	if row.ConfbridgeID != uuid.Nil {
		_ = h.cache.ConfbridgeSessionRelease(ctx, row.ConfbridgeID, row.ID)
	}
	_ = h.cache.FailReset(ctx, row.ID)
}

// tryPromote moves an initiating session forward when both calls are answered. It returns the
// current row. A session that is not ready is returned unchanged.
func (h *interpretHandler) tryPromote(ctx context.Context, id uuid.UUID) (*interpret.Interpret, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "tryPromote",
		"interpret_id": id,
	})

	row, err := h.db.InterpretGet(ctx, id)
	if err != nil {
		return nil, err
	}
	if row.Status != interpret.StatusInitiating {
		return row, nil
	}

	p, notReady, err := h.resolvePair(ctx, row.CustomerID, row.OriginCallID)
	if err != nil {
		if !isNotFound(err) {
			// the lookup failed: the session stays initiating, a later event or the expiry decides
			return nil, err
		}

		// a not found call at this point is a call that is gone
		log.Infof("Could not resolve the pair. err: %v", err)
		if _, errEnd := h.endAndCleanup(ctx, id, interpret.EndReasonStartFailed, "the calls are not available", true); errEnd != nil {
			return nil, errEnd
		}
		return h.db.InterpretGet(ctx, id)
	}
	if notReady != "" {
		if p == nil {
			log.Debugf("The calls are not ready. reason: %s", notReady)
			return row, nil
		}
	}
	if p == nil {
		return row, nil
	}
	if p.confbridge.ID != row.ConfbridgeID {
		return row, nil
	}

	// the peer call is reserved now. The origin call and the confbridge were reserved at the creation.
	ok, errAcquire := h.cache.CallSessionAcquire(ctx, p.peer.ID, id)
	if errAcquire != nil {
		return nil, fmt.Errorf("could not reserve the connected call: %w", errAcquire)
	}
	if !ok {
		if holder, errGet := h.cache.CallSessionGet(ctx, p.peer.ID); errGet != nil || holder != id {
			if _, errEnd := h.endAndCleanup(ctx, id, interpret.EndReasonStartFailed, "the connected call already has an interpretation", true); errEnd != nil {
				return nil, errEnd
			}
			return h.db.InterpretGet(ctx, id)
		}
	}

	won, err := h.db.InterpretStatusCAS(ctx, id, []interpret.Status{interpret.StatusInitiating}, interpret.StatusStarting, interpret.EndReasonNone, map[interpret.Field]any{
		interpret.FieldPeerCallID: p.peer.ID,
	})
	if err != nil {
		return nil, fmt.Errorf("could not move the interpret to starting: %w", err)
	}
	if !won {
		return h.db.InterpretGet(ctx, id)
	}

	row.PeerCallID = p.peer.ID
	row.Status = interpret.StatusStarting

	return h.start(ctx, row)
}

// start creates the media of a starting session: two transcribes, two speakings and the volume.
// The caller won the initiating -> starting transition and owns this step.
func (h *interpretHandler) start(ctx context.Context, row *interpret.Interpret) (*interpret.Interpret, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "start",
		"interpret_id": row.ID,
	})

	originTranscribeID := h.utilHandler.UUIDCreate()
	peerTranscribeID := h.utilHandler.UUIDCreate()
	since := h.now().UnixMilli()

	// the ids are saved before the media is created, so that every cleanup path finds them
	if err := h.db.InterpretUpdate(ctx, row.ID, map[interpret.Field]any{
		interpret.FieldOriginTranscribeID: originTranscribeID,
		interpret.FieldPeerTranscribeID:   peerTranscribeID,
	}); err != nil {
		return h.failStart(ctx, row.ID, "could not save the media ids", err)
	}
	for _, v := range []struct {
		id   uuid.UUID
		side interpret.Side
	}{{originTranscribeID, interpret.SideOrigin}, {peerTranscribeID, interpret.SidePeer}} {
		if err := h.cache.TranscribeSet(ctx, v.id, &cachehandler.TranscribeValue{
			Session: row.ID, Side: v.side, State: cachehandler.TranscribeStateActive, SinceMilli: since,
		}); err != nil {
			return h.failStart(ctx, row.ID, "could not save the media keys", err)
		}
	}

	// speech to text, one stream per call, on the audio the call sends
	for _, v := range []struct {
		id     uuid.UUID
		callID uuid.UUID
		lang   string
	}{{originTranscribeID, row.OriginCallID, row.OriginLanguage}, {peerTranscribeID, row.PeerCallID, row.PeerLanguage}} {
		if _, err := h.reqHandler.TranscribeV1TranscribeStart(ctx, v.id, cucustomer.IDInterpretManager, uuid.Nil, uuid.Nil, tmtranscribe.ReferenceTypeCall, v.callID, v.lang, tmtranscribe.DirectionIn, tmtranscribe.ProviderEmpty, transcribeStartTimeout); err != nil {
			return h.failStart(ctx, row.ID, "could not start the speech recognition", err)
		}
	}

	// text to speech, one session per call, on the audio the call receives
	for _, v := range []struct {
		callID  uuid.UUID
		lang    string
		voice   string
		fieldID interpret.Field
		fieldPD interpret.Field
	}{
		{row.OriginCallID, row.OriginLanguage, row.OriginVoiceID, interpret.FieldOriginSpeakingID, interpret.FieldOriginSpeakingPodID},
		{row.PeerCallID, row.PeerLanguage, row.PeerVoiceID, interpret.FieldPeerSpeakingID, interpret.FieldPeerSpeakingPodID},
	} {
		sp, err := h.reqHandler.TTSV1SpeakingCreate(ctx, cucustomer.IDInterpretManager, ttsstreaming.ReferenceTypeCall, v.callID, v.lang, row.Provider, v.voice, ttsstreaming.DirectionOutgoing)
		if err != nil {
			return h.failStart(ctx, row.ID, "could not start the speech synthesis", err)
		}
		if errUpdate := h.db.InterpretUpdate(ctx, row.ID, map[interpret.Field]any{v.fieldID: sp.ID, v.fieldPD: sp.PodID}); errUpdate != nil {
			// the speaking is not recorded: remove it here, the cleanup cannot find it
			_, _ = h.reqHandler.TTSV1SpeakingDelete(ctx, sp.ID)
			return h.failStart(ctx, row.ID, "could not save the media ids", errUpdate)
		}
	}

	// fence: do not touch the audio of a session that has been ended in the meantime
	cur, err := h.db.InterpretGet(ctx, row.ID)
	if err != nil {
		return h.failStart(ctx, row.ID, "could not read the interpret", err)
	}
	if cur.Status != interpret.StatusStarting {
		log.Infof("The interpret left the starting status. status: %s", cur.Status)
		if ran, errCleanup := h.cleanupRun(ctx, row.ID); errCleanup != nil {
			log.Errorf("Could not clean up. err: %v", errCleanup)
		} else if !ran {
			h.cleanupLate(ctx, row.ID)
		}
		return h.db.InterpretGet(ctx, row.ID)
	}

	// the original voice is attenuated after the spies took it, so recognition keeps the original
	gain := rxGain(cur)
	for _, callID := range []uuid.UUID{cur.OriginCallID, cur.PeerCallID} {
		if errVolume := h.reqHandler.CallV1CallVolumeSet(ctx, callID, gain); errVolume != nil {
			// fail closed: the original audio is never left unmanaged
			return h.failStart(ctx, row.ID, "could not control the original voice", errVolume)
		}
	}

	won, err := h.db.InterpretStatusCAS(ctx, row.ID, []interpret.Status{interpret.StatusStarting}, interpret.StatusProgressing, interpret.EndReasonNone, map[interpret.Field]any{
		interpret.FieldTMRotate: h.now().Add(rotationAge),
	})
	if err != nil {
		return h.failStart(ctx, row.ID, "could not move the interpret to progressing", err)
	}
	if !won {
		// ended while the volume was being set: the end may have restored the volume before it was set
		if ran, errCleanup := h.cleanupRun(ctx, row.ID); errCleanup != nil {
			log.Errorf("Could not clean up. err: %v", errCleanup)
		} else if !ran {
			h.cleanupLate(ctx, row.ID)
		}
		return h.db.InterpretGet(ctx, row.ID)
	}

	res, err := h.db.InterpretGet(ctx, row.ID)
	if err != nil {
		return nil, err
	}
	promSessionActive.Inc()
	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, interpret.EventTypeInterpretCreated, res)

	return res, nil
}

// failStart ends a session whose start failed and cleans up. The cause is logged, the message that is
// stored does not hold it.
func (h *interpretHandler) failStart(ctx context.Context, id uuid.UUID, message string, cause error) (*interpret.Interpret, error) {
	logrus.WithFields(logrus.Fields{
		"func":         "failStart",
		"interpret_id": id,
	}).Errorf("The start failed. message: %s, err: %v", message, cause)

	won, err := h.endAndCleanup(ctx, id, interpret.EndReasonStartFailed, message, true)
	if err != nil {
		return nil, err
	}
	if !won {
		// the end owns the session, what this start created after the end read the row is still ours
		h.cleanupLate(ctx, id)
	}

	return h.db.InterpretGet(ctx, id)
}
