package aicallhandler

import (
	"context"
	"encoding/json"
	"fmt"
	"monorepo/bin-ai-manager/internal/config"
	"monorepo/bin-ai-manager/models/ai"
	"monorepo/bin-ai-manager/models/aicall"
	"monorepo/bin-ai-manager/models/message"
	"monorepo/bin-ai-manager/models/team"
	"monorepo/bin-ai-manager/pkg/dbhandler"
	"monorepo/bin-ai-manager/pkg/messagehandler"
	cmconfbridge "monorepo/bin-call-manager/models/confbridge"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	commondatabasehandler "monorepo/bin-common-handler/pkg/databasehandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	cmcustomer "monorepo/bin-customer-manager/models/customer"
	pmpipecatcall "monorepo/bin-pipecat-manager/models/pipecatcall"
	"time"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
)

// resolveTeamMemberAI looks up a team member by memberID, falling back to
// the team's StartMemberID when the requested member is not found.
// Returns the member's AI config and the matched member ID.
func (h *aicallHandler) resolveTeamMemberAI(ctx context.Context, t *team.Team, memberID uuid.UUID) (*ai.AI, uuid.UUID, error) {
	// try to find the requested member first
	for _, m := range t.Members {
		if m.ID == memberID {
			a, err := h.aiHandler.Get(ctx, m.AIID)
			if err != nil {
				return nil, uuid.Nil, errors.Wrapf(err, "could not get ai info for team member. ai_id: %s, member_id: %s", m.AIID, m.ID)
			}
			return a, m.ID, nil
		}
	}

	// fallback: find the start member
	for _, m := range t.Members {
		if m.ID == t.StartMemberID {
			a, err := h.aiHandler.Get(ctx, m.AIID)
			if err != nil {
				return nil, uuid.Nil, errors.Wrapf(err, "could not get ai info for team start member. ai_id: %s, member_id: %s", m.AIID, m.ID)
			}
			return a, m.ID, nil
		}
	}

	return nil, uuid.Nil, fmt.Errorf("could not find member or start member in team. team_id: %s, member_id: %s, start_member_id: %s", t.ID, memberID, t.StartMemberID)
}

// resolveAI resolves the AI config based on the assistance type.
// For AssistanceTypeAI, it fetches the AI directly.
// For AssistanceTypeTeam, it fetches the team, finds the start member, and fetches that member's AI config.
// Returns the AI config, the team parameter (nil for non-team types), and any error.
func (h *aicallHandler) resolveAI(ctx context.Context, assistanceType aicall.AssistanceType, assistanceID uuid.UUID) (*ai.AI, map[string]any, uuid.UUID, error) {
	switch assistanceType {
	case aicall.AssistanceTypeAI:
		c, err := h.aiHandler.Get(ctx, assistanceID)
		if err != nil {
			return nil, nil, uuid.Nil, errors.Wrapf(err, "could not get ai info. ai_id: %s", assistanceID)
		}
		return c, nil, uuid.Nil, nil

	case aicall.AssistanceTypeTeam:
		t, err := h.teamHandler.Get(ctx, assistanceID)
		if err != nil {
			return nil, nil, uuid.Nil, errors.Wrapf(err, "could not get team info. team_id: %s", assistanceID)
		}

		a, memberID, err := h.resolveTeamMemberAI(ctx, t, t.StartMemberID)
		if err != nil {
			return nil, nil, uuid.Nil, err
		}
		return a, t.Parameter, memberID, nil

	default:
		return nil, nil, uuid.Nil, fmt.Errorf("unsupported assistance type: %s", assistanceType)
	}
}

// resolveAIForTeam fetches all team members' AI configs, keyed by member UUID.
// Partial-failure: if individual member AI fetches fail, logs a warning and returns the partial map.
// Only a teamHandler.Get failure is fatal.
func (h *aicallHandler) resolveAIForTeam(ctx context.Context, teamID uuid.UUID) (map[uuid.UUID]*ai.AI, error) { //nolint:contextcheck // member AI fetches are decoupled from the caller's deadline on purpose, see the comment in the body
	t, err := h.teamHandler.Get(ctx, teamID)
	if err != nil {
		return nil, errors.Wrapf(err, "could not get team for resolveAIForTeam. team_id: %s", teamID)
	}

	type memberResult struct {
		memberID uuid.UUID
		ai       *ai.AI
		err      error
	}

	// Decouple from the caller's deadline: member AI fetches are best-effort for
	// snapshot observability and must not all fail when the outer RPC times out.
	fetchCtx, fetchCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer fetchCancel()

	ch := make(chan memberResult, len(t.Members))
	for _, m := range t.Members {
		go func(m team.Member) {
			a, errGet := h.aiHandler.Get(fetchCtx, m.AIID)
			ch <- memberResult{memberID: m.ID, ai: a, err: errGet}
		}(m)
	}

	res := make(map[uuid.UUID]*ai.AI, len(t.Members))
	for range t.Members {
		r := <-ch
		if r.err != nil {
			logrus.WithField("func", "resolveAIForTeam").
				Warnf("Could not get AI for team member — skipping. member_id: %s, err: %v", r.memberID, r.err)
			continue
		}
		res[r.memberID] = r.ai
	}

	return res, nil
}

// buildPromptSnapshots constructs the []PromptSnapshot to store in AIcall.Metadata at call start.
// For AssistanceTypeAI: one snapshot for the single AI config.
// For AssistanceTypeTeam: one snapshot per team member (partial-failure-tolerant via resolveAIForTeam).
// The returned bool is the auto-audit flag: true if any participating AI has AutoAICallAuditEnabled set.
func (h *aicallHandler) buildPromptSnapshots(ctx context.Context, a *ai.AI, assistanceType aicall.AssistanceType, assistanceID uuid.UUID, activeflowID uuid.UUID) ([]aicall.PromptSnapshot, bool) {
	switch assistanceType {
	case aicall.AssistanceTypeAI:
		substituted := h.getInitPrompt(ctx, a, activeflowID)
		return []aicall.PromptSnapshot{
			{
				AIID:            a.ID,
				PromptHistoryID: a.CurrentPromptHistoryID,
				Prompt:          substituted,
			},
		}, a.AutoAICallAuditEnabled

	case aicall.AssistanceTypeTeam:
		memberAIs, err := h.resolveAIForTeam(ctx, assistanceID)
		if err != nil {
			logrus.WithField("func", "buildPromptSnapshots").
				Errorf("Could not resolve team AIs — storing empty snapshots. err: %v", err)
			return []aicall.PromptSnapshot{}, false
		}
		snapshots := make([]aicall.PromptSnapshot, 0, len(memberAIs))
		autoAudit := false
		for memberID, memberAI := range memberAIs {
			if memberAI.AutoAICallAuditEnabled {
				autoAudit = true
			}
			substituted := h.getInitPrompt(ctx, memberAI, activeflowID)
			snapshots = append(snapshots, aicall.PromptSnapshot{
				AIID:            memberAI.ID,
				PromptHistoryID: memberAI.CurrentPromptHistoryID,
				Prompt:          substituted,
				MemberID:        memberID,
			})
		}
		return snapshots, autoAudit

	default:
		return []aicall.PromptSnapshot{}, false
	}
}

