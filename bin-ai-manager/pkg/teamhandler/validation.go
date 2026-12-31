package teamhandler

import (
	"fmt"

	"github.com/gofrs/uuid"

	"monorepo/bin-ai-manager/models/team"
	"monorepo/bin-ai-manager/models/tool"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
)

// errInvalidTeam returns a typed error (HTTP 400) for a team that the caller has to correct.
func errInvalidTeam(reason string, format string, args ...any) error {
	return cerrors.InvalidArgument(commonoutline.ServiceNameAIManager, reason, fmt.Sprintf(format, args...))
}

// validateTeam checks all validation rules for team structure.
func validateTeam(startMemberID uuid.UUID, members []team.Member) error {
	// Rule 10: Members list must not be empty
	if len(members) == 0 {
		return errInvalidTeam("INVALID_TEAM_MEMBERS", "members must not be empty.")
	}

	// Rule 1: StartMemberID must not be uuid.Nil
	if startMemberID == uuid.Nil {
		return errInvalidTeam("INVALID_START_MEMBER_ID", "start_member_id is required and must be a valid UUID.")
	}

	// Build member ID set for lookups
	memberIDs := make(map[uuid.UUID]bool)
	for i, m := range members {
		// Rule 4: Member.ID must not be uuid.Nil
		if m.ID == uuid.Nil {
			return errInvalidTeam("INVALID_TEAM_MEMBER_ID", "members[%d].id is required and must be a valid UUID.", i)
		}

		// Rule 3: Member IDs must be unique
		if memberIDs[m.ID] {
			return errInvalidTeam("DUPLICATE_TEAM_MEMBER_ID", "duplicate member id: %s", m.ID)
		}
		memberIDs[m.ID] = true
	}

	// Rule 2: StartMemberID must exist in Members
	if !memberIDs[startMemberID] {
		return errInvalidTeam("INVALID_START_MEMBER_ID", "start_member_id %s does not match the id of any member.", startMemberID)
	}

	// Build reserved tool names set
	reservedNames := make(map[string]bool)
	for _, tn := range tool.AllToolNames {
		reservedNames[string(tn)] = true
	}

	for _, m := range members {
		// Rule 11: Member.Name must not be empty
		if m.Name == "" {
			return errInvalidTeam("INVALID_TEAM_MEMBER_NAME", "member name must not be empty for member %s.", m.ID)
		}

		// Rule 5: Member.AIID must not be uuid.Nil
		if m.AIID == uuid.Nil {
			return errInvalidTeam("INVALID_TEAM_MEMBER_AI_ID", "ai_id of member %s is required and must be a valid UUID.", m.ID)
		}

		// Check transitions
		fnNames := make(map[string]bool)
		for _, t := range m.Transitions {
			// FunctionName must not be empty
			if t.FunctionName == "" {
				return errInvalidTeam("INVALID_TRANSITION_FUNCTION_NAME", "transition function_name must not be empty for member %s.", m.ID)
			}

			// Rule 8: FunctionName must not collide with reserved tool names
			if reservedNames[t.FunctionName] {
				return errInvalidTeam("INVALID_TRANSITION_FUNCTION_NAME", "transition function_name %q collides with reserved tool name for member %s.", t.FunctionName, m.ID)
			}

			// Rule 9: FunctionName must be unique within a member
			if fnNames[t.FunctionName] {
				return errInvalidTeam("INVALID_TRANSITION_FUNCTION_NAME", "duplicate transition function_name %q for member %s.", t.FunctionName, m.ID)
			}
			fnNames[t.FunctionName] = true

			// Rule 7: NextMemberID must reference an existing member
			if !memberIDs[t.NextMemberID] {
				return errInvalidTeam("INVALID_NEXT_MEMBER_ID", "next_member_id of transition %q of member %s must be a valid UUID that matches the id of a member.", t.FunctionName, m.ID)
			}
		}
	}

	return nil
}
