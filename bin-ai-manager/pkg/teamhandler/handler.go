package teamhandler

import (
	"context"
	stderrors "errors"
	"fmt"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"

	dmdirect "monorepo/bin-direct-manager/models/direct"

	"monorepo/bin-ai-manager/models/ai"
	"monorepo/bin-ai-manager/models/team"
	"monorepo/bin-ai-manager/pkg/dbhandler"
)

// Create creates a new team record.
func (h *teamHandler) Create(ctx context.Context, customerID uuid.UUID, name string, detail string, startMemberID uuid.UUID, members []team.Member, parameter map[string]any) (*team.Team, error) {
	log := logrus.WithFields(logrus.Fields{
		"func": "Create",
	})

	// Validate team structure (rules 1-5, 7-11)
	if err := validateTeam(startMemberID, members); err != nil {
		return nil, errors.Wrap(err, "validation failed")
	}

	// Rule 6: Verify each member's AIID references an existing AI.
	// Insight-typed AIs (VOIP-1234 §6 v4 item4) are excluded from team membership:
	// they carry a restricted tool set and a dedicated system prompt intended for
	// agent-facing Case Q&A, not for team-based multi-agent call/conversation flows.
	if err := h.validateNoInsightMembers(ctx, customerID, members); err != nil {
		return nil, err
	}

	id := h.utilHandler.UUIDCreate()

	// create direct hash via direct-manager
	d, err := h.reqHandler.DirectV1DirectCreate(ctx, customerID, dmdirect.ResourceTypeAITeam, id)
	if err != nil {
		log.Errorf("Could not create direct hash. err: %v", err)
		return nil, fmt.Errorf("could not create direct hash: %w", err)
	}
	log.WithFields(d.LogFields()).Debugf("Created direct hash. direct_id: %s", d.ID)

	t := &team.Team{
		Identity: identity.Identity{
			ID:         id,
			CustomerID: customerID,
		},
		Name:          name,
		Detail:        detail,
		StartMemberID: startMemberID,
		Members:       members,
		Parameter:     parameter,
		DirectID:      d.ID,
		DirectHash:    d.Hash,
	}

	if err := h.db.TeamCreate(ctx, t); err != nil {
		// cleanup orphaned direct
		if _, errDelete := h.reqHandler.DirectV1DirectDelete(ctx, d.ID); errDelete != nil {
			log.Errorf("Could not cleanup orphaned direct. direct_id: %s, err: %v", d.ID, errDelete)
		}
		return nil, errors.Wrapf(err, "could not create team")
	}

	res, err := h.db.TeamGet(ctx, t.ID)
	if err != nil {
		return nil, errors.Wrapf(err, "could not get created team")
	}
	log.WithField("team_id", res.ID).Debugf("Created team. team_id: %s", res.ID)
	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, team.EventTypeCreated, res)

	return res, nil
}

// Get returns team.
func (h *teamHandler) Get(ctx context.Context, id uuid.UUID) (*team.Team, error) {
	log := logrus.WithFields(logrus.Fields{
		"func": "Get",
	})

	res, err := h.db.TeamGet(ctx, id)
	if err != nil {
		if stderrors.Is(err, dbhandler.ErrNotFound) {
			return nil, cerrors.NotFound(
				commonoutline.ServiceNameAIManager,
				"TEAM_NOT_FOUND",
				"The team was not found.",
			).Wrap(err)
		}
		return nil, errors.Wrapf(err, "could not get team")
	}
	log.WithField("team_id", res.ID).Debugf("Retrieved team info. team_id: %s", res.ID)

	return res, nil
}

// List returns list of teams.
func (h *teamHandler) List(ctx context.Context, size uint64, token string, filters map[team.Field]any) ([]*team.Team, error) {
	log := logrus.WithFields(logrus.Fields{
		"func": "List",
	})

	res, err := h.db.TeamList(ctx, size, token, filters)
	if err != nil {
		return nil, errors.Wrapf(err, "could not list teams")
	}
	log.Debugf("Retrieved teams list. count: %d", len(res))

	return res, nil
}