func (h *aicallHandler) Start(
	ctx context.Context,
	// id pins the new aicall's primary key. uuid.Nil means "generate one",
	// which is what every caller except the direct-token path passes. The
	// direct path pins it so the row that gets created is the one the token is
	// already bound to.
	id uuid.UUID,
	assistanceType aicall.AssistanceType,
	assistanceID uuid.UUID,
	activeflowID uuid.UUID,
	referenceType aicall.ReferenceType,
	referenceID uuid.UUID,
) (*aicall.AIcall, error) {

	// resolve AI config based on assistance type
	c, teamParameter, currentMemberID, err := h.resolveAI(ctx, assistanceType, assistanceID)
	if err != nil {
		return nil, errors.Wrap(err, "could not resolve ai config")
	}

	// The branches assign rather than return directly so the duplicate
	// classification below can inspect the result. Returning from each arm
	// would leave nowhere to hook it.
	var res *aicall.AIcall
	switch referenceType {
	case aicall.ReferenceTypeCall:
		res, err = h.startReferenceTypeCall(ctx, id, c, assistanceType, assistanceID, activeflowID, referenceID, teamParameter, currentMemberID)

	case aicall.ReferenceTypeConversation:
		res, err = h.startReferenceTypeConversation(ctx, id, c, assistanceType, assistanceID, activeflowID, referenceID, teamParameter, currentMemberID)

	case aicall.ReferenceTypeContactCase:
		res, err = h.startReferenceTypeContactCase(ctx, id, c, assistanceType, assistanceID, activeflowID, referenceID, teamParameter, currentMemberID)

	case aicall.ReferenceTypeNone:
		res, err = h.startReferenceTypeNone(ctx, id, c, assistanceType, assistanceID, activeflowID, teamParameter, currentMemberID)

	default:
		return nil, fmt.Errorf("unsupported reference type")
	}

	if err != nil {
		// A duplicate on a caller-specified id means the token's assignment is
		// already spent. The reference-type condition is what makes this a
		// safe discriminator rather than a guess: with ReferenceTypeNone the
		// reference_id is uuid.Nil, which NULLs the generated
		// active_reference_key, so the primary key is the only constraint on
		// ai_aicalls that can collide. Without it, a future caller that pinned
		// an id on a contact_case would get a uq_aicall_active_reference_key
		// violation misreported as an id collision.
		//
		// Note this classifies any duplicate from the whole start path, not
		// just the aicall insert. Later inserts on that path (init messages)
		// use freshly minted ids against tables with no unique index beyond
		// their own primary key, so a duplicate from them is unreachable in
		// practice rather than merely unlikely.
		//
		// The sentinel does not wrap err: wrapping would preserve the
		// "Duplicate entry" text and IsErrDuplicate would match it again in
		// startReferenceTypeContactCase's retry loop, which is exactly where it
		// must not be swallowed.
		if id != uuid.Nil && referenceType == aicall.ReferenceTypeNone && dbhandler.IsErrDuplicate(err) {
			return nil, cerrors.AlreadyExists(
				commonoutline.ServiceNameAIManager,
				"AICALL_ID_ALREADY_EXISTS",
				"The requested aicall id is already in use.",
			)
		}
		return nil, err
	}

	return res, nil
}

// startReferenceTypeCall starts a new aicall with reference type call
func (h *aicallHandler) startReferenceTypeCall(
	ctx context.Context,
	id uuid.UUID,
	a *ai.AI,
	assistanceType aicall.AssistanceType,
	assistanceID uuid.UUID,
	activeflowID uuid.UUID,
	referenceID uuid.UUID,
	teamParameter map[string]any,
	currentMemberID uuid.UUID,
) (*aicall.AIcall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "startReferenceTypeCall",
		"ai_id":         a.ID,
		"activeflow_id": activeflowID,
	})
	log.Debugf("Starting a new aicall")

	cb, err := h.reqHandler.CallV1ConfbridgeCreate(ctx, cmcustomer.IDAIManager, activeflowID, cmconfbridge.ReferenceTypeAI, a.ID, cmconfbridge.TypeConference)
	if err != nil {
		log.Errorf("Could not create confbridge. err: %v", err)
		return nil, errors.Wrap(err, "Could not create confbridge")
	}

	// start ai call
	res, err := h.startAIcallByRealtime(ctx, id, a, assistanceType, assistanceID, activeflowID, aicall.ReferenceTypeCall, referenceID, cb.ID, false, teamParameter, currentMemberID)
	if err != nil {
		return nil, errors.Wrapf(err, "could not create aicall. activeflow_id: %s", activeflowID)
	}
	log.WithField("aicall_id", res.ID).Debugf("Created aicall. aicall_id: %s", res.ID)

	// start pipecatcall
	tmpPipecatcall, err := h.startPipecatcall(ctx, res)
	if err != nil {
		return nil, errors.Wrapf(err, "could not start pipecatcall for aicall. aicall_id: %s", res.ID)
	}
	log.WithField("pipecatcall_id", tmpPipecatcall.ID).Debugf("Started pipecatcall for aicall. aicall_id: %s", res.ID)

	return res, nil
}

