package servicehandler

import (
	"context"

	amagent "monorepo/bin-agent-manager/models/agent"
	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	tmtag "monorepo/bin-tag-manager/models/tag"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
)

// ServiceAgentTagList returns a list of tags for the service agent's customer.
func (h *serviceHandler) ServiceAgentTagList(ctx context.Context, a *auth.AuthIdentity, size uint64, token string) ([]*tmtag.WebhookMessage, error) {
	if !a.IsAgent() {
		return nil, serviceerrors.ErrAuthenticationRequired
	}

	log := logrus.WithFields(logrus.Fields{
		"func":        "ServiceAgentTagList",
		"customer_id": a.CustomerID,
		"username":    a.DisplayName(),
		"size":        size,
		"token":       token,
	})

	if token == "" {
		token = h.utilHandler.TimeGetCurTime()
	}

	if !h.hasPermission(ctx, a, a.CustomerID, amagent.PermissionAll) {
		log.Info("The agent has no permission.")
		return nil, serviceerrors.ErrPermissionDenied
	}

	filters := map[tmtag.Field]any{
		tmtag.FieldCustomerID: a.CustomerID,
		tmtag.FieldDeleted:    false,
	}
	tmps, err := h.reqHandler.TagV1TagList(ctx, token, size, filters)
	if err != nil {
		log.Errorf("Could not get tags. err: %v", err)
		return nil, err
	}

	res := []*tmtag.WebhookMessage{}
	for _, ta := range tmps {
		t := ta.ConvertWebhookMessage()
		res = append(res, t)
	}

	return res, nil
}

// ServiceAgentTagGet returns the given tag info.
func (h *serviceHandler) ServiceAgentTagGet(ctx context.Context, a *auth.AuthIdentity, tagID uuid.UUID) (*tmtag.WebhookMessage, error) {
	if !a.IsAgent() {
		return nil, serviceerrors.ErrAuthenticationRequired
	}

	log := logrus.WithFields(logrus.Fields{
		"func":        "ServiceAgentTagGet",
		"customer_id": a.CustomerID,
		"username":    a.DisplayName(),
		"tag_id":      tagID,
	})

	t, err := h.tagGet(ctx, tagID)
	if err != nil {
		log.Errorf("Could not get tag info. err: %v", err)
		return nil, err
	}
	log.WithField("tag", t).Debugf("Retrieved tag info. tag_id: %s", t.ID)

	if !h.hasPermission(ctx, a, t.CustomerID, amagent.PermissionAll) {
		log.Info("The agent has no permission.")
		return nil, serviceerrors.ErrPermissionDenied
	}

	res := t.ConvertWebhookMessage()
	return res, nil
}