// Delete deletes the team.
func (h *teamHandler) Delete(ctx context.Context, id uuid.UUID) (*team.Team, error) {
	log := logrus.WithFields(logrus.Fields{
		"func": "Delete",
	})

	// get the team to retrieve the direct_id before deletion
	t, err := h.db.TeamGet(ctx, id)
	if err != nil {
		return nil, errors.Wrapf(err, "could not get team for delete")
	}
	log.WithField("team_id", t.ID).Debugf("Retrieved team info. team_id: %s", t.ID)

	// delete direct hash via direct-manager (best-effort, don't block team deletion)
	if t.DirectID != uuid.Nil {
		if _, errDirect := h.reqHandler.DirectV1DirectDelete(ctx, t.DirectID); errDirect != nil {
			log.Errorf("Could not delete direct hash. direct_id: %s, err: %v", t.DirectID, errDirect)
		}
	}

	if err := h.db.TeamDelete(ctx, id); err != nil {
		return nil, errors.Wrapf(err, "could not delete team")
	}

	res, err := h.db.TeamGet(ctx, id)
	if err != nil {
		return nil, errors.Wrapf(err, "could not get deleted team")
	}
	log.WithField("team_id", res.ID).Debugf("Deleted team. team_id: %s", res.ID)
	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, team.EventTypeDeleted, res)

	return res, nil
}

// Update updates the team.
func (h *teamHandler) Update(ctx context.Context, id uuid.UUID, name *string, detail *string, startMemberID *uuid.UUID, members *[]team.Member, parameter *map[string]any) (*team.Team, error) {
	log := logrus.WithFields(logrus.Fields{
		"func": "Update",
	})

	fields := map[team.Field]any{}

	if startMemberID != nil || members != nil {
		current, err := h.Get(ctx, id)
		if err != nil {
			return nil, errors.Wrap(err, "could not get current team for validation")
		}

		effectiveStartMemberID := current.StartMemberID
		if startMemberID != nil {
			effectiveStartMemberID = *startMemberID
		}
		effectiveMembers := current.Members
		if members != nil {
			effectiveMembers = *members
		}

		// Validate team structure (rules 1-5, 7-11)
		if err := validateTeam(effectiveStartMemberID, effectiveMembers); err != nil {
			return nil, errors.Wrap(err, "validation failed")
		}

		// Rule 6: Verify each member's AIID references an existing AI.
		// Insight-typed AIs (VOIP-1234 §6 v4 item4) are excluded from team membership.
		if err := h.validateNoInsightMembers(ctx, current.CustomerID, effectiveMembers); err != nil {
			return nil, err
		}

		if startMemberID != nil {
			fields[team.FieldStartMemberID] = *startMemberID
		}
		if members != nil {
			fields[team.FieldMembers] = *members
		}
	}

	if name != nil {
		fields[team.FieldName] = *name
	}
	if detail != nil {
		fields[team.FieldDetail] = *detail
	}
	if parameter != nil {
		fields[team.FieldParameter] = *parameter
	}

	if len(fields) == 0 {
		return h.Get(ctx, id)
	}

	if err := h.db.TeamUpdate(ctx, id, fields); err != nil {
		return nil, errors.Wrapf(err, "could not update team")
	}

	res, err := h.db.TeamGet(ctx, id)
	if err != nil {
		return nil, errors.Wrapf(err, "could not get updated team")
	}
	log.WithField("team_id", res.ID).Debugf("Updated team. team_id: %s", res.ID)
	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, team.EventTypeUpdated, res)

	return res, nil
}

// validateNoInsightMembers verifies that each member's AIID references an
// existing AI of the team's customer (Rule 6) and rejects any member backed by
// an Insight-typed AI. An AI of another customer is reported like a missing one.
// Insight AIs (ai.TypeInsight) carry a restricted tool set
// (ai.AllInsightToolNames plus tool.InsightMessageToolNames, tool.InsightEmailToolNames and tool.InsightCallToolNames) and a dedicated system prompt built for
// agent-facing Q&A over a single contact-manager Case (VOIP-1234 §5); they
// are not designed for team-based multi-agent call/conversation flows, where
// members hand off to each other via LLM function calling and share a
// pipecat-managed voice/chat session. Admitting an Insight AI into a team
// would silently expose the wrong tool set and prompt in that context.
func (h *teamHandler) validateNoInsightMembers(ctx context.Context, customerID uuid.UUID, members []team.Member) error {
	log := logrus.WithFields(logrus.Fields{
		"func": "validateNoInsightMembers",
	})

	for _, m := range members {
		a, err := h.db.AIGet(ctx, m.AIID)
		if err != nil {
			return errors.Wrapf(err, "member %s references non-existent ai %s", m.ID, m.AIID)
		}
		log.WithField("ai_id", a.ID).Debugf("Retrieved ai info. ai_id: %s", a.ID)

		if a.CustomerID != customerID {
			return errors.Wrapf(dbhandler.ErrNotFound, "member %s references non-existent ai %s", m.ID, m.AIID)
		}

		if a.Type == ai.TypeInsight {
			return errInvalidTeam("INSIGHT_AI_NOT_ALLOWED", "member %s references ai %s of type %q, which cannot be used as a team member.", m.ID, m.AIID, a.Type)
		}
	}

	return nil
}