// startReferenceTypeConversation starts a new aicall with reference type conversation
func (h *aicallHandler) startReferenceTypeConversation(
	ctx context.Context,
	id uuid.UUID,
	a *ai.AI,
	assistanceType aicall.AssistanceType,
	assistanceID uuid.UUID,
	activeflowID uuid.UUID,
	referenceID uuid.UUID,
	teamParameter map[string]any,
	currentMemberID uuid.UUID,
) (*aicall.AIcall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "startReferenceTypeConversation",
		"ai_id":         a.ID,
		"activeflow_id": activeflowID,
		"reference_id":  referenceID,
	})

	// The verification reads the message of the visitor first, before any variable is read, any prompt is
	// substituted or any aicall changes: a message that holds a code must not reach the AI. When this fails the AI
	// is not run.
	verificationText := ""
	if conversationUsesVerification(a, assistanceType) {
		input, errInput := h.reqHandler.FlowV1VerificationInput(ctx, a.CustomerID, referenceID, activeflowID)
		switch {
		case errors.Is(errInput, requesthandler.ErrNotFound):
			// flow-manager has no verification route (an older version during a deploy): no verification waits.
		case errInput != nil:
			return nil, errors.Wrapf(errInput, "could not pass the message to the verification. activeflow_id: %s", activeflowID)
		case input.Consumed:
			verificationText = verificationNotice(input)
		}
	}

	// get conversation message
	vars, err := h.reqHandler.FlowV1VariableGet(ctx, activeflowID)
	if err != nil {
		return nil, errors.Wrapf(err, "could not get the activeflow variables. activeflow_id: %s", activeflowID)
	}

	messageText, ok := vars.Variables["voipbin.conversation_message.text"]
	if !ok {
		return nil, errors.New("could not get the conversation message text from the activeflow variables")
	}
	if verificationText != "" {
		messageText = verificationText
	}

	// get existing aicall info — decide reuse or create fresh. The lookup is
	// scoped to the AI's customer; the explicit comparison below is an
	// invariant check that keeps a row of another customer from being reused
	// or touched even if the lookup is ever replaced by an unscoped one.
	res, err := h.GetByCustomerIDAndReferenceID(ctx, a.CustomerID, referenceID)
	if err == nil && res.CustomerID != a.CustomerID {
		log.Errorf("The existing aicall belongs to another customer. Ignoring it. aicall_id: %s", res.ID)
		res, err = nil, dbhandler.ErrNotFound
	}
	reusable := err == nil && h.isAIcallReusable(res)

	if !reusable {
		// mark idle-expired AIcalls as Terminated for hygiene before recreating
		if err == nil && res.Status != aicall.StatusTerminated && res.Status != aicall.StatusTerminating && h.isAIcallIdleExpired(res) {
			log.Infof("Existing AIcall idle-expired — terminating and starting fresh. aicall_id: %s", res.ID)
			promAIcallIdleExpiredTotal.Inc()
			if _, errEnd := h.UpdateStatus(ctx, res.ID, aicall.StatusTerminated); errEnd != nil {
				log.Warnf("Could not terminate idle AIcall: %v", errEnd)
			}
		}
		res, err = h.startAIcallByMessaging(ctx, id, a, assistanceType, assistanceID, activeflowID, aicall.ReferenceTypeConversation, referenceID, false, teamParameter, currentMemberID)
		if err != nil {
			return nil, errors.Wrapf(err, "could not create aicall. activeflow_id: %s", activeflowID)
		}
		if updated, errUpdate := h.UpdateStatus(ctx, res.ID, aicall.StatusProgressing); errUpdate != nil {
			log.Warnf("Could not update status to Progressing — continuing anyway (status field is observability only). aicall_id: %s, err: %v", res.ID, errUpdate)
		} else {
			res = updated
		}
	} else {
		// reuse: interrupt previous pipecat session (best-effort), then atomically
		// update both PipecatcallID and ActiveflowID so concurrent readers cannot
		// observe a half-applied state.
		log.WithFields(logrus.Fields{
			"aicall_id":          res.ID,
			"old_pipecatcall_id": res.PipecatcallID,
			"new_activeflow_id":  activeflowID,
		}).Debugf("Reusing existing conversation AIcall.")
		h.interruptPreviousPipecatcall(ctx, res.PipecatcallID)
		newPipecatcallID := h.utilHandler.UUIDCreate()
		tmp, errUpdate := h.UpdatePipecatcallIDAndActiveflowID(ctx, res.ID, newPipecatcallID, activeflowID)
		if errUpdate != nil {
			return nil, errors.Wrapf(errUpdate, "could not update pipecatcall_id+activeflow_id for existing aicall. aicall_id: %s", res.ID)
		}
		res = tmp

		// Refresh the MCP tool-name mapping on reuse too (design §9.1's "AIcall
		// reuse and Metadata staleness" -- this reuse branch does not otherwise
		// touch Metadata, so the write is a single new key, read-modify-write
		// against whatever else may already be there).
		// The MCP whitelist belongs to the CURRENT team member, not the start member
		// bound in a. Only a team can have an active member that differs from a: for
		// a plain AI aicall a already IS the governing AI, so resolving again would
		// only add an RPC. Removing this gate fails both
		// Test_ServiceStart_serviceStartReferenceTypeConversation/normal and
		// Test_startReferenceTypeConversation/reuse:_alive_previous_pipecat_—_interrupt_invoked
		// on the unexpected AI fetch. On failure keep a and still
		// refresh -- skipping the refresh would leave a previous member's stale map.
		mcpAI := a
		if res.AssistanceType == aicall.AssistanceTypeTeam {
			if resolved := h.resolveActiveAIForMcp(ctx, res); resolved != nil {
				mcpAI = resolved
			}
		}
		if errMcp := h.refreshMcpToolMap(ctx, res, mcpAI); errMcp != nil {
			log.Warnf("Could not refresh the mcp tool map on aicall reuse. aicall_id: %s, err: %v", res.ID, errMcp)
		}

		// For team-typed AIcalls, refresh the in-memory AIEngineModel so the new
		// pipecat session uses the current member's engine. Falls back to StartMemberID
		// if CurrentMemberID is stale (e.g., team config changed). Symmetric with the
		// Send path (see resolveTeamMemberForSend invocation in send.go).
		if res.AssistanceType == aicall.AssistanceTypeTeam {
			if errResolve := h.resolveTeamMemberForSend(ctx, res); errResolve != nil {
				log.Warnf("Could not resolve team member AI on reuse — using snapshot. err: %v", errResolve)
			}
		}
	}
	log.WithField("aicall_id", res.ID).Debugf("AIcall ready. aicall_id: %s", res.ID)

	// note: after create a new aicall, we need to create a new message for the conversation message
	// TODO: for AssistanceTypeTeam the reuse path now fetches the team THREE times:
	// resolveActiveAIForMcp, resolveTeamMemberForSend above, and
	// resolveActiveAIIDFromAIcall below. Same fix needed as send.go: thread one
	// optionally pre-fetched *team.Team through all three.
	convUserActiveAIID := h.resolveActiveAIIDFromAIcall(ctx, res)
	tmp, err := h.messageHandler.Create(ctx, uuid.Nil, res.CustomerID, res.ID, res.ActiveflowID, message.DirectionOutgoing, message.RoleUser, messageText, nil, "",
		messagehandler.WithActiveAIID(convUserActiveAIID))
	if err != nil {
		return nil, errors.Wrapf(err, "could not create the message. aicall_id: %s", res.ID)
	}
	log.WithFields(logrus.Fields{"message_id": tmp.ID, "content_len": len(tmp.Content)}).Debugf("Created the message to the ai. aicall_id: %s, message_id: %s", res.ID, tmp.ID)

	// NOTE: Tool whitelist for conversation-typed AIcalls is deferred to v2 — see
	// docs/plans/2026-04-27-conversation-ai-talk-design.md §13 and the Slice 0
	// decision in 2026-04-27-conversation-ai-talk-plan.md. The LLM may invoke
	// connect_call / stop_media / stop_flow in a chat context; each fails at
	// execute time and is observable via ai_manager_aicall_tool_execute_total.
	pc, err := h.startPipecatcall(ctx, res)
	if err != nil {
		return nil, errors.Wrapf(err, "could not start pipecatcall for aicall. aicall_id: %s", res.ID)
	}
	log.WithField("pipecatcall_id", pc.ID).Debugf("Started pipecatcall for aicall. aicall_id: %s", res.ID)

	if errTerminate := h.reqHandler.PipecatV1PipecatcallTerminateWithDelay(ctx, pc.HostID, pc.ID, defaultAITaskTimeout); errTerminate != nil {
		log.Errorf("Could not send the pipecatcall terminate request correctly. err: %v", errTerminate)
	}

	return res, nil
}

// maxContactCaseCreateRetries bounds the create/reconcile loop in
// startReferenceTypeContactCase. A bound is required because a pathological
// sequence of concurrent creators+terminators could in principle keep colliding
// forever; 3 is generous relative to the spike-measured contention (20 concurrent
// INSERTs -> 1 success/19 duplicate-key 1062/0 deadlocks, see VOIP-1234 design).
const maxContactCaseCreateRetries = 3

