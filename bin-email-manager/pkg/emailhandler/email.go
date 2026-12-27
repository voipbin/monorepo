package emailhandler

import (
	"context"
	stderrors "errors"
	"fmt"

	bmbilling "monorepo/bin-billing-manager/models/billing"
	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-email-manager/models/email"
	"monorepo/bin-email-manager/pkg/dbhandler"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
)

func (h *emailHandler) Create(
	ctx context.Context,
	customerID uuid.UUID,
	activeflowID uuid.UUID,
	destinations []commonaddress.Address,
	subject string,
	content string,
	attachments []email.Attachment,
) (*email.Email, error) {
	if err := h.validateSend(ctx, customerID, destinations, attachments); err != nil {
		var refused *sendRefusal
		if stderrors.As(err, &refused) {
			// the errors of this path keep their untyped shape.
			return nil, refused.cause
		}
		return nil, err
	}

	res, err := h.create(ctx, customerID, activeflowID, email.ProviderTypeNone, defaultSource, destinations, subject, content, attachments)
	if err != nil {
		return nil, errors.Wrapf(err, "could not create email")
	}

	// send the email in go routine
	go h.Send(context.Background(), res) //nolint:contextcheck,gosec // G118: the send must outlive the request, so it runs on a detached context on purpose

	return res, nil
}

// CreateRedacted sends an email like Create, but the stored record, its events and the returned value hold a
// placeholder instead of the subject and the content. The real text is given to the providers only.
//
// Unlike Create, every error is typed: a refusal of the request (destination, identity, balance) is a client error
// and everything else is internal, so the caller can tell a temporary failure from a refusal.
func (h *emailHandler) CreateRedacted(
	ctx context.Context,
	customerID uuid.UUID,
	activeflowID uuid.UUID,
	destinations []commonaddress.Address,
	subject string,
	content string,
) (*email.Email, error) {
	internal := func(err error) error {
		return cerrors.Internal(commonoutline.ServiceNameEmailManager, "EMAIL_SEND_FAILED", "Could not send the email.").Wrap(err)
	}

	if err := h.validateSend(ctx, customerID, destinations, nil); err != nil {
		var refused *sendRefusal
		if stderrors.As(err, &refused) {
			return nil, refused.typed
		}
		return nil, internal(err)
	}

	res, err := h.create(ctx, customerID, activeflowID, email.ProviderTypeNone, defaultSource, destinations, email.SubjectRedacted, email.ContentRedacted, nil)
	if err != nil {
		return nil, internal(err)
	}

	// the record is being published on another goroutine, so the real text goes to a copy.
	out := *res
	out.Subject = subject
	out.Content = content
	go h.send(context.Background(), &out, true) //nolint:contextcheck,gosec // G118: the send must outlive the request, so it runs on a detached context on purpose

	return res, nil
}

// sendRefusal is the refusal of a send request. cause is the untyped error that Create answers, typed is the one
// that CreateRedacted answers.
type sendRefusal struct {
	cause error
	typed error
}

func (e *sendRefusal) Error() string { return e.cause.Error() }

// validateSend checks a send request. A refusal is a *sendRefusal; any other error is a failure of the check.
func (h *emailHandler) validateSend(ctx context.Context, customerID uuid.UUID, destinations []commonaddress.Address, attachments []email.Attachment) error {
	// Canonicalize destinations through the shared address normalization
	// authority BEFORE validation (Normalize-then-Validate). Email normalization
	// is lossless; the error is discarded. Normalize by index (range copy would
	// discard the result).
	for i := range destinations {
		destinations[i].Target, _ = commonaddress.NormalizeTarget(destinations[i].Type, destinations[i].Target)
	}

	// validate destinations
	for _, destination := range destinations {
		if !h.validateEmailAddress(destination) {
			return &sendRefusal{
				cause: errors.New("destination is not valid"),
				typed: cerrors.InvalidArgument(commonoutline.ServiceNameEmailManager, "EMAIL_DESTINATION_INVALID", "The destination is not valid."),
			}
		}
	}

	// gate: customer identity verification (fail-closed for unverified customers)
	if !h.validateCustomerIdentityVerified(ctx, customerID) {
		return &sendRefusal{
			cause: fmt.Errorf("customer identity verification required to send email"),
			typed: cerrors.FailedPrecondition(commonoutline.ServiceNameEmailManager, "EMAIL_CUSTOMER_NOT_VERIFIED", "Customer identity verification is required to send email."),
		}
	}

	// validate the attachments (owner, state, count and total size) before anything is created.
	if err := validateAttachments(ctx, h.reqHandler, customerID, attachments); err != nil {
		return err
	}

	// validate balance before sending
	valid, err := h.reqHandler.BillingV1AccountIsValidBalanceByCustomerID(ctx, customerID, bmbilling.ReferenceTypeEmail, "", len(destinations))
	if err != nil {
		return errors.Wrap(err, "could not validate the customer's balance")
	}
	if !valid {
		return &sendRefusal{
			cause: errors.New("insufficient balance for email"),
			typed: cerrors.PaymentRequired(commonoutline.ServiceNameEmailManager, "EMAIL_INSUFFICIENT_BALANCE", "The balance is not enough to send the email."),
		}
	}

	return nil
}

