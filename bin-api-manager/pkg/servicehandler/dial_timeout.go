package servicehandler

import (
	cmcall "monorepo/bin-call-manager/models/call"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
)

// validateDialTimeout returns a typed error if the given dial timeout(milliseconds) is not acceptable.
func validateDialTimeout(dialTimeout int) error {
	if cmcall.IsValidDialTimeout(dialTimeout) {
		return nil
	}

	return cerrors.InvalidArgument(commonoutline.ServiceNameAPIManager, cmcall.ReasonInvalidDialTimeout, cmcall.MessageInvalidDialTimeout)
}