// startReferenceTypeContactCase starts (or reuses) an aicall for reference type
// contact_case (VOIP-1234). Concurrency guard: the DB enforces "at most one active
// AIcall per (customer_id, reference_type, reference_id)" via the
// active_reference_key generated-column UNIQUE index (bin-dbscheme-manager
// a5a40c93d3e6). This function relies on that DB-level constraint with an
// optimistic-INSERT + reconcile-on-1062 pattern rather than a pre-check SELECT or
// in-process lock — a real spike (20 concurrent INSERTs against MySQL 8.0) proved
// the optimistic path alone gives full consistency for this workload (1
// success/19 duplicate-key 1062/0 deadlocks), unlike the heavier
// SELECT...FOR UPDATE + retry pattern bin-contact-manager uses for contact_cases.
//
// Flow:
//  1. Attempt to create a new AIcall.
//  2. On success, return it.
//  3. On a duplicate-key (1062) conflict, re-fetch the existing AIcall by
//     reference_id.
//     - If it is still active (not Terminated/Terminating): if it has been
//     idle longer than the configured idle timeout (isAIcallIdleExpired),
//     it is explicitly terminated and the create is retried — deliberately
//     without the recreate rate-limit guard, which does not apply to this
//     AIcall's own organic idle expiry. Otherwise, if its status is
//     Initiating, the prior attempt's startPipecatcall likely never
//     completed (status only advances to Progressing after that succeeds) —
//     retry the turn-start sequence on it via startContactCaseTurn instead
//     of reusing it as-is. Otherwise, reuse it directly.
//     - If it has since terminated, its active_reference_key is NULL (no longer
//     occupying the unique slot). Before retrying the create, a rate-limit
//     guard is checked (see below) — if it trips, an error is returned
//     immediately instead of retrying.
//  4. Any other error propagates immediately.
//
// Recreate rate limit (VOIP-1234 design doc §2-1):
// Unlike Call/Conversation references, a Contact Case has no natural upper
// bound on lifetime — there is no "call ended" or "conversation closed" event
// that stops new questions from arriving. An agent can repeatedly reopen a
// closed Case and ask questions; each question after the existing AIcall has
// idle-expired (or otherwise become Terminated/Terminating) would otherwise
// trigger an unbounded sequence of AIcall recreations, and therefore unbounded
// LLM spend. To bound this, once an existing AIcall for the reference_id is
// observed to be Terminated/Terminating, recreation is blocked for
// config.Get().AIcallContactCaseRecreateRateLimitMinutes minutes measured from
// that AIcall's end time (TMEnd, falling back to TMUpdate when TMEnd is unset).
// If neither timestamp is available there is no basis to compute an age, so
// the guard fails open and the retry proceeds.
func (h *aicallHandler) startReferenceTypeContactCase(
	ctx context.Context,
	id uuid.UUID,
	a *ai.AI,
	assistanceType aicall.AssistanceType,
	assistanceID uuid.UUID,
	activeflowID uuid.UUID,
	referenceID uuid.UUID,
	teamParameter map[string]any,
	currentMemberID uuid.UUID,
) (*aicall.AIcall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "startReferenceTypeContactCase",
		"ai_id":         a.ID,
		"activeflow_id": activeflowID,
		"reference_id":  referenceID,
	})

	var lastErr error
	for attempt := 0; attempt < maxContactCaseCreateRetries; attempt++ {
		// A caller-specified id must never reach this loop. The retry below
		// re-inserts on a duplicate, which is correct when the id is minted
		// fresh each attempt but is an infinite no-op when it is pinned --
		// the same key collides every time. No caller pins an id here today:
		// AIcallCreate forces ReferenceTypeNone for direct tokens, which is
		// the only path that pins, and Start's classification refuses to
		// treat a duplicate as an id collision for any other reference type.
		// If a future caller pins an id on contact_case, this loop needs to
		// bail rather than retry.
		res, err := h.startAIcallByMessaging(ctx, id, a, assistanceType, assistanceID, activeflowID, aicall.ReferenceTypeContactCase, referenceID, false, teamParameter, currentMemberID)
		if err == nil {
			log.WithField("aicall_id", res.ID).Debugf("Created aicall for contact_case. aicall_id: %s", res.ID)

			// Trigger the first AI turn exactly once, only here — this branch
			// runs only when the INSERT genuinely succeeded (no duplicate-key
			// retry involved), so there is no risk of double-triggering.
			// Status is intentionally advanced to Progressing AFTER the
			// pipecatcall is started (not before, unlike
			// startReferenceTypeConversation) — this leaves the row at
			// StatusInitiating if startPipecatcall fails, which is exactly the
			// signal the duplicate-key reuse branch below uses to retry.
			updated, errTurn := h.startContactCaseTurn(ctx, log, res)
			if errTurn != nil {
				return nil, errTurn
			}

			return updated, nil
		}

		if !dbhandler.IsErrDuplicate(err) {
			return nil, errors.Wrapf(err, "could not create aicall for contact_case. reference_id: %s", referenceID)
		}

		// duplicate key: another creator won the race for this
		// (customer_id, reference_type, reference_id) tuple. Re-fetch and decide
		// whether to reuse it or retry the create.
		existing, errGet := h.GetByCustomerIDAndReferenceID(ctx, a.CustomerID, referenceID)
		if errGet != nil {
			return nil, errors.Wrapf(errGet, "could not get existing aicall after duplicate key conflict. reference_id: %s", referenceID)
		}
		if existing.CustomerID != a.CustomerID {
			// Invariant check: the lookup is scoped to the AI's customer.
			return nil, fmt.Errorf("the existing aicall does not belong to the customer. reference_id: %s", referenceID)
		}

		if existing.Status == aicall.StatusTerminated || existing.Status == aicall.StatusTerminating {
			// The row that won the race has since terminated (or was already
			// terminating). Its active_reference_key computes to NULL, so it no
			// longer occupies the unique slot — but before retrying the create,
			// check the recreate rate limit (VOIP-1234 design doc §2-1).
			if blocked, blockedErr := h.checkContactCaseRecreateRateLimit(referenceID, existing); blocked {
				return nil, blockedErr
			}

			log.Infof("Existing AIcall for contact_case is terminated/terminating — retrying create. aicall_id: %s, attempt: %d", existing.ID, attempt+1)
			lastErr = err
			continue
		}

		if h.isAIcallIdleExpired(existing) {
			// This check runs strictly before the StatusInitiating check below,
			// so a row that is both stuck at Initiating AND idle-expired is
			// terminated and recreated here, not resumed via startContactCaseTurn —
			// a startPipecatcall that has been stuck for a full idle-timeout window
			// is dead, not worth resuming.
			//
			// Still "live" by status, but idle past the configured timeout.
			// Terminate it explicitly and retry — deliberately WITHOUT the
			// recreate rate limit, which exists to bound someone else's very
			// recent explicit termination, not this AIcall's own long idle
			// gap. checkContactCaseRecreateRateLimit measures elapsed time
			// from TMEnd/TMUpdate; evaluating it right after this fix's own
			// UpdateStatus call would trip it on every idle-reopen and lock
			// the case out for the rate-limit window right when an agent
			// reopens a long-idle case — the opposite of the intended fix.
			// AIcallConversationIdleTimeoutHours (hours) is expected to be
			// far larger than AIcallContactCaseRecreateRateLimitMinutes
			// (minutes), so an idle-expired row is, by construction,
			// already well past any rate-limit window.
			log.Infof("Existing AIcall for contact_case is idle-expired — terminating and retrying create. aicall_id: %s, attempt: %d", existing.ID, attempt+1)
			promAIcallIdleExpiredTotal.Inc()
			if _, errEnd := h.UpdateStatus(ctx, existing.ID, aicall.StatusTerminated); errEnd != nil {
				log.Warnf("Could not terminate idle AIcall: %v", errEnd)
			} else if h.isDedicatedActiveflow(ctx, existing) {
				// the expired session's activeflow, not the one of this request
				h.stopDedicatedActiveflow(ctx, existing)
			}
			// UpdateStatus never clears listen state (design 2026-09-05 §5.7);
			// release the resolver membership and buffers of an idle-expired
			// listener here so they do not linger until their TTLs.
			if listenKindOf(existing) != listenKindNone {
				h.stopListening(ctx, existing)
			}
			lastErr = err
			continue
		}

		if existing.Status == aicall.StatusInitiating {
			// A row still sitting at Initiating after a genuine create can only
			// mean startPipecatcall never succeeded for it — the happy path
			// above always advances to Progressing immediately after
			// startPipecatcall succeeds. Retry the turn-starting sequence on
			// this existing row instead of returning it stuck forever.
			log.WithField("aicall_id", existing.ID).Infof("Existing aicall for contact_case is stuck at Initiating — retrying pipecatcall start. aicall_id: %s", existing.ID)
			updated, errTurn := h.startContactCaseTurn(ctx, log, existing)
			if errTurn != nil {
				return nil, errTurn
			}

			return updated, nil
		}

		log.WithField("aicall_id", existing.ID).Debugf("Reusing existing active aicall for contact_case. aicall_id: %s", existing.ID)

		// A reused Insight thread that has been idle long enough starts a new
		// session here (VOIP-1484): refreshed prompt, and a boundary after which
		// only the new session's rows are replayed to the model. Never fatal --
		// on any failure the AIcall is returned exactly as it was found.
		reused, refreshResult := h.refreshInsightSessionIfIdle(ctx, existing)
		log.Debugf("Evaluated the insight session refresh. aicall_id: %s, result: %s", existing.ID, refreshResult)

		return reused, nil
	}

	return nil, errors.Wrapf(lastErr, "could not create aicall for contact_case after %d retries. reference_id: %s", maxContactCaseCreateRetries, referenceID)
}

