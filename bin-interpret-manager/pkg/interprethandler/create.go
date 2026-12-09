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
	if !language.IsSupported(opts.Language) {
		return opts, errInvalid("INVALID_LANGUAGE", "language is not a supported language")
	}
	if !language.IsSupported(opts.PeerLanguage) {
		return opts, errInvalid("INVALID_LANGUAGE", "peer_language is not a supported language")
	}
	if opts.Language == opts.PeerLanguage {
		return opts, errInvalid("SAME_LANGUAGE", "language and peer_language must be different")
	}
	if !opts.Direction.Valid() {
		return opts, errInvalid("INVALID_DIRECTION", "direction must be in, out or both")
	}
	opts.Direction = opts.Direction.Normalize()

	if !supportedProviders[opts.Provider] {
		return opts, errInvalid("INVALID_PROVIDER", "provider does not support realtime streaming. supported: elevenlabs, gcp, aws, piper")
	}
	if !supportedSTTProviders[opts.STTProvider] {
		return opts, errInvalid("INVALID_STT_PROVIDER", "stt_provider does not support realtime streaming. supported: gcp, aws, moonshine")
	}

	// the voice that the peer hears (out flow) is spoken in the peer language, the voice that the call hears (in
	// flow) in the language of the call. A voice that the direction does not use is rejected.
	if err := validateVoice(opts.PeerVoiceID, opts.Provider, opts.PeerLanguage, opts.Direction != interpret.DirectionIn, "peer_voice_id", "peer"); err != nil {
		return opts, err
	}
	if err := validateVoice(opts.VoiceID, opts.Provider, opts.Language, opts.Direction != interpret.DirectionOut, "voice_id", ""); err != nil {
		return opts, err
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

// validateVoice validates one voice id. used tells whether the direction has a flow that speaks it. The voice names
// of gcp start with the language of the voice.
func validateVoice(voice string, provider string, lang string, used bool, name string, langName string) error {
	if voice == "" {
		return nil
	}
	if !used {
		return errInvalid("INVALID_VOICE", name+" is not used by the direction")
	}
	if !reVoice.MatchString(voice) {
		return errInvalid("INVALID_VOICE", "voice id has invalid characters or length")
	}
	if provider == "gcp" && !strings.HasPrefix(voice, lang+"-") {
		if langName == "" {
			return errInvalid("INVALID_VOICE", "the gcp voice does not match the language")
		}
		return errInvalid("INVALID_VOICE", "the gcp voice does not match the "+langName+" language")
	}

	return nil
}

// rxGain returns the value of VOLUME(RX) that the session call gets: a negative value divides.
// The delete mode divides by 10000 (-80 dB), the keep mode divides by 10^(db/20).
func rxGain(i *interpret.Interpret) float64 {
	if !i.KeepOriginalAudio {
		return -deleteDivisor
	}

	return -math.Round(math.Pow(10, float64(i.OriginalAttenuationDB)/20))
}

// callContext is the resolved structure around the call of a session: the call, its confbridge and the
// other call of the two party connect. The other call is only read, never a target of a media operation.
type callContext struct {
	call       *cmcall.Call
	peerID     uuid.UUID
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

// resolveCall resolves the two party connect around the call. notReady is not empty when the calls
// are not yet in the state to be interpreted, with the reason in it.
func (h *interpretHandler) resolveCall(ctx context.Context, customerID uuid.UUID, callID uuid.UUID) (res *callContext, notReady string, err error) {
	c, err := h.reqHandler.CallV1CallGet(ctx, callID)
	if err != nil {
		return nil, "", lookupError(err, "CALL_NOT_FOUND", "the call does not exist")
	}
	if c.CustomerID != customerID {
		return nil, "", errNotFound("CALL_NOT_FOUND", "the call does not exist")
	}
	if c.Status != cmcall.StatusProgressing {
		return nil, "the call is not progressing", nil
	}
	if c.ConfbridgeID == uuid.Nil {
		return nil, "the call is not joined to a confbridge", nil
	}

	cb, err := h.reqHandler.CallV1ConfbridgeGet(ctx, c.ConfbridgeID)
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
	switch callID {
	case ids[0]:
		peerID = ids[1]
	case ids[1]:
		peerID = ids[0]
	default:
		return nil, "the call is not joined to its confbridge", nil
	}

	// read only: the structure check of the connected call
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

	return &callContext{call: c, peerID: peerID, confbridge: cb}, "", nil
}

// Create starts the interpretation of one call that is already connected.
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

	cc, notReady, err := h.resolveCall(ctx, customerID, callID)
	if err != nil {
		return nil, err
	}
	if notReady != "" {
		return nil, errPrecondition("CALL_NOT_READY", notReady)
	}

	if errLimit := h.checkLimit(ctx, customerID, opts.Direction.Weight()); errLimit != nil {
		return nil, errLimit
	}

	row := h.newRow(customerID, activeflowID, cc.confbridge.ID, callID, opts)
	row.PeerCallID = cc.peerID

	if errReserve := h.reserve(ctx, row); errReserve != nil {
		return nil, errReserve
	}

	if errCreate := h.db.InterpretCreate(ctx, row); errCreate != nil {
		log.Errorf("Could not create the interpret. err: %v", errCreate)
		h.release(ctx, row)
		return nil, fmt.Errorf("could not create the interpret: %w", errCreate)
	}

	res, err := h.tryPromote(ctx, row.ID)
	if err != nil {
		// the caller is told that it failed, so the session must not start later on its own: the row
		// is ended and the reserved keys are released
		if _, errEnd := h.endAndCleanup(ctx, row.ID, interpret.EndReasonStartFailed, "the interpretation could not be started", true); errEnd != nil {
			log.Errorf("Could not end the interpret that could not be started. err: %v", errEnd)
		}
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

// sideSpec is one side of a connect: the options of the session and the call of the row. The call of
// a peer side is not known yet, its origin call is the raw reference.
type sideSpec struct {
	opts     interpret.Options
	callID   uuid.UUID
	peerCall uuid.UUID
}

// CreateForConfbridge creates the sessions of a connect that is being set up.
func (h *interpretHandler) CreateForConfbridge(ctx context.Context, customerID uuid.UUID, activeflowID uuid.UUID, confbridgeID uuid.UUID, originCallID uuid.UUID, originOpts *interpret.Options, peerOpts *interpret.Options) ([]*interpret.Interpret, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "CreateForConfbridge",
		"customer_id":   customerID,
		"confbridge_id": confbridgeID,
	})

	sides := []sideSpec{}
	if originOpts != nil {
		sides = append(sides, sideSpec{opts: *originOpts, callID: originCallID})
	}
	if peerOpts != nil {
		// the peer row has no call until it is bound. The origin call is its raw reference.
		sides = append(sides, sideSpec{opts: *peerOpts, peerCall: originCallID})
	}
	if len(sides) == 0 {
		return []*interpret.Interpret{}, nil
	}

	// validate every side, the limit is checked for the slots of the sessions that would really be created (a both
	// session uses two)
	normalized := make([]interpret.Options, len(sides))
	causes := make([]error, len(sides))
	valid := 0
	for i, side := range sides {
		normalized[i], causes[i] = validateOptions(side.opts)
		if causes[i] == nil && !h.keyConfigured() {
			causes[i] = errUnavailable("TRANSLATE_NOT_CONFIGURED", "the translation provider is not configured")
		}
		if causes[i] == nil {
			valid += normalized[i].Direction.Weight()
		}
	}
	if valid > 0 {
		if errLimit := h.checkLimit(ctx, customerID, valid); errLimit != nil {
			for i := range causes {
				if causes[i] == nil {
					causes[i] = errLimit
				}
			}
		}
	}

	// the origin row is created first: when it fails nothing is created. When a later side fails the
	// session that exists continues.
	ids := []uuid.UUID{}
	for i, side := range sides {
		row := h.newRow(customerID, activeflowID, confbridgeID, side.callID, normalized[i])
		row.PeerCallID = side.peerCall

		created, err := h.createSide(ctx, row, side.opts, causes[i])
		if err != nil {
			if len(ids) == 0 {
				return nil, err
			}
			log.Errorf("Could not create the session of the side. err: %v", err)
			continue
		}
		ids = append(ids, created.ID)
	}

	// the calls may already be answered when the rows are created
	res := make([]*interpret.Interpret, 0, len(ids))
	for _, id := range ids {
		if errAdvance := h.advance(ctx, id); errAdvance != nil {
			log.Infof("Could not advance the interpret right away. interpret_id: %s, err: %v", id, errAdvance)
		}

		cur, err := h.db.InterpretGet(ctx, id)
		if err != nil {
			log.Errorf("Could not read the created interpret. interpret_id: %s, err: %v", id, err)
			continue
		}
		res = append(res, cur)
	}

	return res, nil
}

// createSide inserts the row of one side. A side that cannot start is stored as a failed session.
func (h *interpretHandler) createSide(ctx context.Context, row *interpret.Interpret, original interpret.Options, cause error) (*interpret.Interpret, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "createSide",
		"interpret_id": row.ID,
	})

	if cause != nil {
		// the connect continues unchanged. A failed session makes the reason visible.
		return h.createFailed(ctx, row, original, cause)
	}

	if errReserve := h.reserve(ctx, row); errReserve != nil {
		return h.createFailed(ctx, row, original, errReserve)
	}

	if errCreate := h.db.InterpretCreate(ctx, row); errCreate != nil {
		log.Errorf("Could not create the interpret. err: %v", errCreate)
		h.release(ctx, row)
		return nil, fmt.Errorf("could not create the interpret: %w", errCreate)
	}

	return row, nil
}

