package contacthandler

import (
	stderrors "errors"
	"strings"
	"unicode/utf8"

	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"

	"monorepo/bin-contact-manager/pkg/dbhandler"
)

// addressFieldMaxLength is the column size of target, name and detail.
const addressFieldMaxLength = 255

// validateAddressFields rejects values that do not fit the address columns.
func validateAddressFields(values ...string) error {
	for _, v := range values {
		if utf8.RuneCountInString(v) > addressFieldMaxLength {
			return cerrors.InvalidArgument(
				commonoutline.ServiceNameContactManager,
				"ADDRESS_FIELD_TOO_LONG",
				"The address target, name and detail must be at most 255 characters.",
			)
		}
	}
	return nil
}

// validateTarget rejects a target that is empty after normalization.
func validateTarget(target string) error {
	if strings.TrimSpace(target) == "" {
		return cerrors.InvalidArgument(
			commonoutline.ServiceNameContactManager,
			"ADDRESS_TARGET_INVALID",
			"The address target must not be empty.",
		)
	}
	return nil
}

// normalizeTarget returns the stored form of an address target.
func normalizeTarget(t commonaddress.Type, target string) string {
	switch t {
	case commonaddress.TypeTel:
		return normalizeE164("", target)
	case commonaddress.TypeEmail:
		res, _ := commonaddress.NormalizeTarget(commonaddress.TypeEmail, target)
		return res
	default:
		return target
	}
}

// addressConflictError turns the two "someone else has this target" errors of
// the dbhandler into the 409 answer. Other errors are returned unchanged.
func addressConflictError(err error) error {
	if stderrors.Is(err, dbhandler.ErrDuplicateTarget) || stderrors.Is(err, dbhandler.ErrConflict) {
		return cerrors.AlreadyExists(
			commonoutline.ServiceNameContactManager,
			"ADDRESS_ALREADY_EXISTS",
			"An address with this type and target already exists for this customer.",
		).Wrap(err)
	}
	return err
}
