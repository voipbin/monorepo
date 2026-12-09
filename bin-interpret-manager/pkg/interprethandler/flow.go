package interprethandler

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	tmtranscribe "monorepo/bin-transcribe-manager/models/transcribe"
	ttsstreaming "monorepo/bin-tts-manager/models/streaming"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-interpret-manager/models/interpret"
	"monorepo/bin-interpret-manager/pkg/cachehandler"
	"monorepo/bin-interpret-manager/pkg/dbhandler"
)

// flowStaleAge is how old the key of a flow must be before it is taken over from a holder that has no row. The
// holder of a new key has no row for a few milliseconds (the keys are taken before the row is inserted), so a
// younger key is a live holder. An older one is the leftover of a crash between the two steps.
const flowStaleAge = 60 * time.Second

// legacyListSize is the most rows of the peer call that the legacy fallback looks at.
const legacyListSize = 100

// flow is one voice flow of a session row, from the point of view of the requested call (row.CallID). The out
// flow carries the speech of the call to the peer, the in flow carries the speech of the peer to the call. Both
// flows only ever touch the requested call: the peer call is data (a name of the flow and of the echo cache).
type flow struct {
	kind interpret.Flow

	speakerCallID  uuid.UUID
	listenerCallID uuid.UUID
	speakerLang    string // the language of the speech that the flow recognizes
	listenerLang   string // the language that the listener hears
	voiceID        string // the voice of the speech synthesis. empty is the default of the provider

	transcribeID     uuid.UUID
	prevTranscribeID uuid.UUID
	generation       int
	tmRotate         *time.Time
	speakingID       uuid.UUID
	speakingPodID    string

	// the database fields of the media of the flow
	fieldTranscribeID     interpret.Field
	fieldPrevTranscribeID interpret.Field
	fieldSpeakingID       interpret.Field
	fieldSpeakingPodID    interpret.Field
	fieldTMRotate         interpret.Field
}

// flowOf returns the flow of the row.
func flowOf(row *interpret.Interpret, kind interpret.Flow) flow {
	if kind == interpret.FlowIn {
		return flow{
			kind: interpret.FlowIn,

			speakerCallID:  row.PeerCallID,
			listenerCallID: row.CallID,
			speakerLang:    row.PeerLanguage,
			listenerLang:   row.Language,
			voiceID:        row.VoiceID,

			transcribeID:     row.InTranscribeID,
			prevTranscribeID: row.InPrevTranscribeID,
			generation:       row.InTranscribeGeneration,
			tmRotate:         row.InTMRotate,
			speakingID:       row.InSpeakingID,
			speakingPodID:    row.InSpeakingPodID,

			fieldTranscribeID:     interpret.FieldInTranscribeID,
			fieldPrevTranscribeID: interpret.FieldInPrevTranscribeID,
			fieldSpeakingID:       interpret.FieldInSpeakingID,
			fieldSpeakingPodID:    interpret.FieldInSpeakingPodID,
			fieldTMRotate:         interpret.FieldInTMRotate,
		}
	}

	return flow{
		kind: interpret.FlowOut,

		speakerCallID:  row.CallID,
		listenerCallID: row.PeerCallID,
		speakerLang:    row.Language,
		listenerLang:   row.PeerLanguage,
		voiceID:        row.PeerVoiceID,

		transcribeID:     row.TranscribeID,
		prevTranscribeID: row.PrevTranscribeID,
		generation:       row.TranscribeGeneration,
		tmRotate:         row.TMRotate,
		speakingID:       row.SpeakingID,
		speakingPodID:    row.SpeakingPodID,

		fieldTranscribeID:     interpret.FieldTranscribeID,
		fieldPrevTranscribeID: interpret.FieldPrevTranscribeID,
		fieldSpeakingID:       interpret.FieldSpeakingID,
		fieldSpeakingPodID:    interpret.FieldSpeakingPodID,
		fieldTMRotate:         interpret.FieldTMRotate,
	}
}

