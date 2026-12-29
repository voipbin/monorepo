package aicallhandler

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	fmverification "monorepo/bin-flow-manager/models/verification"

	"monorepo/bin-ai-manager/models/ai"
	"monorepo/bin-ai-manager/models/aicall"
	"monorepo/bin-ai-manager/models/mcpserver"
	"monorepo/bin-ai-manager/models/tool"
)

// The verification of the person an AI talks to. flow-manager keeps the state and decides every result; see
// docs/plans/2026-12-29-voip-1876-ai-verification-design.md.

const (
	// defaultVerificationEvent marks the notice that tells the AI an outcome of the verification.
	defaultVerificationEvent = "VERIFICATION_EVENT"

	// mcpMetaKeyVerifiedVisitor is the key of the _meta object of tools/call that holds the verified identity.
	mcpMetaKeyVerifiedVisitor = "voipbin.net/verified_visitor"
)

// hasVerificationTool tells whether the AI has request_verification: its tool list names it, or "all" of its type
// includes it. An Insight AI never has it.
func hasVerificationTool(a *ai.AI) bool {
	if a == nil || a.Type == ai.TypeInsight {
		return false
	}
	if slices.Contains(a.ToolNames, tool.ToolNameRequestVerification) {
		return true
	}

	return slices.Contains(a.ToolNames, tool.ToolNameAll) && ai.ExpandAllToolNames(a.Type)[tool.ToolNameRequestVerification]
}

// conversationUsesVerification tells whether a message of the visitor has to pass the verification first. For a
// team it does always: any member can have started one, and flow-manager passes a message of a conversation without
// one.
func conversationUsesVerification(a *ai.AI, assistanceType aicall.AssistanceType) bool {
	return hasVerificationTool(a) || assistanceType == aicall.AssistanceTypeTeam
}

// verificationNotice is the text that replaces a consumed message, or that tells the AI the outcome of a pressed key.
func verificationNotice(res *fmverification.AIResult) string {
	b := strings.Builder{}
	fmt.Fprintf(&b, "type: %s\nstatus: %s\n", defaultVerificationEvent, res.Status)
	if res.Reason != "" {
		fmt.Fprintf(&b, "reason: %s\n", res.Reason)
	}
	if res.Target != "" {
		fmt.Fprintf(&b, "target: %s\n", res.Target)
	}
	if res.RemainingAttempts > 0 {
		fmt.Fprintf(&b, "remaining_attempts: %d\n", res.RemainingAttempts)
	}
	if res.Message != "" {
		fmt.Fprintf(&b, "message: %s\n", res.Message)
	}

	return b.String()
}

// verificationReferenceType returns the kind of verification of the aicall. ok is false when it can not be verified.
func verificationReferenceType(c *aicall.AIcall) (fmverification.ReferenceType, bool) {
	if c.ReferenceID == uuid.Nil {
		return "", false
	}
	switch c.ReferenceType {
	case aicall.ReferenceTypeCall:
		return fmverification.ReferenceTypeCall, true
	case aicall.ReferenceTypeConversation:
		return fmverification.ReferenceTypeConversation, true
	default:
		return "", false
	}
}

// mcpVerifiedVisitorMeta applies the gate of the MCP server. ok is false when the server may not be called. The
// identity comes from the verification store only, never from the AI. meta is nil for a server without the gate.
func (h *aicallHandler) mcpVerifiedVisitorMeta(ctx context.Context, c *aicall.AIcall, server *mcpserver.McpServer) (map[string]any, bool) {
	if !server.RequireVerifiedVisitor {
		return nil, true
	}
	log := logrus.WithFields(logrus.Fields{"func": "mcpVerifiedVisitorMeta", "aicall_id": c.ID, "mcp_server_id": server.ID})

	referenceType, ok := verificationReferenceType(c)
	if !ok {
		log.Infof("Refused the mcp tool call: this conversation can not be verified.")
		return nil, false
	}
	res, err := h.reqHandler.FlowV1VerificationStatusGet(ctx, c.CustomerID, referenceType, c.ReferenceID)
	if err != nil {
		log.Errorf("Refused the mcp tool call: could not get the verification state. err: %v", err)
		return nil, false
	}

	identity := map[string]string{}
	if res.PhoneNumber != "" {
		identity["phone_number"] = res.PhoneNumber
	}
	if res.Email != "" {
		identity["email"] = res.Email
	}
	if !res.Verified || len(identity) == 0 {
		log.Infof("Refused the mcp tool call: the person is not verified.")
		return nil, false
	}

	return map[string]any{mcpMetaKeyVerifiedVisitor: identity}, true
}
