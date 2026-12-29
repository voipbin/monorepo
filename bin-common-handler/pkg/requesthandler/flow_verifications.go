package requesthandler

import (
	"context"
	"encoding/json"
	"time"

	"github.com/gofrs/uuid"

	"monorepo/bin-common-handler/models/sock"
	fmverification "monorepo/bin-flow-manager/models/verification"
	fmrequest "monorepo/bin-flow-manager/pkg/listenhandler/models/request"
)

// requestTimeoutVerification is longer than the default: a step of a verification can read a call or a message and
// send an sms or an email.
const requestTimeoutVerification = 10000

// sendFlowVerification sends a request of the verification to flow-manager and parses the result.
func (r *requestHandler) sendFlowVerification(ctx context.Context, step string, data any, res any) error {
	m, err := json.Marshal(data)
	if err != nil {
		return err
	}

	tmp, err := r.sendRequestFlow(ctx, "/v1/verifications/"+step, sock.RequestMethodPost, "flow/verifications/"+step, requestTimeoutVerification, 0, ContentTypeJSON, m)
	if err != nil {
		return err
	}

	return parseResponse(tmp, res)
}

// FlowV1VerificationStart starts the verification that an AI asked for.
func (r *requestHandler) FlowV1VerificationStart(ctx context.Context, customerID uuid.UUID, referenceType fmverification.ReferenceType, referenceID uuid.UUID, activeflowID uuid.UUID, method fmverification.Method) (*fmverification.AIResult, error) {
	res := &fmverification.AIResult{}
	err := r.sendFlowVerification(ctx, "start", &fmrequest.V1DataVerificationsStartPost{
		CustomerID:    customerID,
		ReferenceType: referenceType,
		ReferenceID:   referenceID,
		ActiveflowID:  activeflowID,
		Method:        method,
	}, res)
	if err != nil {
		return nil, err
	}

	return res, nil
}

// FlowV1VerificationInput lets flow-manager read the message of the visitor of a conversation for the verification.
func (r *requestHandler) FlowV1VerificationInput(ctx context.Context, customerID uuid.UUID, conversationID uuid.UUID, activeflowID uuid.UUID) (*fmverification.AIResult, error) {
	res := &fmverification.AIResult{}
	err := r.sendFlowVerification(ctx, "input", &fmrequest.V1DataVerificationsInputPost{
		CustomerID:     customerID,
		ConversationID: conversationID,
		ActiveflowID:   activeflowID,
	}, res)
	if err != nil {
		return nil, err
	}

	return res, nil
}

// FlowV1VerificationDigit passes a key that the other party of a call pressed.
func (r *requestHandler) FlowV1VerificationDigit(ctx context.Context, customerID uuid.UUID, callID uuid.UUID, digit string, pressed *time.Time) (*fmverification.AIResult, error) {
	res := &fmverification.AIResult{}
	err := r.sendFlowVerification(ctx, "digit", &fmrequest.V1DataVerificationsDigitPost{
		CustomerID: customerID,
		CallID:     callID,
		Digit:      digit,
		TMPressed:  pressed,
	}, res)
	if err != nil {
		return nil, err
	}

	return res, nil
}

// FlowV1VerificationStatusGet tells whether the person of a call or a conversation is verified.
func (r *requestHandler) FlowV1VerificationStatusGet(ctx context.Context, customerID uuid.UUID, referenceType fmverification.ReferenceType, referenceID uuid.UUID) (*fmverification.AIStatusResult, error) {
	res := &fmverification.AIStatusResult{}
	err := r.sendFlowVerification(ctx, "status", &fmrequest.V1DataVerificationsStatusPost{
		CustomerID:    customerID,
		ReferenceType: referenceType,
		ReferenceID:   referenceID,
	}, res)
	if err != nil {
		return nil, err
	}

	return res, nil
}