// flowsOf returns the flows of the row, out first. A row of the previous image has no direction and an unknown
// direction (which a stored row never has) has no flow: both are the out flow, the behavior that every old row has.
func flowsOf(row *interpret.Interpret) []flow {
	kinds := row.Direction.Flows()
	if len(kinds) == 0 {
		kinds = []interpret.Flow{interpret.FlowOut}
	}

	res := make([]flow, 0, len(kinds))
	for _, kind := range kinds {
		res = append(res, flowOf(row, kind))
	}

	return res
}

// transcribeReference returns the reference type of the speech recognition: the out flow listens to the call, the in flow
// to the join leg of the call (the audio that the peer sends into the call).
func (f flow) transcribeReference() tmtranscribe.ReferenceType {
	if f.kind == interpret.FlowIn {
		return tmtranscribe.ReferenceTypeCallJoin
	}

	return tmtranscribe.ReferenceTypeCall
}

// speakingReference returns the reference type of the speech synthesis: the out flow speaks on the join leg of the call
// (towards the confbridge), the in flow speaks on the call (towards the call only).
func (f flow) speakingReference() ttsstreaming.ReferenceType {
	if f.kind == interpret.FlowIn {
		return ttsstreaming.ReferenceTypeCall
	}

	return ttsstreaming.ReferenceTypeCallJoin
}

// flowKey is the name of a voice flow in the cache: the call that speaks and the call that listens.
type flowKey struct {
	speaker  uuid.UUID
	listener uuid.UUID
}

// flowKeysOf returns the keys of the flows of the row in the canonical order (sorted by the key string), so that
// two rows that need the same pair of keys contend on the same first key. A row that does not know both calls yet
// has no key.
func flowKeysOf(row *interpret.Interpret) []flowKey {
	if row.CallID == uuid.Nil || row.PeerCallID == uuid.Nil {
		return nil
	}

	flows := flowsOf(row)
	res := make([]flowKey, 0, len(flows))
	for _, f := range flows {
		res = append(res, flowKey{speaker: f.speakerCallID, listener: f.listenerCallID})
	}

	sort.Slice(res, func(a, b int) bool {
		if res[a].speaker != res[b].speaker {
			return res[a].speaker.String() < res[b].speaker.String()
		}

		return res[a].listener.String() < res[b].listener.String()
	})

	return res
}

// isDeletedRow returns true for a soft deleted row.
func isDeletedRow(row *interpret.Interpret) bool {
	return row.TMDelete != nil && row.TMDelete.Year() < 9000
}

// acquireFlows takes the flow keys of the row in the canonical order, and checks the sessions that were created
// before the flow keys existed. A conflict or an error releases what this call took, so a failure holds nothing.
// A row that does not know both calls yet has no key and is a success.
func (h *interpretHandler) acquireFlows(ctx context.Context, row *interpret.Interpret) error {
	keys := flowKeysOf(row)
	if len(keys) == 0 {
		return nil
	}

	taken := make([]flowKey, 0, len(keys))
	for _, k := range keys {
		if err := h.acquireFlowKey(ctx, k, row.ID); err != nil {
			h.releaseFlowKeys(ctx, row.ID, taken)
			return err
		}
		taken = append(taken, k)
	}

	if err := h.checkLegacyFlows(ctx, row, keys); err != nil {
		h.releaseFlowKeys(ctx, row.ID, taken)
		return err
	}

	return nil
}

// acquireFlowKey takes one flow key. The same session id is accepted (the lifetime is renewed). A key of a holder
// that is gone is taken over once and the acquire is tried again; a live holder is the conflict of today.
func (h *interpretHandler) acquireFlowKey(ctx context.Context, k flowKey, id uuid.UUID) error {
	for attempt := 0; attempt < 2; attempt++ {
		ok, err := h.cache.FlowSessionAcquire(ctx, k.speaker, k.listener, id)
		if err != nil {
			return fmt.Errorf("could not reserve the voice flow: %w", err)
		}
		if ok {
			return nil
		}
		if attempt == 1 {
			break
		}

		retry, err := h.takeOverStaleFlow(ctx, k)
		if err != nil {
			return err
		}
		if !retry {
			break
		}
	}

	return errConflict("ALREADY_INTERPRETING", "the voice flow of the call already has an interpretation")
}

