package groupcallhandler

import (
	stderrors "errors"

	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/pkg/requesthandler"
)

// isNotFoundErr returns true if the given request error means the target resource does not exist.
// Both error shapes are checked: the legacy bare sentinel (the target service answers a plain 404) and the
// typed NOT_FOUND error (the target service answers a typed error envelope).
func isNotFoundErr(err error) bool {
	if stderrors.Is(err, requesthandler.ErrNotFound) {
		return true
	}

	var ve *cerrors.VoipbinError
	return stderrors.As(err, &ve) && ve.Status == cerrors.StatusNotFound
}