// createFailed stores a failed session that explains why the interpretation did not start.
func (h *interpretHandler) createFailed(ctx context.Context, row *interpret.Interpret, original interpret.Options, cause error) (*interpret.Interpret, error) {
	// keep what the caller asked for, the normalized values are not trustworthy after a validation error
	row.Language = original.Language
	row.PeerLanguage = original.PeerLanguage
	row.KeepOriginalAudio = original.KeepOriginalAudio
	row.OriginalAttenuationDB = original.OriginalAttenuationDB
	row.Provider = original.Provider
	row.STTProvider = original.STTProvider
	row.PeerVoiceID = original.PeerVoiceID
	row.VoiceID = original.VoiceID
	row.Direction = original.Direction.Normalize()

	// the row is stored as it is: a value that does not fit its column would fail the insert and hide the reason
	// that explains the failure. An unknown direction is stored as out, a voice that is not a voice id is dropped.
	if !row.Direction.Valid() {
		row.Direction = interpret.DirectionOut
	}
	if row.PeerVoiceID != "" && !reVoice.MatchString(row.PeerVoiceID) {
		row.PeerVoiceID = ""
	}
	if row.VoiceID != "" && !reVoice.MatchString(row.VoiceID) {
		row.VoiceID = ""
	}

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

// checkLimit returns an error when the customer would have too many active sessions: the active
// sessions (initiating ones included) plus the rows to create must not exceed the limit.
func (h *interpretHandler) checkLimit(ctx context.Context, customerID uuid.UUID, toCreate int) error {
	count, err := h.db.InterpretCountActiveByCustomer(ctx, customerID)
	if err != nil {
		return fmt.Errorf("could not count the active interprets: %w", err)
	}
	if count+toCreate > h.maxSessions {
		return errExhausted("TOO_MANY_SESSIONS", "the concurrent interpretation limit of the customer is reached")
	}

	return nil
}

// newRow builds a new initiating session row. callID is uuid.Nil for a peer row that is not bound yet.
func (h *interpretHandler) newRow(customerID uuid.UUID, activeflowID uuid.UUID, confbridgeID uuid.UUID, callID uuid.UUID, opts interpret.Options) *interpret.Interpret {
	row := &interpret.Interpret{
		ActiveflowID: activeflowID,
		ConfbridgeID: confbridgeID,
		CallID:       callID,

		Language:              opts.Language,
		PeerLanguage:          opts.PeerLanguage,
		KeepOriginalAudio:     opts.KeepOriginalAudio,
		OriginalAttenuationDB: opts.OriginalAttenuationDB,
		Provider:              opts.Provider,
		STTProvider:           opts.STTProvider,
		PeerVoiceID:           opts.PeerVoiceID,
		VoiceID:               opts.VoiceID,

		// always stored: an empty value would be inserted as an empty string and not as the default of the column
		Direction: opts.Direction.Normalize(),

		Status: interpret.StatusInitiating,
	}
	row.ID = h.utilHandler.UUIDCreate()
	row.CustomerID = customerID

	return row
}

// acquireCall reserves the call key of the session. A key that is held by another session means that
// the call already has a session. A key that holds this session id is allowed.
func (h *interpretHandler) acquireCall(ctx context.Context, callID uuid.UUID, interpretID uuid.UUID) error {
	ok, err := h.cache.CallSessionAcquire(ctx, callID, interpretID)
	if err != nil {
		return fmt.Errorf("could not reserve the call: %w", err)
	}
	if !ok {
		return errConflict("ALREADY_INTERPRETING", "the call already has an interpretation")
	}

	return nil
}

// reserve takes the keys of a new row: its own call key (a row without a call has none yet), the keys of its voice
// flows (a row that does not know both calls yet takes them when it does) and its place in the event routing set
// of the confbridge. It never touches the key of the other call. A failure holds nothing.
func (h *interpretHandler) reserve(ctx context.Context, row *interpret.Interpret) error {
	if row.CallID != uuid.Nil {
		if err := h.acquireCall(ctx, row.CallID, row.ID); err != nil {
			return err
		}
	}

	if err := h.acquireFlows(ctx, row); err != nil {
		if row.CallID != uuid.Nil {
			_ = h.cache.CallSessionRelease(ctx, row.CallID, row.ID)
		}
		return err
	}

	if err := h.confbridgeSetAdd(ctx, row); err != nil {
		h.releaseFlowKeys(ctx, row.ID, flowKeysOf(row))
		if row.CallID != uuid.Nil {
			_ = h.cache.CallSessionRelease(ctx, row.CallID, row.ID)
		}
		return fmt.Errorf("could not register the interpret on the confbridge: %w", err)
	}

	return nil
}

// release deletes the keys of the session: its own call key, the keys of its voice flows, its place in both
// confbridge sets and the failure counter.
func (h *interpretHandler) release(ctx context.Context, row *interpret.Interpret) {
	if row.CallID != uuid.Nil {
		_ = h.cache.CallSessionRelease(ctx, row.CallID, row.ID)
	}
	h.releaseFlowKeys(ctx, row.ID, flowKeysOf(row))
	if row.ConfbridgeID != uuid.Nil {
		_ = h.cache.ConfbridgeSetRemove(ctx, row.ConfbridgeID, row.ID)
		_ = h.cache.ConfbridgeSetDirRemove(ctx, row.ConfbridgeID, row.ID)
	}
	_ = h.cache.FailReset(ctx, row.ID)
}

// advance moves an initiating session forward: a session with a call is promoted, a peer session
// without a call is bound first. A session in another status is left alone.
func (h *interpretHandler) advance(ctx context.Context, id uuid.UUID) error {
	row, err := h.db.InterpretGet(ctx, id)
	if err != nil {
		return err
	}
	if row.Status != interpret.StatusInitiating {
		return nil
	}

	if row.CallID == uuid.Nil {
		return h.tryBind(ctx, row)
	}

	_, err = h.tryPromote(ctx, id)

	return err
}

// tryBind binds an unbound peer row to the answering call and promotes it. The answering call is the
// joined call that is not the peer call of the row, and the confbridge must be a progressing two party
// connect of the same customer. A condition that does not hold is no error: a later event or the reaper
// tries again. The order is reserve, compare-and-set, flow keys, promote.
func (h *interpretHandler) tryBind(ctx context.Context, row *interpret.Interpret) error {
	log := logrus.WithFields(logrus.Fields{
		"func":         "tryBind",
		"interpret_id": row.ID,
	})

	if row.Status != interpret.StatusInitiating || row.CallID != uuid.Nil || row.PeerCallID == uuid.Nil {
		return nil
	}

	cb, err := h.reqHandler.CallV1ConfbridgeGet(ctx, row.ConfbridgeID)
	if err != nil {
		if !isNotFound(err) {
			return fmt.Errorf("could not look up the confbridge: %w", err)
		}
		return h.failBind(ctx, row.ID, "the confbridge is not available")
	}
	if cb.Type != cmconfbridge.TypeConnect || cb.Status != cmconfbridge.StatusProgressing {
		return nil
	}

	ids := joinedCallIDs(cb)
	if len(ids) != 2 {
		return nil
	}

	target, ok, err := h.bindableTarget(ctx, row, ids)
	if err != nil || !ok {
		return err
	}

	// 1. reserve the call key. The same session id is allowed (a retry after a crash or a race).
	if reserved, errReserve := h.reserveForBind(ctx, row, target); errReserve != nil || !reserved {
		return errReserve
	}

	// 2. compare-and-set the call
	bound, err := h.db.InterpretBindCall(ctx, row.ID, target)
	if err != nil {
		_ = h.cache.CallSessionRelease(ctx, target, row.ID)
		return fmt.Errorf("could not bind the call: %w", err)
	}
	if !bound {
		h.releaseLostBind(ctx, row.ID, target)
		log.Debugf("The bind was lost. call_id: %s", target)
		return nil
	}

	// 2b. the flow keys, now that both calls of the row are known. A conflict ends the row.
	bound2 := *row
	bound2.CallID = target
	if errFlows := h.acquireFlows(ctx, &bound2); errFlows != nil {
		log.Infof("Could not reserve the voice flows of the bound interpret. err: %v", errFlows)
		return h.failBind(ctx, row.ID, "the call already has an interpretation")
	}

	// the row may have ended while the keys were taken: its cleanup has already run and did not see them
	if cur, errGet := h.db.InterpretGet(ctx, row.ID); errGet == nil && !cur.Status.IsActive() {
		h.release(ctx, cur)
		return nil
	}

	// 3. promote. A failure right after the bind ends the row at once.
	if _, errPromote := h.tryPromote(ctx, row.ID); errPromote != nil {
		log.Errorf("Could not promote the bound interpret. err: %v", errPromote)
		return h.failBind(ctx, row.ID, "the promotion after the bind failed")
	}

	return nil
}

// bindableTarget picks the call to bind (the joined call that is not the peer call of the row) and checks,
// read only, that both calls are answered, of the same customer, and that the target is in the connect.
// ok is false when a condition does not hold; that is no error.
func (h *interpretHandler) bindableTarget(ctx context.Context, row *interpret.Interpret, ids []uuid.UUID) (target uuid.UUID, ok bool, err error) {
	switch row.PeerCallID {
	case ids[0]:
		target = ids[1]
	case ids[1]:
		target = ids[0]
	default:
		return uuid.Nil, false, nil
	}

	for _, v := range []struct {
		id        uuid.UUID
		joinCheck bool
	}{{row.PeerCallID, false}, {target, true}} {
		c, errGet := h.reqHandler.CallV1CallGet(ctx, v.id)
		if errGet != nil {
			if isNotFound(errGet) {
				// a gone call is handled by the hangup rule and the expiry
				return uuid.Nil, false, nil
			}
			return uuid.Nil, false, fmt.Errorf("could not look up the call: %w", errGet)
		}
		if c.CustomerID != row.CustomerID || c.Status != cmcall.StatusProgressing {
			return uuid.Nil, false, nil
		}
		if v.joinCheck && c.ConfbridgeID != row.ConfbridgeID {
			return uuid.Nil, false, nil
		}
	}

	return target, true, nil
}

// reserveForBind reserves the call key for the row. reserved is false when the row was ended instead,
// because another session holds the call; the caller stops then.
func (h *interpretHandler) reserveForBind(ctx context.Context, row *interpret.Interpret, target uuid.UUID) (reserved bool, err error) {
	ok, err := h.cache.CallSessionAcquire(ctx, target, row.ID)
	if err != nil {
		return false, fmt.Errorf("could not reserve the call: %w", err)
	}
	if ok {
		return true, nil
	}

	holder, errGet := h.cache.CallSessionGet(ctx, target)
	if errGet != nil {
		return false, fmt.Errorf("could not read the holder of the call: %w", errGet)
	}
	if holder != row.ID {
		return false, h.failBind(ctx, row.ID, "the call already has an interpretation")
	}

	return true, nil
}

// releaseLostBind releases the key just reserved by a bind that was lost: another event bound the row
// first or the row has ended. The key is kept when a live row is bound to this very call, and when the
// row cannot be read (it may be the key of the winner; it expires by its TTL). An ended row no longer
// holds the key, so a late loser must not keep the key it just reserved.
func (h *interpretHandler) releaseLostBind(ctx context.Context, id, target uuid.UUID) {
	cur, errGet := h.db.InterpretGet(ctx, id)
	if errGet == nil && (cur.CallID != target || !cur.Status.IsActive()) {
		_ = h.cache.CallSessionRelease(ctx, target, id)
	}
}

// failBind ends a peer row that cannot be bound or promoted with start_failed.
func (h *interpretHandler) failBind(ctx context.Context, id uuid.UUID, message string) error {
	_, err := h.endAndCleanup(ctx, id, interpret.EndReasonStartFailed, message, true)

	return err
}

// tryPromote moves an initiating session that has its call forward when the calls are answered. It
// returns the current row. A session that is not ready is returned unchanged.
func (h *interpretHandler) tryPromote(ctx context.Context, id uuid.UUID) (*interpret.Interpret, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "tryPromote",
		"interpret_id": id,
	})

	row, err := h.db.InterpretGet(ctx, id)
	if err != nil {
		return nil, err
	}
	if row.Status != interpret.StatusInitiating || row.CallID == uuid.Nil {
		return row, nil
	}

	cc, notReady, err := h.resolveCall(ctx, row.CustomerID, row.CallID)
	if err != nil {
		if !isNotFound(err) {
			// the lookup failed: the session stays initiating, a later event or the expiry decides
			return nil, err
		}

		// a not found call at this point is a call that is gone
		log.Infof("Could not resolve the call. err: %v", err)
		if _, errEnd := h.endAndCleanup(ctx, id, interpret.EndReasonStartFailed, "the calls are not available", true); errEnd != nil {
			return nil, errEnd
		}
		return h.db.InterpretGet(ctx, id)
	}
	if notReady != "" || cc == nil {
		log.Debugf("The calls are not ready. reason: %s", notReady)
		return row, nil
	}
	if cc.confbridge.ID != row.ConfbridgeID {
		return row, nil
	}
	// a row that knows its peer call keeps it: it must still be the other call of the connect
	if row.PeerCallID != uuid.Nil && row.PeerCallID != cc.peerID {
		return row, nil
	}

	var fields map[interpret.Field]any
	if row.PeerCallID == uuid.Nil {
		fields = map[interpret.Field]any{interpret.FieldPeerCallID: cc.peerID}
	}
	won, err := h.db.InterpretStatusCAS(ctx, id, []interpret.Status{interpret.StatusInitiating}, interpret.StatusStarting, interpret.EndReasonNone, fields)
	if err != nil {
		return nil, fmt.Errorf("could not move the interpret to starting: %w", err)
	}
	if !won {
		return h.db.InterpretGet(ctx, id)
	}

	row.PeerCallID = cc.peerID
	row.Status = interpret.StatusStarting

	// the peer call was not known when the row was created, so its flow keys are taken now, after the transition
	// and before the media. A hangup that ended the row in between is found by the fence of the start.
	if fields != nil {
		if errFlows := h.acquireFlows(ctx, row); errFlows != nil {
			return h.failStart(ctx, id, "the call already has an interpretation", errFlows)
		}
	}
	h.warnPairMismatch(ctx, row)

	return h.start(ctx, row)
}