// takeOverStaleFlow frees the key when its holder is gone and returns true when the acquire is worth another try.
// A holder with a row is stale only when the row is terminal or deleted. A holder without a row is stale only when
// the key is older than flowStaleAge. A failure to read the row is a live holder (fail closed).
func (h *interpretHandler) takeOverStaleFlow(ctx context.Context, k flowKey) (bool, error) {
	holder, err := h.cache.FlowSessionGet(ctx, k.speaker, k.listener)
	if err != nil {
		if errors.Is(err, cachehandler.ErrNotFound) {
			// the key was released meanwhile
			return true, nil
		}
		return false, fmt.Errorf("could not read the holder of the voice flow: %w", err)
	}

	row, err := h.db.InterpretGet(ctx, holder)
	switch {
	case err == nil:
		if !row.Status.IsTerminal() && !isDeletedRow(row) {
			return false, nil
		}

	case errors.Is(err, dbhandler.ErrNotFound):
		age, errAge := h.cache.FlowSessionAge(ctx, k.speaker, k.listener)
		if errors.Is(errAge, cachehandler.ErrNotFound) {
			return true, nil
		}
		if errAge != nil || age <= flowStaleAge {
			// an age that cannot be read is a live holder (fail closed)
			return false, nil //nolint:nilerr // the failure is the conflict that the caller reports
		}

	default:
		logrus.WithField("func", "takeOverStaleFlow").Errorf("Could not read the holder row. holder: %s, err: %v", holder, err)
		return false, nil
	}

	if err := h.cache.FlowSessionRelease(ctx, k.speaker, k.listener, holder); err != nil {
		return false, fmt.Errorf("could not release the stale voice flow: %w", err)
	}

	return true, nil
}

// checkLegacyFlows rejects the row when a progressing session of the peer call, created before the flow keys existed
// (or whose keys were lost), covers one of the flows of the row. The sessions come from the database, not from the
// call key, so a flushed cache does not blind the check. A session that holds all the flow keys of its own is judged
// by the keys and skipped here.
func (h *interpretHandler) checkLegacyFlows(ctx context.Context, row *interpret.Interpret, own []flowKey) error {
	rows, err := h.db.InterpretList(ctx, legacyListSize, "", map[interpret.Field]any{
		interpret.FieldCallID:  row.PeerCallID,
		interpret.FieldStatus:  interpret.StatusProgressing,
		interpret.FieldDeleted: false,
	})
	if err != nil {
		return fmt.Errorf("could not list the sessions of the peer call: %w", err)
	}

	mine := map[flowKey]bool{}
	for _, k := range own {
		mine[k] = true
	}

	for _, other := range rows {
		if other.ID == row.ID {
			continue
		}

		theirs := flowKeysOf(other)
		if h.holdsAllFlowKeys(ctx, other.ID, theirs) {
			continue
		}

		for _, k := range theirs {
			if mine[k] {
				return errConflict("ALREADY_INTERPRETING", "the voice flow of the call already has an interpretation")
			}
		}
	}

	return nil
}

// holdsAllFlowKeys returns true when the session holds every one of the keys. A key that cannot be read is not held.
func (h *interpretHandler) holdsAllFlowKeys(ctx context.Context, id uuid.UUID, keys []flowKey) bool {
	for _, k := range keys {
		holder, err := h.cache.FlowSessionGet(ctx, k.speaker, k.listener)
		if err != nil || holder != id {
			return false
		}
	}

	return true
}

