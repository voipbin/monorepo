package activeflowhandler

import (
	"github.com/pkg/errors"

	cerrors "monorepo/bin-common-handler/models/errors"

	"monorepo/bin-flow-manager/models/verification"
)

// emailMapSendError maps the error of the redacted email send to the failure reason. email-manager answers a typed
// error: only a refusal of the request is send_rejected. Anything else, also an unknown result, is internal, which
// is not recorded as a failure of the conversation.
func emailMapSendError(err error) verification.IssueReason {
	var ve *cerrors.VoipbinError
	if errors.As(err, &ve) {
		switch ve.Status {
		case cerrors.StatusInvalidArgument, cerrors.StatusFailedPrecondition, cerrors.StatusPaymentRequired, cerrors.StatusPermissionDenied:
			return verification.ReasonSendRejected
		}
	}

	return verification.ReasonInternal
}