// startContactCaseTurn starts the pipecatcall for the given contact_case
// AIcall, schedules a delayed terminate for it (log-and-continue on failure),
// and advances the AIcall to StatusProgressing (warn-and-continue on
// failure). Shared by both the genuine-create path and the duplicate-key
// reuse-retry path in startReferenceTypeContactCase so the
// start+terminate+advance sequence is defined once.
func (h *aicallHandler) startContactCaseTurn(ctx context.Context, log *logrus.Entry, c *aicall.AIcall) (*aicall.AIcall, error) {
	pc, errStart := h.startPipecatcall(ctx, c)
	if errStart != nil {
		return nil, errors.Wrapf(errStart, "could not start pipecatcall for contact_case aicall. aicall_id: %s", c.ID)
	}
	log.WithField("pipecatcall_id", pc.ID).Debugf("Started pipecatcall for contact_case aicall. aicall_id: %s", c.ID)

	// Register the initial pipecatcall id as a genuine listen turn (VOIP-1510).
	//
	// The initial contact_case turn is, in substance, the first listen
	// evaluation: it reads the conversation history and may decide to
	// notify_agent. But unlike runListenTurnWithLines (listen.go), this path
	// never registered its pipecatcall id in the listen-turn set, so
	// ToolHandle's ListenTurnPipecatcallIDIsMember resolved listenTurn=false and
	// toolHandleNotifyAgent rejected the call ("only usable while proactively
	// monitoring a call"). The agent-facing churn signal on that first turn was
	// therefore always dropped.
	//
	// pc.ID is the id startPipecatcall started from c.PipecatcallID; it is the
	// same id the runner echoes back on this turn's tool calls, so registering
	// it here makes IsMember true for them. The tool-call/result rows this turn
	// writes then tag OriginListenInternal (replay-excluded, like any listen
	// turn); the notify_agent OUTPUT row is tagged OriginProactive independently
	// and stays in replay.
	//
	// Unlike listen.go, this is NOT a register-before-start abort point: the
	// pipecatcall is already running. A registration failure only degrades this
	// one turn's notify_agent to rejected (which a Redis outage would cause
	// anyway, since the membership check itself degrades to false); it must not
	// strand the turn. Log-and-continue, mirroring the terminate/status handling
	// below.
	ttl := time.Duration(config.Get().AIcallListenTurnPipecatcallIDTTLSeconds) * time.Second
	if errAdd := h.cache.ListenTurnPipecatcallIDAdd(ctx, c.ID, pc.ID, ttl); errAdd != nil {
		log.Warnf("Could not register the initial contact_case turn as a listen turn; notify_agent will be rejected on this turn only. aicall_id: %s, err: %v", c.ID, errAdd)
		promListenTurnTotal.WithLabelValues(listenKindLabelUnknown, "initial_register_failed").Inc()
	}

	// note: the aicall is already committed at this point, so a failure to
	// schedule termination does not undo any side effect and returning an
	// error here would only strand the aicall at StatusInitiating. Log and
	// continue, mirroring startReferenceTypeConversation's handling of the
	// same call.
	if errTerm := h.reqHandler.PipecatV1PipecatcallTerminateWithDelay(ctx, pc.HostID, pc.ID, defaultAITaskTimeout); errTerm != nil {
		log.Errorf("Could not send the pipecatcall terminate request correctly. err: %v", errTerm)
	}

	res := c
	if updated, errStatus := h.UpdateStatus(ctx, c.ID, aicall.StatusProgressing); errStatus != nil {
		log.Warnf("Could not update status to Progressing — continuing anyway. aicall_id: %s, err: %v", c.ID, errStatus)
	} else {
		res = updated
	}

	return res, nil
}

// checkContactCaseRecreateRateLimit implements the VOIP-1234 §2-1 recreate rate
// limit for contact_case AIcalls. It returns (true, err) when recreation must be
// blocked because the given terminated/terminating AIcall ended within the
// configured rate-limit window; the returned err is ready to be surfaced to the
// caller as-is. It returns (false, nil) when the retry may proceed — either
// because the window has elapsed, or because neither TMEnd nor TMUpdate is set
// on the existing AIcall (fail-open: no timestamp means no basis to block).
func (h *aicallHandler) checkContactCaseRecreateRateLimit(referenceID uuid.UUID, existing *aicall.AIcall) (bool, error) {
	terminatedAt := existing.TMEnd
	if terminatedAt == nil {
		terminatedAt = existing.TMUpdate
	}
	if terminatedAt == nil {
		// No timestamp to reason about — fail open and allow the retry.
		return false, nil
	}

	limitMinutes := config.Get().AIcallContactCaseRecreateRateLimitMinutes
	elapsed := time.Since(*terminatedAt)
	limitDuration := time.Duration(limitMinutes) * time.Minute
	if elapsed >= limitDuration {
		return false, nil
	}

	remaining := limitDuration - elapsed
	remainingMinutes := int(remaining.Minutes())
	if remaining%time.Minute != 0 {
		remainingMinutes++
	}

	promAIcallContactCaseRecreateRateLimitedTotal.Inc()

	return true, fmt.Errorf(
		"rate limit exceeded: aicall for contact_case reference_id %s was terminated %s ago, recreate blocked for %d more minutes",
		referenceID, elapsed.Round(time.Second), remainingMinutes,
	)
}

// startReferenceTypeNone starts a new aicall with no reference
func (h *aicallHandler) startReferenceTypeNone(
	ctx context.Context,
	id uuid.UUID,
	c *ai.AI,
	assistanceType aicall.AssistanceType,
	assistanceID uuid.UUID,
	activeflowID uuid.UUID,
	teamParameter map[string]any,
	currentMemberID uuid.UUID,
) (*aicall.AIcall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "startReferenceTypeNone",
		"ai_id":         c.ID,
		"activeflow_id": activeflowID,
	})

	// start ai call
	tmp, err := h.startAIcallByMessaging(ctx, id, c, assistanceType, assistanceID, activeflowID, aicall.ReferenceTypeNone, uuid.Nil, false, teamParameter, currentMemberID)
	if err != nil {
		return nil, errors.Wrapf(err, "could not create aicall with no reference")
	}
	log.WithField("aicall_id", tmp.ID).Debugf("Created aicall. aicall_id: %s", tmp.ID)

	res, err := h.UpdateStatus(ctx, tmp.ID, aicall.StatusProgressing)
	if err != nil {
		return nil, errors.Wrapf(err, "could not update the status to start. aicall_id: %s", tmp.ID)
	}

	return res, nil
}

