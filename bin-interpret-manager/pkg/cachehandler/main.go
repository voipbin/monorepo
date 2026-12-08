package cachehandler

//go:generate mockgen -package cachehandler -destination ./mock_main.go -source main.go -build_flags=-mod=mod

import (
	"context"
	"errors"
	"time"

	"github.com/go-redis/redis/v8"
	"github.com/gofrs/uuid"
)

// list of the key lifetimes
const (
	// TTLSession is the safety lifetime of the call, confbridge and transcribe keys of a session.
	// The keys are released at the end of the session, the TTL only bounds a leak.
	TTLSession = 6 * time.Hour

	// TTLLock is the lifetime of the per-direction say lock.
	TTLLock = 10 * time.Second

	// TTLSeen is how long a handled transcript id is remembered.
	TTLSeen = 30 * time.Minute

	// TTLPlayUntil is the lifetime of the estimated end of the queued audio of a speaking.
	TTLPlayUntil = 10 * time.Minute

	// TTLSpeech is the lifetime of the speech start and end time of a transcribe.
	TTLSpeech = 10 * time.Minute

	// TTLEcho is how long a translated text is remembered for the echo filter. It covers the longest
	// queue delay of the audio and the playing time of a long sentence.
	TTLEcho = 45 * time.Second

	// EchoMax is how many translated texts are remembered per call.
	EchoMax = 5

	// TTLFail is the safety lifetime of the consecutive failure counter.
	TTLFail = 6 * time.Hour
)

// ErrNotFound is returned when a key does not exist.
var ErrNotFound = errors.New("not found")

// TranscribeState is the state of a transcribe in the rotation.
type TranscribeState string

// list of the transcribe states
const (
	TranscribeStateActive   TranscribeState = "active"   // the transcribe the session listens to
	TranscribeStateRetiring TranscribeState = "retiring" // the old transcribe that is replaced by a rotation
)

// TranscribeValue is the value of interpret:transcribe:<transcribe id>.
type TranscribeValue struct {
	Session uuid.UUID       `json:"session"`
	State   TranscribeState `json:"state"`

	// SinceMilli is the time the transcribe was started (unix milliseconds). The rotation of the session is due when it is old enough.
	SinceMilli int64 `json:"since,omitempty"`
	// SwitchAtMilli is the overlap boundary H (unix milliseconds) of a rotation. The retiring transcribe is used up to H and
	// its successor after H. Zero when the transcribe was never part of a rotation.
	SwitchAtMilli int64 `json:"switch_at,omitempty"`
}

type handler struct {
	Addr     string
	Password string
	DB       int

	Cache *redis.Client
}

