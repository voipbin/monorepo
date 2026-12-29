package callhandler

import (
	"context"
	"strings"

	commonaddress "monorepo/bin-common-handler/models/address"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"

	"monorepo/bin-call-manager/models/call"
)

// isSIPPrivacyHidingCallerID returns true if the value of a SIP Privacy header asks to hide the caller ID.
// Only "id" (RFC 3325) and "user" (RFC 3323) do. The values are separated by ";", and by "_" where the
// dialplan has replaced ",". The presence of the header alone means nothing: "none" is common.
func isSIPPrivacyHidingCallerID(value string) bool {
	tokens := strings.FieldsFunc(value, func(r rune) bool { return r == ';' || r == '_' })
	for _, token := range tokens {
		switch strings.ToLower(strings.TrimSpace(token)) {
		case "id", "user":
			return true
		}
	}

	return false
}

// resolveAnonymous decides whether an outgoing call hides its caller ID.
// The option "yes_tel" hides it for tel destinations only. The option "auto" inherits the privacy request of the incoming call that caused the outgoing call,
// for tel destinations only. A master call that does not exist means there is nothing to inherit. Any
// other lookup failure is returned: showing the caller ID instead would be a privacy violation.
func (h *callHandler) resolveAnonymous(ctx context.Context, option call.AnonymousOption, masterCallID uuid.UUID, destinationType commonaddress.Type) (bool, error) {
	switch {
	case option == call.AnonymousOptionYes:
		return true, nil

	case option == call.AnonymousOptionYesTel:
		return destinationType == commonaddress.TypeTel, nil

	case option == call.AnonymousOptionNo, destinationType != commonaddress.TypeTel, masterCallID == uuid.Nil:
		return false, nil
	}

	master, err := h.Get(ctx, masterCallID)
	if err != nil {
		if isNotFoundErr(err) {
			return false, nil
		}
		return false, errors.Wrapf(err, "could not check the privacy request of the master call. master_call_id: %s", masterCallID)
	}

	return master.IsCallerIDPrivacyRequested(), nil
}