// getPipecatcallMessages assembles the LLM context replayed into a pipecatcall.
//
// TWO fetches, not one. The reason is a real defect the single-fetch shape had:
// startInitMessages writes the AIcall's system prompt(s) exactly once, at
// creation, so under a single "newest 100 rows" fetch they are simply row
// number N-100 eventually -- and the AI silently loses its own instructions
// partway through a long conversation. Fetching them separately, uncapped,
// makes that structurally impossible.
//
// The second fetch also excludes Origin=listen_internal at the SQL layer. Those
// are the mechanical tool-call/tool-result rows a listen evaluation turn writes;
// they are never useful context, and at up to two rows per turn they would
// consume the capped budget that real Q&A history needs. Excluding them in Go
// after the fact would not help -- they would already have taken the slots.
//
// Both fetches return NEWEST-first (MessageList orders tm_create DESC), so both
// are reversed before use. Reversing only one is a subtle ordering bug that
// still produces plausible-looking output.
//
// See docs/plans/2026-09-03-insight-ai-realtime-listen-design.md §5.4.5 step 4.
func (h *aicallHandler) getPipecatcallMessages(ctx context.Context, c *aicall.AIcall) ([]map[string]any, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":      "getPipecatcallMessages",
		"aicall_id": c.ID,
	})

	// (1) The system row(s), independent of the capped window below. There are
	// up to three per session (the type-specific system prompt, the substituted
	// init prompt, and an optional parameter-JSON block): written once by
	// startInitMessages at creation, and once more by every Insight session
	// refresh (VOIP-1484), so they ACCUMULATE one block per refresh. The
	// boundary cut below keeps only the current session's block; the cap is 20
	// so several stale blocks can never push the current one out of the fetch.
	//
	// Deleted system rows are deliberately NOT filtered out. Deleting a system
	// message removes it from what the customer can read, but the running AI
	// keeps its instructions instead of being left without any.
	systemRowsDesc, err := h.messageHandler.List(ctx, 20, "", map[message.Field]any{
		message.FieldAIcallID: c.ID,
		message.FieldRole:     message.RoleSystem,
	})
	if err != nil {
		return nil, errors.Wrap(err, "Could not get system messages")
	}

	// (2) The newest 100 non-system, non-listen-internal rows: Q&A history and
	// proactive notifications, exactly as before, minus the listen-internal
	// exclusion.
	restDesc, err := h.messageHandler.List(ctx, 100, "", map[message.Field]any{
		message.FieldAIcallID: c.ID,
		message.FieldRole:     commondatabasehandler.NotEq{Value: message.RoleSystem},
		message.FieldOrigin:   commondatabasehandler.NotEq{Value: message.OriginListenInternal},
		message.FieldDeleted:  false,
	})
	if err != nil {
		return nil, errors.Wrap(err, "Could not get messages")
	}

	// (3) The Insight session boundary (VOIP-1484). Rows written before the
	// current session started belong to an assistant thread the agent has
	// already walked away from, and replaying them is what let a stale tool
	// output steer a brand-new question. No boundary means no cut, so every
	// non-Insight AIcall (including the task AIcalls of startPipecatcallTask,
	// which never carry one) keeps its previous behaviour exactly.
	//
	// Net effect on the second fetch: "newest 100 rows, or everything since the
	// session started, whichever is smaller".
	cutSystemRowsDesc := cutBeforeSessionStart(systemRowsDesc, c)
	if len(cutSystemRowsDesc) == 0 && len(systemRowsDesc) > 0 {
		// The boundary is newer than every fetched system row. Running with no
		// system prompt at all is strictly worse than running with a stale one,
		// so fall back to the full fetch and make the anomaly loud.
		log.Warnf("The insight session boundary left no system rows, falling back to every fetched system row. system_rows: %d", len(systemRowsDesc))
	} else {
		systemRowsDesc = cutSystemRowsDesc
	}
	restDesc = cutBeforeSessionStart(restDesc, c)

	reverseMessages(systemRowsDesc)
	reverseMessages(restDesc)

	ordered := make([]*message.Message, 0, len(systemRowsDesc)+len(restDesc))
	ordered = append(ordered, systemRowsDesc...)
	ordered = append(ordered, restDesc...)

	res := []map[string]any{}
	for _, m := range ordered {
		// skip non-LLM roles (e.g. notification) that would cause API errors
		if m.Role == message.RoleNotification {
			continue
		}

		content := string(m.Content)

		// Part 1 (VOIP-1455 design doc D2, "Fix, part 1"): a role:tool message's
		// content may carry emit_info_card's "blocks" key (the card's title/
		// description/fields). That must never re-enter the LLM's prompt on a
		// LATER turn's rebuilt history -- strip it here, at the read boundary,
		// rather than at storage time, so the stored DB row and the frontend-
		// facing webhook payload are untouched. No-op for every other tool
		// (their content never has a "blocks" key). Falls back to the original,
		// unmodified content string on an unmarshal error, defensively.
		if m.Role == message.RoleTool {
			var decoded map[string]any
			if errUnmarshal := json.Unmarshal([]byte(m.Content), &decoded); errUnmarshal == nil {
				if _, ok := decoded["blocks"]; ok {
					delete(decoded, "blocks")
					if reencoded, errMarshal := json.Marshal(decoded); errMarshal == nil {
						content = string(reencoded)
					}
				}
			}
		}

		tmp := map[string]any{
			"role":    string(m.Role),
			"content": content,
		}

		if len(m.ToolCalls) > 0 {
			// Part 2 (VOIP-1455 design doc D2, "Fix, part 2"): the emit_info_card
			// tool-call REQUEST message (role:assistant) stores the LLM's raw
			// Function.Arguments -- essentially the same card content as
			// "blocks", just pre-execution. Neuter it with a placeholder before
			// replaying it on a later turn. Build a COPIED slice rather than
			// mutating m.ToolCalls in place; the tool_calls entry itself
			// (id/type/name) is preserved, only Arguments is replaced. No-op for
			// every other tool. As of VOIP-1460 this is LOAD-BEARING: the
			// bin-pipecat-manager filter no longer drops the tool-call request
			// message (filter_valid_messages keeps a paired one), so this
			// entry really is replayed to the LLM and the neutered Arguments
			// are the only thing keeping the card content out of the prompt.
			// Keep the placeholder valid JSON -- pipecat's Gemini adapter runs
			// json.loads on Function.Arguments.
			toolCalls := make([]message.ToolCall, len(m.ToolCalls))
			for i, tc := range m.ToolCalls {
				toolCalls[i] = tc
				if tc.Function.Name == message.FunctionCallNameEmitInfoCard {
					toolCalls[i].Function.Arguments = "{}"
				}
			}
			tmp["tool_calls"] = toolCalls
		}

		if len(m.ToolCallID) > 0 {
			tmp["tool_call_id"] = m.ToolCallID
		}

		res = append(res, tmp)
	}

	return res, nil
}