// CacheHandler is the cache interface. The cache holds helper keys only: the database is the truth
// and every key can be rebuilt from it.
type CacheHandler interface {
	Connect() error

	// CallSessionAcquire sets interpret:call:<call id> to the session id. It returns true when the key was
	// free or already holds the same session id (the TTL is refreshed), and false when the call has another
	// session, which is the race free "call already has a session" check.
	CallSessionAcquire(ctx context.Context, callID uuid.UUID, interpretID uuid.UUID) (bool, error)
	// CallSessionGet returns the session id of the call, or ErrNotFound.
	CallSessionGet(ctx context.Context, callID uuid.UUID) (uuid.UUID, error)
	// CallSessionRelease deletes the key only while it still holds the given session id.
	CallSessionRelease(ctx context.Context, callID uuid.UUID, interpretID uuid.UUID) error

	// ConfbridgeSetAdd adds the session id to the set interpret:confbridge_set:<confbridge id> and renews the lifetime
	// of the set (TTLSession) in one atomic step. Adding a member that is already in the set only renews the lifetime.
	ConfbridgeSetAdd(ctx context.Context, confbridgeID uuid.UUID, interpretID uuid.UUID) error
	// ConfbridgeSetRemove removes the session id from the set. The other members stay. A missing key or member is no error.
	ConfbridgeSetRemove(ctx context.Context, confbridgeID uuid.UUID, interpretID uuid.UUID) error
	// ConfbridgeSetMembers returns the session ids of the set. A missing key is an empty list, no error.
	ConfbridgeSetMembers(ctx context.Context, confbridgeID uuid.UUID) ([]uuid.UUID, error)

	// TranscribeSet writes interpret:transcribe:<transcribe id> (it overwrites, a rotation switches active to retiring).
	TranscribeSet(ctx context.Context, transcribeID uuid.UUID, value *TranscribeValue) error
	// TranscribeGet returns the value, or ErrNotFound.
	TranscribeGet(ctx context.Context, transcribeID uuid.UUID) (*TranscribeValue, error)
	// TranscribeDelete deletes the key.
	TranscribeDelete(ctx context.Context, transcribeID uuid.UUID) error

	// TranscribeInSet, TranscribeInGet and TranscribeInDelete are TranscribeSet, TranscribeGet and TranscribeDelete
	// for the transcribe of the in flow: they use interpret:transcribe_in:<transcribe id>.
	TranscribeInSet(ctx context.Context, transcribeID uuid.UUID, value *TranscribeValue) error
	TranscribeInGet(ctx context.Context, transcribeID uuid.UUID) (*TranscribeValue, error)
	TranscribeInDelete(ctx context.Context, transcribeID uuid.UUID) error

	// ConfbridgeSetDirAdd, ConfbridgeSetDirRemove and ConfbridgeSetDirMembers are the ConfbridgeSet functions of the in and
	// both sessions: they use interpret:confbridge_set_dir:<confbridge id>, so that a replica of the previous image, which
	// reads only interpret:confbridge_set:<confbridge id>, never handles them.
	ConfbridgeSetDirAdd(ctx context.Context, confbridgeID uuid.UUID, interpretID uuid.UUID) error
	ConfbridgeSetDirRemove(ctx context.Context, confbridgeID uuid.UUID, interpretID uuid.UUID) error
	ConfbridgeSetDirMembers(ctx context.Context, confbridgeID uuid.UUID) ([]uuid.UUID, error)

	// FlowSessionAcquire sets interpret:flow:<speaker call id>:<listener call id> to the session id (the id only) for the
	// double interpretation check of one voice flow. It returns true when the key was free or already holds the same
	// session id (the TTL is refreshed), false when another session holds it.
	FlowSessionAcquire(ctx context.Context, speakerCallID uuid.UUID, listenerCallID uuid.UUID, interpretID uuid.UUID) (bool, error)
	// FlowSessionGet returns the session id of the flow, or ErrNotFound.
	FlowSessionGet(ctx context.Context, speakerCallID uuid.UUID, listenerCallID uuid.UUID) (uuid.UUID, error)
	// FlowSessionAge returns TTLSession minus the remaining lifetime of the key, or ErrNotFound when the key does not
	// exist (the caller acquires again). A key without a lifetime is TTLSession.
	FlowSessionAge(ctx context.Context, speakerCallID uuid.UUID, listenerCallID uuid.UUID) (time.Duration, error)
	// FlowSessionRelease deletes the key only while it still holds the given session id.
	FlowSessionRelease(ctx context.Context, speakerCallID uuid.UUID, listenerCallID uuid.UUID, interpretID uuid.UUID) error

	// TranscriptMarkSeen sets interpret:seen:<transcript id> with SETNX. It returns true for the first
	// caller only, so a redelivered event is skipped.
	TranscriptMarkSeen(ctx context.Context, transcriptID uuid.UUID) (bool, error)

	// LockAcquire takes interpret:lock:<speaking id> with SET NX for TTLLock. It returns the owner token and
	// true, or an empty token and false when another holder has the lock.
	LockAcquire(ctx context.Context, speakingID uuid.UUID) (string, bool, error)
	// LockRelease deletes the lock only while it still holds the token.
	LockRelease(ctx context.Context, speakingID uuid.UUID, token string) error

	// PlayUntilGet returns the estimated end of the queued audio of the speaking. A missing key is the zero time, no error.
	PlayUntilGet(ctx context.Context, speakingID uuid.UUID) (time.Time, error)
	// PlayUntilSet stores the estimated end of the queued audio with TTLPlayUntil.
	PlayUntilSet(ctx context.Context, speakingID uuid.UUID, until time.Time) error

	// FailIncr increments interpret:fail:<session id> and returns the new count.
	FailIncr(ctx context.Context, interpretID uuid.UUID) (int64, error)
	// FailReset deletes the counter.
	FailReset(ctx context.Context, interpretID uuid.UUID) error

	// SpeechStartSet and SpeechEndSet store the latest speech start and end time of the transcribe in interpret:speech:<transcribe id>.
	SpeechStartSet(ctx context.Context, transcribeID uuid.UUID, t time.Time) error
	SpeechEndSet(ctx context.Context, transcribeID uuid.UUID, t time.Time) error
	// SpeechGet returns the stored times. A time that was not seen is nil.
	SpeechGet(ctx context.Context, transcribeID uuid.UUID) (start *time.Time, end *time.Time, err error)

	// EchoPush remembers a translated text that was played to the call, for the echo filter.
	EchoPush(ctx context.Context, callID uuid.UUID, text string) error
	// EchoRecent returns the texts played to the call within TTLEcho (at most EchoMax).
	EchoRecent(ctx context.Context, callID uuid.UUID) ([]string, error)

	// SweepLockAcquire takes interpret:sweep with SET NX for the given duration. It returns true for one replica only.
	SweepLockAcquire(ctx context.Context, ttl time.Duration) (bool, error)
}

// NewHandler creates CacheHandler
func NewHandler(addr string, password string, db int) CacheHandler {
	cache := redis.NewClient(&redis.Options{
		Addr:     addr,
		Password: password,
		DB:       db,
	})

	return &handler{
		Addr:     addr,
		Password: password,
		DB:       db,
		Cache:    cache,
	}
}

// Connect connects to the cache server
func (h *handler) Connect() error {
	if _, err := h.Cache.Ping(context.Background()).Result(); err != nil {
		return err
	}

	return nil
}
