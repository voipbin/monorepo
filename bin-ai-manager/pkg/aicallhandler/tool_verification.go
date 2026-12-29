package aicallhandler

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/sirupsen/logrus"

	fmverification "monorepo/bin-flow-manager/models/verification"

	"monorepo/bin-ai-manager/models/aicall"
	"monorepo/bin-ai-manager/models/message"
)

// toolHandleRequestVerification starts the verification of the person the AI talks to. The only argument is the
// method: the contact and the code are never taken from the AI.
func (h *aicallHandler) toolHandleRequestVerification(ctx context.Context, c *aicall.AIcall, tc *message.ToolCall) *messageContent {
	log := logrus.WithFields(logrus.Fields{"func": "toolHandleRequestVerification", "aicall_id": c.ID})
	res := newToolResult(tc.ID)

	if !namesVerificationTool(h.resolveActiveAIForMcp(ctx, c)) {
		fillFailed(res, fmt.Errorf("request_verification is not enabled for this AI"))
		return res
	}

	req := struct {
		Method fmverification.Method `json:"method"`
	}{}
	if errUnmarshal := json.Unmarshal([]byte(tc.Function.Arguments), &req); errUnmarshal != nil {
		fillFailed(res, fmt.Errorf("could not parse the arguments"))
		return res
	}

	outcome := &fmverification.AIResult{Status: fmverification.AIStatusNotSupported, Method: req.Method}
	if referenceType, ok := verificationReferenceType(c); ok {
		tmp, err := h.reqHandler.FlowV1VerificationStart(ctx, c.CustomerID, referenceType, c.ReferenceID, c.ActiveflowID, req.Method)
		if err != nil {
			log.Errorf("Could not start the verification. err: %v", err)
			fillFailed(res, fmt.Errorf("could not start the verification"))
			return res
		}
		outcome = tmp
	}

	data, err := json.Marshal(outcome)
	if err != nil {
		fillFailed(res, err)
		return res
	}
	fillSuccess(res, "verification", c.ReferenceID.String(), string(data))

	return res
}