// reverseMessages flips a newest-first slice in place to oldest-first.
func reverseMessages(messages []*message.Message) {
	for i, j := 0, len(messages)-1; i < j; i, j = i+1, j-1 {
		messages[i], messages[j] = messages[j], messages[i]
	}
}

func (h *aicallHandler) getPipecatcallSTTType(c *aicall.AIcall) pmpipecatcall.STTType {
	if c.AISTTType != ai.STTTypeNone {
		return pmpipecatcall.STTType(c.AISTTType)
	}

	return defaultPipecatcallSTTType
}

func (h *aicallHandler) getPipecatcallTTSInfo(a *aicall.AIcall) (pmpipecatcall.TTSType, string) {
	log := logrus.WithFields(logrus.Fields{
		"func":      "getPipecatcallTTSInfo",
		"aicall_id": a.ID,
	})

	// get tts type
	ttsType := defaultPipecatcallTTSType
	if a.AITTSType != ai.TTSTypeNone {
		ttsType = pmpipecatcall.TTSType(a.AITTSType)
	}

	// get voiceID
	ttsVoiceID, ok := mapDefaultTTSVoiceIDByTTSType[ai.TTSType(ttsType)]
	if !ok {
		log.Warnf("No default TTS voice ID found for TTSType: %v", ttsType)
		ttsVoiceID = ""
	}

	if a.AITTSVoiceID != "" {
		ttsVoiceID = a.AITTSVoiceID
	}

	return ttsType, ttsVoiceID
}

func (h *aicallHandler) startPipecatcall(ctx context.Context, c *aicall.AIcall) (*pmpipecatcall.Pipecatcall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":      "startPipecatcall",
		"aicall_id": c.ID,
	})

	// get llmMessages for pipecatcall
	llmType := pmpipecatcall.LLMType(c.AIEngineModel)
	llmMessages, err := h.getPipecatcallMessages(ctx, c)
	if err != nil {
		return nil, errors.Wrapf(err, "could not get the messages for pipecatcall")
	}
	log.Debugf("Got %d messages for pipecatcall", len(llmMessages))

	// determine stt and tts info
	ttsType := pmpipecatcall.TTSTypeNone
	ttsVoiceID := ""
	sttType := pmpipecatcall.STTTypeNone
	if c.ReferenceType == aicall.ReferenceTypeCall {
		log.Debugf("The aicall reference type is call. Getting tts and stt types for pipecatcall")
		ttsType, ttsVoiceID = h.getPipecatcallTTSInfo(c)
		sttType = h.getPipecatcallSTTType(c)
	}
	log.Debugf("Determined variables. sttType: %s, ttsType: %s, ttsVoiceID: %s for pipecatcall", sttType, ttsType, ttsVoiceID)

	res, err := h.reqHandler.PipecatV1PipecatcallStart(
		ctx,
		c.PipecatcallID,
		c.CustomerID,
		c.ActiveflowID,
		pmpipecatcall.ReferenceTypeAICall,
		c.ID,
		llmType,
		llmMessages,
		sttType,
		c.STTLanguage,
		ttsType,
		"",
		ttsVoiceID,
	)
	if err != nil {
		log.Errorf("Could not start pipecatcall. err: %v", err)
		return nil, errors.Wrap(err, "could not start pipecatcall")
	}
	log.WithField("pipecatcall_id", res.ID).Debugf("Started pipecatcall. pipecatcall_id: %s", res.ID)

	return res, nil
}

func (h *aicallHandler) startPipecatcallTask(ctx context.Context, c *aicall.AIcall) (*pmpipecatcall.Pipecatcall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":      "startPipecatcallTask",
		"aicall_id": c.ID,
	})

	// get llmMessages for pipecatcall
	llmType := pmpipecatcall.LLMType(c.AIEngineModel)
	llmMessages, err := h.getPipecatcallMessages(ctx, c)
	if err != nil {
		return nil, errors.Wrapf(err, "could not get the messages for pipecatcall")
	}
	log.Debugf("Got %d messages for pipecatcall", len(llmMessages))

	res, err := h.reqHandler.PipecatV1PipecatcallStart(
		ctx,
		c.PipecatcallID,
		c.CustomerID,
		c.ActiveflowID,
		pmpipecatcall.ReferenceTypeAICall,
		c.ID,
		llmType,
		llmMessages,
		pmpipecatcall.STTTypeNone,
		"",
		pmpipecatcall.TTSTypeNone,
		"",
		"",
	)
	if err != nil {
		log.Errorf("Could not start pipecatcall. err: %v", err)
		return nil, errors.Wrap(err, "could not start pipecatcall")
	}
	log.WithField("pipecatcall_id", res.ID).Debugf("Started pipecatcall. pipecatcall_id: %s", res.ID)

	return res, nil
}

func (h *aicallHandler) startInitMessages(ctx context.Context, a *ai.AI, c *aicall.AIcall, isTask bool) error {
	log := logrus.WithFields(logrus.Fields{
		"func":      "startInitMessages",
		"aicall_id": c.ID,
	})

	messages := []string{}
	switch {
	case a.Type == ai.TypeInsight:
		messages = append(messages, InsightSystemPrompt)
	case isTask:
		messages = append(messages, defaultCommonAItaskSystemPrompt)
	default:
		messages = append(messages, defaultCommonAIcallSystemPrompt)
	}

	// parse init prompt
	if msg := h.getInitPrompt(ctx, a, c.ActiveflowID); msg != "" {
		messages = append(messages, msg)
	}
	log.Debugf("Parsed init prompt. aicall_id: %s", c.ID)

	// parse parameter (merged ai + team parameter)
	if msg := h.getDataAsJSON(ctx, c.Parameter, c.ActiveflowID); msg != "{}" {
		messages = append(messages, msg)
	}
	log.Debugf("Parsed parameter. aicall_id: %s", c.ID)

	if _, err := h.writeSystemRows(ctx, a, c, messages); err != nil {
		return err
	}

	return nil
}

// writeSystemRows persists one role=system message row per prompt, in order,
// and returns the created rows as the message handler read them back (so their
// TMCreate is populated).
//
// Shared by startInitMessages and the Insight session refresh
// (refreshInsightSessionIfIdle), which must write byte-identical rows: the
// refresh's first row IS the new session boundary, and the replay cut keys on
// its TMCreate. On a Create failure the rows written so far are returned
// alongside the error so the caller can name them in its own log.
func (h *aicallHandler) writeSystemRows(ctx context.Context, a *ai.AI, c *aicall.AIcall, prompts []string) ([]*message.Message, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":      "writeSystemRows",
		"aicall_id": c.ID,
	})

	res := make([]*message.Message, 0, len(prompts))
	for _, msg := range prompts {
		tmp, err := h.messageHandler.Create(ctx, uuid.Nil, c.CustomerID, c.ID, c.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, msg, nil, "",
			messagehandler.WithActiveAIID(a.ID))
		if err != nil {
			return res, errors.Wrapf(err, "could not create the init message to the ai. aicall_id: %s", c.ID)
		}
		log.WithFields(logrus.Fields{"message_id": tmp.ID, "content_len": len(tmp.Content)}).Debugf("Created the init message to the ai. aicall_id: %s", c.ID)
		res = append(res, tmp)
	}

	return res, nil
}

// mergeParameters merges AI and team parameters, with team overriding AI on key collision.
// Returns nil if both are empty.
func mergeParameters(aiParam, teamParam map[string]any) map[string]any {
	merged := map[string]any{}
	for k, v := range aiParam {
		merged[k] = v
	}
	for k, v := range teamParam {
		merged[k] = v
	}
	if len(merged) == 0 {
		return nil
	}
	return merged
}

