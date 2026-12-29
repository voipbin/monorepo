package contacthandler

import (
	"context"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-registrar-manager/models/astcontact"
)

// ContactGetsByExtension returns list of contacts
func (h *contactHandler) ContactGetsByExtension(ctx context.Context, customerID uuid.UUID, ext string) ([]*astcontact.AstContact, error) {
	logrus.Debugf("Getting a contact info. endpoint: %s", ext)

	// read path: lookup-only endpoint reconstruction (never creates a domain row)
	endpoint, err := h.customerDomainHandler.EndpointGet(ctx, customerID, ext)
	if err != nil {
		logrus.Errorf("Could not get endpoint info. extension: %s, err: %v", ext, err)
		return nil, errors.Wrap(err, "could not get endpoint")
	}

	contacts, err := h.dbAst.AstContactGetsByEndpoint(ctx, endpoint)
	if err != nil {
		logrus.Errorf("Could not get contacts info. endpoint: %s, target_endpoint: %s, err: %v", ext, endpoint, err)
		return nil, err
	}

	return contacts, err
}

// ContactRefreshByEndpoint does nothing and returns success.
//
// Contacts are read from the database on every request, so there is nothing to
// refresh. It stays because the PUT /v1/contacts request is still sent on
// ContactStatusChange events.
func (h *contactHandler) ContactRefreshByEndpoint(ctx context.Context, customerID uuid.UUID, ext string) error {
	logrus.WithFields(logrus.Fields{
		"func":        "ContactRefreshByEndpoint",
		"customer_id": customerID,
		"extension":   ext,
	}).Debug("Nothing to refresh. The contacts are not cached.")

	return nil
}
