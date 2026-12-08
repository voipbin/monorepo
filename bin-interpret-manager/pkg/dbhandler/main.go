package dbhandler

//go:generate mockgen -package dbhandler -destination ./mock_main.go -source main.go -build_flags=-mod=mod

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/gofrs/uuid"

	"monorepo/bin-interpret-manager/models/interpret"
	"monorepo/bin-interpret-manager/models/utterance"
)

// DBHandler is the database interface of the interpret-manager.
//
// The session state is DB truth: every transition is a compare-and-set UPDATE, and the method
// that does it returns true only for the caller that won. Nothing here is cached.
type DBHandler interface {
	// InterpretCreate inserts a new session row. TMCreate and TMUpdate are set to the current time.
	InterpretCreate(ctx context.Context, i *interpret.Interpret) error
	// InterpretGet returns the session, including a soft deleted one. It returns ErrNotFound when
	// the row does not exist.
	InterpretGet(ctx context.Context, id uuid.UUID) (*interpret.Interpret, error)
	// InterpretList returns the sessions newest first. The token is the tm_create of the last row of the previous page.
	InterpretList(ctx context.Context, size uint64, token string, filters map[interpret.Field]any) ([]*interpret.Interpret, error)
	// InterpretUpdate updates the given fields of the session and tm_update. It does not check the status,
	// use InterpretStatusCAS for a transition.
	InterpretUpdate(ctx context.Context, id uuid.UUID, fields map[interpret.Field]any) error
	// InterpretDelete soft deletes the session and its utterances (cascade) in one transaction.
	InterpretDelete(ctx context.Context, id uuid.UUID) error
	// InterpretCountActiveByCustomer counts the concurrent slots that the active (initiating, starting, progressing,
	// ending) sessions of the customer use: a both session uses two, any other session one. No session is 0.
	InterpretCountActiveByCustomer(ctx context.Context, customerID uuid.UUID) (int, error)

	// InterpretStatusCAS moves the session from one of the given statuses to the new one:
	// UPDATE ... WHERE id = ? AND status IN (from). It returns true for the caller that did it.
	// A non empty endReason is stored. The extra fields are stored in the same statement.
	// tm_update is always refreshed, tm_start is set when moving to progressing and tm_end when
	// moving to ended or failed (the extra fields win over these defaults).
	InterpretStatusCAS(ctx context.Context, id uuid.UUID, from []interpret.Status, to interpret.Status, endReason interpret.EndReason, fields map[interpret.Field]any) (bool, error)

	// InterpretRotateLease claims the transcribe rotation of one flow of a progressing session whose due column is due
	// (tm_rotate for the out flow, in_tm_rotate for the in flow, <= now) by moving that column to leaseUntil. It returns
	// true for the caller that got the lease.
	InterpretRotateLease(ctx context.Context, id uuid.UUID, flow interpret.Flow, now time.Time, leaseUntil time.Time) (bool, error)
	// InterpretRotateCommit makes the rotation of one flow visible: generation+1, the new transcribe id of the flow,
	// the old one as prev id and the next rotation time (the columns of that flow), only while the session is
	// progressing and the flow is still at the given generation. It returns false when the session left progressing
	// or another rotation won.
	InterpretRotateCommit(ctx context.Context, id uuid.UUID, flow interpret.Flow, generation int, newID uuid.UUID, prevID uuid.UUID, nextRotate time.Time) (bool, error)

	// InterpretListActiveByConfbridge returns every active (initiating, starting, progressing, ending) session of the
	// confbridge, oldest first, including unbound peer rows and soft deleted rows (their media still has to be cleaned up).
	InterpretListActiveByConfbridge(ctx context.Context, confbridgeID uuid.UUID) ([]*interpret.Interpret, error)
	// InterpretListUnboundByPeerCall returns the unbound peer rows of the peer call: status = initiating AND call_id IS NULL
	// AND peer_call_id IS NOT NULL AND language IS NOT NULL AND tm_delete IS NULL AND peer_call_id = peerCallID. It runs for every call hangup and uses the peer_call_id index.
	InterpretListUnboundByPeerCall(ctx context.Context, peerCallID uuid.UUID) ([]*interpret.Interpret, error)
	// InterpretListUnbound returns at most limit unbound peer rows (the same condition), oldest first, for the bind retry of the reaper.
	InterpretListUnbound(ctx context.Context, limit uint64) ([]*interpret.Interpret, error)
	// InterpretBindCall sets call_id of an unbound session: UPDATE ... WHERE id = ? AND call_id IS NULL AND status = initiating AND tm_delete IS NULL.
	// It returns true for the caller that did it, false when another caller bound it first or the row left initiating.
	InterpretBindCall(ctx context.Context, id uuid.UUID, callID uuid.UUID) (bool, error)

	// InterpretReapCandidates returns the sessions the reaper has to look at (at most 100 per group). A session is
	// rotate due when the rotation of any of its flows is due (tm_rotate or in_tm_rotate).
	InterpretReapCandidates(ctx context.Context, stuckBefore time.Time, rotateDue time.Time, initiatingBefore time.Time) (*interpret.ReapCandidates, error)
	// InterpretClaimStuck claims a starting or ending session whose tm_update is older than olderThan
	// by refreshing tm_update. It returns true for the only caller that got it.
	InterpretClaimStuck(ctx context.Context, id uuid.UUID, olderThan time.Time) (bool, error)

	// InterpretUsageAdd adds to the usage counters of the session.
	InterpretUsageAdd(ctx context.Context, id uuid.UUID, utterances int, translateInChars int, translateOutChars int, ttsChars int) error

	// UtteranceCreate inserts a new utterance row. TMCreate is set to the current time.
	UtteranceCreate(ctx context.Context, u *utterance.Utterance) error
	// UtteranceList returns the utterances newest first. The token is the tm_create of the last row of the previous page.
	UtteranceList(ctx context.Context, size uint64, token string, filters map[utterance.Field]any) ([]*utterance.Utterance, error)
	// UtteranceDeleteByInterpret soft deletes all the utterances of the session.
	UtteranceDeleteByInterpret(ctx context.Context, interpretID uuid.UUID) error
}

// handler is the database handler
type handler struct {
	utilHandler utilhandler.UtilHandler
	db          *sql.DB
}

// handler errors
var (
	ErrNotFound = errors.New("record not found")
)

// NewHandler creates the DBHandler
func NewHandler(db *sql.DB) DBHandler {
	return &handler{
		utilHandler: utilhandler.NewUtilHandler(),
		db:          db,
	}
}