// warnPairMismatch logs when the session of the other call of the connect runs with a language pair
// that does not match this session. The pair is not validated against each other: both sessions run as
// configured. It only reads the session row of the other call.
func (h *interpretHandler) warnPairMismatch(ctx context.Context, row *interpret.Interpret) {
	otherID, err := h.cache.CallSessionGet(ctx, row.PeerCallID)
	if err != nil || otherID == row.ID {
		return
	}
	other, err := h.db.InterpretGet(ctx, otherID)
	if err != nil {
		return
	}
	if other.Language != row.PeerLanguage || other.PeerLanguage != row.Language {
		logrus.WithFields(logrus.Fields{
			"func":         "warnPairMismatch",
			"interpret_id": row.ID,
			"other_id":     other.ID,
		}).Warnf("The language pair of the two sessions does not match. language: %s, peer_language: %s, other_language: %s, other_peer_language: %s",
			row.Language, row.PeerLanguage, other.Language, other.PeerLanguage)
	}
}

// start creates the media of a starting session: for every flow of the row one transcribe, one speaking, and after
// all of them the volume of its own call (the out flow on the call channel, the in flow on the join channel). The
// caller won the initiating -> starting transition and owns this step. A failure of any flow fails the whole row.
func (h *interpretHandler) start(ctx context.Context, row *interpret.Interpret) (*interpret.Interpret, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "start",
		"interpret_id": row.ID,
	})

	since := h.now().UnixMilli()

	for _, f := range flowsOf(row) {
		if message, err := h.startFlowMedia(ctx, row, f, since); err != nil {
			return h.failStart(ctx, row.ID, message, err)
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

	// the original voice is attenuated after the spy took it, so recognition keeps the original
	rotate := map[interpret.Field]any{}
	for _, f := range flowsOf(cur) {
		if errVolume := h.setVolume(ctx, cur, f, rxGain(cur)); errVolume != nil {
			// fail closed: the original audio is never left unmanaged
			return h.failStart(ctx, row.ID, "could not control the original voice", errVolume)
		}
		rotate[f.fieldTMRotate] = h.now().Add(rotationAge)
	}

	// the rotation time is set for the flows that the row has only: a row without an out flow must not be rotated as out
	won, err := h.db.InterpretStatusCAS(ctx, row.ID, []interpret.Status{interpret.StatusStarting}, interpret.StatusProgressing, interpret.EndReasonNone, rotate)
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

// startFlowMedia creates the speech recognition and the speech synthesis of one flow, on the requested call only. The
// ids are saved before the media is created, so that every cleanup path finds them. The message is the reason that
// is stored when it fails.
func (h *interpretHandler) startFlowMedia(ctx context.Context, row *interpret.Interpret, f flow, sinceMilli int64) (string, error) {
	transcribeID := h.utilHandler.UUIDCreate()

	if err := h.db.InterpretUpdate(ctx, row.ID, map[interpret.Field]any{
		f.fieldTranscribeID: transcribeID,
	}); err != nil {
		return "could not save the media ids", err
	}
	if err := h.transcribeSet(ctx, f.kind, transcribeID, &cachehandler.TranscribeValue{
		Session: row.ID, State: cachehandler.TranscribeStateActive, SinceMilli: sinceMilli,
	}); err != nil {
		return "could not save the media keys", err
	}

	// speech to text on the audio that the flow listens to (the call itself for the out flow, the join leg of the
	// call for the in flow: both belong to the requested call)
	if _, err := h.reqHandler.TranscribeV1TranscribeStart(ctx, transcribeID, cucustomer.IDInterpretManager, uuid.Nil, uuid.Nil, f.transcribeReference(), row.CallID, f.speakerLang, tmtranscribe.DirectionIn, tmtranscribe.Provider(row.STTProvider), transcribeStartTimeout); err != nil {
		return "could not start the speech recognition", err
	}

	// text to speech towards the listener: on the join leg of the call for the out flow (the peer hears it), on the call
	// for the in flow (the call hears it)
	sp, err := h.reqHandler.TTSV1SpeakingCreate(ctx, cucustomer.IDInterpretManager, f.speakingReference(), row.CallID, f.listenerLang, f.ttsProvider(row.Provider), f.voiceID, ttsstreaming.DirectionOutgoing)
	if err != nil {
		return "could not start the speech synthesis", err
	}
	if errUpdate := h.db.InterpretUpdate(ctx, row.ID, map[interpret.Field]any{
		f.fieldSpeakingID:    sp.ID,
		f.fieldSpeakingPodID: sp.PodID,
	}); errUpdate != nil {
		// the speaking is not recorded: remove it here, the cleanup cannot find it
		_, _ = h.reqHandler.TTSV1SpeakingDelete(ctx, sp.ID)
		return "could not save the media ids", errUpdate
	}

	return "", nil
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