func (h *aicallHandler) startAIcallByRealtime(
	ctx context.Context,
	id uuid.UUID,
	a *ai.AI,
	assistanceType aicall.AssistanceType,
	assistanceID uuid.UUID,
	activeflowID uuid.UUID,
	referenceType aicall.ReferenceType,
	referenceID uuid.UUID,
	confbridgeID uuid.UUID,
	isTask bool,
	teamParameter map[string]any,
	currentMemberID uuid.UUID,
) (*aicall.AIcall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "startAIcallByRealtime",
		"ai_id":         a.ID,
		"activeflow_id": activeflowID,
	})

	parameter := mergeParameters(a.Parameter, teamParameter)

	// create ai call
	pipecatcallID := h.utilHandler.UUIDCreate()
	snapshots, autoAudit := h.buildPromptSnapshots(ctx, a, assistanceType, assistanceID, activeflowID)
	metadata := map[string]any{
		aicall.MetaKeyPromptSnapshots:  snapshots,
		aicall.MetaKeyAutoAuditEnabled: autoAudit,
	}
	res, err := h.Create(ctx, id, a, assistanceType, assistanceID, activeflowID, referenceType, referenceID,
		confbridgeID, pipecatcallID, currentMemberID, parameter, metadata)
	if err != nil {
		log.Errorf("Could not create aicall. err: %v", err)
		return nil, errors.Wrap(err, "Could not create aicall.")
	}
	log.WithField("aicall_id", res.ID).Debugf("Created aicall. aicall_id: %s", res.ID)

	if h.participantHandler != nil {
		if err := h.participantHandler.Create(ctx, res.ID, a.ID); err != nil {
			log.Warnf("Could not record aicall participant. aicall_id: %s, ai_id: %s, err: %v", res.ID, a.ID, err)
		}
	}

	// set activeflow variables
	if errSet := h.setActiveflowVariables(ctx, res); errSet != nil {
		return nil, errors.Wrapf(errSet, "could not set the activeflow variables for aicall. aicall_id: %s", res.ID)
	}
	log.Debugf("Set activeflow variables for aicall. aicall_id: %s", res.ID)

	// start initial messages
	if errInitMessages := h.startInitMessages(ctx, a, res, isTask); errInitMessages != nil {
		return nil, errors.Wrapf(errInitMessages, "could not start initial messages for aicall. aicall_id: %s", res.ID)
	}
	log.Debugf("Initialized messages for aicall. aicall_id: %s", res.ID)

	return res, nil
}

func (h *aicallHandler) startAIcallByMessaging(
	ctx context.Context,
	id uuid.UUID,
	a *ai.AI,
	assistanceType aicall.AssistanceType,
	assistanceID uuid.UUID,
	activeflowID uuid.UUID,
	referenceType aicall.ReferenceType,
	referenceID uuid.UUID,
	isTask bool,
	teamParameter map[string]any,
	currentMemberID uuid.UUID,
) (*aicall.AIcall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "startAIcallByMessaging",
		"ai_id":         a.ID,
		"activeflow_id": activeflowID,
	})

	parameter := mergeParameters(a.Parameter, teamParameter)

	// create ai call
	pipecatcallID := h.utilHandler.UUIDCreate()
	snapshots, autoAudit := h.buildPromptSnapshots(ctx, a, assistanceType, assistanceID, activeflowID)
	// B11: a team AIcall's per-member tools are resolved elsewhere
	// (resolveActiveAIForMcp/resolveTeamForPython), never here -- `a` for a
	// team-typed start is only the START member's AI, so writing its map
	// under a team-typed AIcall would resolve the wrong member's whitelist.
	// resolveMcpToolMap/discoverMcpTools have no assistanceType of their own
	// to gate on (they take *ai.AI, not the AIcall), so the gate belongs at
	// this call site.
	mcpToolMap := map[string]aicall.McpToolRef{}
	if assistanceType != aicall.AssistanceTypeTeam {
		mcpToolMap = h.resolveMcpToolMap(ctx, a)
	}
	metadata := map[string]any{
		aicall.MetaKeyPromptSnapshots:  snapshots,
		aicall.MetaKeyAutoAuditEnabled: autoAudit,
		aicall.MetaKeyMcpToolMap:       mcpToolMap,
	}
	res, err := h.CreateByMessaging(ctx, id, a, assistanceType, assistanceID, activeflowID, referenceType, referenceID,
		pipecatcallID, currentMemberID, parameter, metadata)
	if err != nil {
		log.Errorf("Could not create aicall. err: %v", err)
		return nil, errors.Wrap(err, "Could not create aicall.")
	}
	log.WithField("aicall_id", res.ID).Debugf("Created aicall. aicall_id: %s", res.ID)

	if h.participantHandler != nil {
		if err := h.participantHandler.Create(ctx, res.ID, a.ID); err != nil {
			log.Warnf("Could not record aicall participant. aicall_id: %s, ai_id: %s, err: %v", res.ID, a.ID, err)
		}
	}

	// set activeflow variables
	if errSet := h.setActiveflowVariables(ctx, res); errSet != nil {
		return nil, errors.Wrapf(errSet, "could not set the activeflow variables for aicall. aicall_id: %s", res.ID)
	}
	log.Debugf("Set activeflow variables for aicall. aicall_id: %s", res.ID)

	// start initial messages
	if errInitMessages := h.startInitMessages(ctx, a, res, isTask); errInitMessages != nil {
		return nil, errors.Wrapf(errInitMessages, "could not start initial messages for aicall. aicall_id: %s", res.ID)
	}
	log.Debugf("Initialized messages for aicall. aicall_id: %s", res.ID)

	return res, nil
}

func (h *aicallHandler) StartTask(ctx context.Context, assistanceType aicall.AssistanceType, assistanceID uuid.UUID, activeflowID uuid.UUID) (*aicall.AIcall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "StartTask",
		"assistance_type": assistanceType,
		"assistance_id":   assistanceID,
		"activeflow_id":   activeflowID,
	})
	log.Debugf("Starting a new aicall task")

	// resolve AI config based on assistance type
	c, teamParameter, currentMemberID, err := h.resolveAI(ctx, assistanceType, assistanceID)
	if err != nil {
		return nil, errors.Wrap(err, "could not resolve ai config")
	}

	res, err := h.startAIcallByMessaging(ctx, uuid.Nil, c, assistanceType, assistanceID, activeflowID, aicall.ReferenceTypeTask, uuid.Nil, true, teamParameter, currentMemberID)
	if err != nil {
		return nil, errors.Wrap(err, "could not start AIcall")
	}

	// start pipecatcall
	pc, err := h.startPipecatcallTask(ctx, res)
	if err != nil {
		return nil, errors.Wrapf(err, "could not start pipecatcall for aicall. aicall_id: %s", res.ID)
	}
	log.WithField("pipecatcall_id", pc.ID).Debugf("Started pipecatcall for aicall. aicall_id: %s", res.ID)

	if errTerminate := h.reqHandler.AIV1AIcallTerminateWithDelay(ctx, res.ID, defaultAITaskTimeout); errTerminate != nil {
		// note: the delayed termination request has failed, but we just log it and continue
		log.Errorf("Could not send the aicall terminate request correctly. err: %v", errTerminate)
	}

	return res, nil
}
