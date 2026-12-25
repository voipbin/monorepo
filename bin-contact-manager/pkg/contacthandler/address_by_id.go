package contacthandler

import (
	"context"
	stderrors "errors"
	"fmt"
	"strings"

	"github.com/gofrs/uuid"

	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"

	"monorepo/bin-contact-manager/models/contact"
	"monorepo/bin-contact-manager/pkg/dbhandler"
)

// addressMoveRetries bounds the retries when the address moves (claimed or
// deleted) between the read and the write.
const addressMoveRetries = 3

func addressNotFoundError() error {
	return cerrors.NotFound(
		commonoutline.ServiceNameContactManager,
		"ADDRESS_NOT_FOUND",
		"The address was not found.",
	).Wrap(dbhandler.ErrNotFound)
}

// prepareAddressFields normalizes and validates the fields of an address update
// in place.
func prepareAddressFields(t commonaddress.Type, fields map[string]any) error {
	if target, ok := fields["target"].(string); ok {
		target = normalizeTarget(t, target)
		if strings.TrimSpace(target) == "" {
			return cerrors.InvalidArgument(
				commonoutline.ServiceNameContactManager,
				"ADDRESS_TARGET_INVALID",
				"The address target must not be empty.",
			)
		}
		fields["target"] = target
	}

	for _, key := range []string{"target", "name", "detail"} {
		if v, ok := fields[key].(string); ok {
			if err := validateAddressFields(v); err != nil {
				return err
			}
		}
	}

	return nil
}

// UpdateAddressByID updates an address by its id, linked to a contact or not.
// The stored row decides which of the two it is. An unresolved address has no
// ownership period and no event, and cannot be primary.
func (h *contactHandler) UpdateAddressByID(ctx context.Context, customerID, addressID uuid.UUID, fields map[string]any) (*contact.Address, error) {
	for range addressMoveRetries {
		addr, err := h.db.AddressGet(ctx, customerID, addressID)
		if err != nil {
			return nil, err // ErrNotFound → 404
		}

		if addr.ContactID != uuid.Nil {
			if _, err := h.UpdateAddress(ctx, addr.ContactID, addressID, fields); err != nil {
				return nil, err
			}
			return h.db.AddressGet(ctx, customerID, addressID)
		}

		if primary, ok := fields["is_primary"].(bool); ok && primary {
			return nil, cerrors.InvalidArgument(
				commonoutline.ServiceNameContactManager,
				"ADDRESS_PRIMARY_INVALID",
				"An address without a contact cannot be primary.",
			)
		}
		if err := prepareAddressFields(addr.Type, fields); err != nil {
			return nil, err
		}

		err = h.db.AddressUpdateUnresolved(ctx, customerID, addressID, fields)
		if stderrors.Is(err, dbhandler.ErrStaleTarget) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("could not update address: %w", addressConflictError(err))
		}
		return h.db.AddressGet(ctx, customerID, addressID)
	}

	return nil, fmt.Errorf("could not update address: the address kept changing. address_id: %s", addressID)
}

// RemoveAddressByID removes an address by its id. For a linked address it
// returns the updated contact, for an unresolved one the removed address.
func (h *contactHandler) RemoveAddressByID(ctx context.Context, customerID, addressID uuid.UUID) (*contact.Contact, *contact.Address, error) {
	for range addressMoveRetries {
		addr, err := h.db.AddressGet(ctx, customerID, addressID)
		if err != nil {
			return nil, nil, err // ErrNotFound → 404
		}

		if addr.ContactID != uuid.Nil {
			c, err := h.RemoveAddress(ctx, addr.ContactID, addressID)
			return c, nil, err
		}

		err = h.db.AddressDeleteUnresolved(ctx, customerID, addressID)
		if stderrors.Is(err, dbhandler.ErrStaleTarget) {
			continue
		}
		if err != nil {
			return nil, nil, fmt.Errorf("could not delete address: %w", err)
		}
		return nil, addr, nil
	}

	return nil, nil, fmt.Errorf("could not delete address: the address kept changing. address_id: %s", addressID)
}