// releaseFlowKeys releases the keys that the session holds. A key of another session stays.
func (h *interpretHandler) releaseFlowKeys(ctx context.Context, id uuid.UUID, keys []flowKey) {
	for _, k := range keys {
		_ = h.cache.FlowSessionRelease(ctx, k.speaker, k.listener, id)
	}
}

// confbridgeSetAdd adds the session to the event routing set of its confbridge: out sessions use the set of the
// previous image, in and both sessions the direction set that the previous image never reads.
func (h *interpretHandler) confbridgeSetAdd(ctx context.Context, row *interpret.Interpret) error {
	if row.Direction.Normalize() == interpret.DirectionOut {
		return h.cache.ConfbridgeSetAdd(ctx, row.ConfbridgeID, row.ID)
	}

	return h.cache.ConfbridgeSetDirAdd(ctx, row.ConfbridgeID, row.ID)
}

// transcribeSet writes the key of the transcribe of the flow.
func (h *interpretHandler) transcribeSet(ctx context.Context, kind interpret.Flow, id uuid.UUID, value *cachehandler.TranscribeValue) error {
	if kind == interpret.FlowIn {
		return h.cache.TranscribeInSet(ctx, id, value)
	}

	return h.cache.TranscribeSet(ctx, id, value)
}

// transcribeGet reads the key of the transcribe of the flow.
func (h *interpretHandler) transcribeGet(ctx context.Context, kind interpret.Flow, id uuid.UUID) (*cachehandler.TranscribeValue, error) {
	if kind == interpret.FlowIn {
		return h.cache.TranscribeInGet(ctx, id)
	}

	return h.cache.TranscribeGet(ctx, id)
}

// transcribeDelete deletes the key of the transcribe of the flow. An empty flow (the sweep does not know it) deletes
// the key of both flows.
func (h *interpretHandler) transcribeDelete(ctx context.Context, kind interpret.Flow, id uuid.UUID) {
	if kind != interpret.FlowIn {
		_ = h.cache.TranscribeDelete(ctx, id)
	}
	if kind != interpret.FlowOut {
		_ = h.cache.TranscribeInDelete(ctx, id)
	}
}

// setVolume sets the volume of the original voice that the flow attenuates. It only touches the requested call: the
// out flow attenuates what the call sends (VOLUME(RX) of the call channel), the in flow attenuates what the peer
// sends into the call (VOLUME(RX) of the join channel of the call).
func (h *interpretHandler) setVolume(ctx context.Context, row *interpret.Interpret, f flow, gain float64) error {
	if f.kind == interpret.FlowIn {
		return h.reqHandler.CallV1CallJoinVolumeSet(ctx, row.CallID, gain)
	}

	return h.reqHandler.CallV1CallVolumeSet(ctx, row.CallID, gain)
}

// localTTSLanguages are the base languages that the local TTS provider serves. Keep it equal to localTTSLanguages of
// bin-tts-manager/pkg/streaminghandler/resolve.go (the services do not import each other).
var localTTSLanguages = map[string]bool{"en": true, "es": true}

// baseLanguage returns the base language of a BCP47 tag: lower case, cut at the first '-' or '_'. It is the same
// normalization as baseLanguage of bin-tts-manager/pkg/streaminghandler/resolve.go.
func baseLanguage(language string) string {
	l := strings.ToLower(strings.TrimSpace(language))
	if i := strings.IndexAny(l, "-_"); i >= 0 {
		l = l[:i]
	}

	return l
}

// ttsProvider returns the text to speech provider that the speaking of the flow asks for. The requested provider
// of the row is kept, except when it is empty and the flow has no voice of its own and the listener language is
// English or Spanish: then the local provider is used. The row keeps the requested (empty) value.
func (f flow) ttsProvider(requested string) string {
	if requested != "" || f.voiceID != "" || !localTTSLanguages[baseLanguage(f.listenerLang)] {
		return requested
	}

	return string(ttsstreaming.VendorNamePiper)
}