// List returns list of emails
func (h *emailHandler) List(ctx context.Context, token string, size uint64, filters map[email.Field]any) ([]*email.Email, error) {
	res, err := h.db.EmailList(ctx, token, size, filters)
	if err != nil {
		return nil, errors.Wrapf(err, "could not get emails")
	}

	return res, nil
}

// Delete deletes the email
func (h *emailHandler) Delete(ctx context.Context, id uuid.UUID) (*email.Email, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":     "Delete",
		"email_id": id,
	})
	log.Debug("Deleting the email.")

	err := h.db.EmailDelete(ctx, id)
	if err != nil {
		return nil, errors.Wrapf(err, "could not delete email")
	}

	res, err := h.db.EmailGet(ctx, id)
	if err != nil {
		return nil, errors.Wrapf(err, "could not get deleted email")
	}

	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, email.EventTypeDeleted, res)
	return res, nil
}

// Get returns email info.
//
// When the underlying DB layer returns dbhandler.ErrNotFound, Get returns a
// typed *cerrors.VoipbinError (Status=NotFound) so the api-manager edge can
// recover the upstream domain/reason via errors.As.
func (h *emailHandler) Get(ctx context.Context, id uuid.UUID) (*email.Email, error) {
	res, err := h.db.EmailGet(ctx, id)
	if err != nil {
		if stderrors.Is(err, dbhandler.ErrNotFound) {
			return nil, cerrors.NotFound(
				commonoutline.ServiceNameEmailManager,
				"EMAIL_NOT_FOUND",
				"The email was not found.",
			).Wrap(err)
		}
		return nil, errors.Wrapf(err, "could not get email")
	}

	return res, nil
}

func (h *emailHandler) create(
	ctx context.Context,
	customerID uuid.UUID,
	activeflowID uuid.UUID,
	providerType email.ProviderType,
	source *commonaddress.Address,
	destinations []commonaddress.Address,
	subject string,
	content string,
	attachments []email.Attachment,
) (*email.Email, error) {

	id := h.utilHandler.UUIDCreate()
	e := &email.Email{
		Identity: commonidentity.Identity{
			ID:         id,
			CustomerID: customerID,
		},

		ActiveflowID: activeflowID,

		ProviderType:        providerType,
		ProviderReferenceID: "",

		Source:       source,
		Destinations: destinations,

		Status:  email.StatusInitiated,
		Subject: subject,
		Content: content,

		Attachments: attachments,
	}

	if errCreate := h.db.EmailCreate(ctx, e); errCreate != nil {
		return nil, errors.Wrapf(errCreate, "could not create email.")
	}

	res, err := h.Get(ctx, id)
	if err != nil {
		return nil, errors.Wrapf(err, "could not get created email.")
	}
	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, email.EventTypeCreated, res)

	return res, nil
}

// UpdateProvider records the provider that sent the email and its reference id.
func (h *emailHandler) UpdateProvider(ctx context.Context, id uuid.UUID, providerType email.ProviderType, providerReferenceID string) error {

	if errUpdate := h.db.EmailUpdateProvider(ctx, id, providerType, providerReferenceID); errUpdate != nil {
		return errors.Wrapf(errUpdate, "could not update provider.")
	}

	return nil
}

func (h *emailHandler) UpdateStatus(ctx context.Context, id uuid.UUID, status email.Status) (*email.Email, error) {

	if errUpdate := h.db.EmailUpdateStatus(ctx, id, status); errUpdate != nil {
		return nil, errors.Wrapf(errUpdate, "could not update status.")
	}

	res, err := h.Get(ctx, id)
	if err != nil {
		return nil, errors.Wrapf(err, "could not get updated email.")
	}

	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, email.EventTypeUpdated, res)
	return res, nil
}
