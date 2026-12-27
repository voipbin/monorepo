package signinhandler

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/gofrs/uuid"

	commonidentity "monorepo/bin-common-handler/models/identity"

	"monorepo/bin-poppy-manager/models/poppy"
	"monorepo/bin-poppy-manager/models/signin"
	"monorepo/bin-poppy-manager/pkg/dbhandler"
)

// userCodeAttempts is how often a new user code is drawn when one is already in use.
const userCodeAttempts = 5

// DeviceCodeCreate starts a device authorization.
func (h *signinHandler) DeviceCodeCreate(ctx context.Context, poppyID uuid.UUID, clientID string, scopes []string) (*signin.DeviceAuthorization, error) {
	if !isClientID(clientID) {
		return nil, errInvalidRequest("The client id is invalid.")
	}

	p, err := h.config(ctx, poppyID)
	if err != nil {
		return nil, err
	}
	if err := checkNewSignIn(p, clientID); err != nil {
		return nil, err
	}
	asked, ok := subset(scopes, p.ScopeNames())
	if !ok {
		return nil, errInvalidScope()
	}

	deviceCode, err := newSecret()
	if err != nil {
		return nil, fmt.Errorf("could not generate a device code. err: %w", err)
	}
	expire := h.utilHandler.TimeNow().Add(signin.DeviceCodeTTL)

	for attempt := 0; ; attempt++ {
		userCode, err := newUserCode()
		if err != nil {
			return nil, fmt.Errorf("could not generate a user code. err: %w", err)
		}

		err = h.db.SigninDeviceCodeCreate(ctx, &signin.DeviceCode{
			DeviceCodeHash: hash(deviceCode),
			PoppyID:        p.ID,
			UserCodeHash:   hash(userCode),
			ClientID:       clientID,
			Scopes:         asked,
			Status:         signin.DeviceCodeStatusPending,
			TMExpire:       &expire,
		})
		if err == nil {
			return &signin.DeviceAuthorization{
				DeviceCode: deviceCode,
				UserCode:   formatUserCode(userCode),
				ExpiresIn:  int(signin.DeviceCodeTTL / time.Second),
				Interval:   int(signin.PollInterval / time.Second),
			}, nil
		}
		if !dbhandler.IsErrDuplicate(err) || attempt == userCodeAttempts-1 {
			return nil, fmt.Errorf("could not store the device code. err: %w", err)
		}
	}
}

// userRequest returns the not expired device code of the typed user code, with its configuration.
func (h *signinHandler) userRequest(ctx context.Context, poppyID uuid.UUID, userCode string) (*signin.DeviceCode, *poppy.Poppy, error) {
	p, err := h.config(ctx, poppyID)
	if err != nil {
		return nil, nil, err
	}

	dc, err := h.db.SigninDeviceCodeGetByUserCode(ctx, p.ID, hash(normalizeUserCode(userCode)))
	if errors.Is(err, dbhandler.ErrNotFound) {
		return nil, nil, errUserCodeNotFound()
	} else if err != nil {
		return nil, nil, fmt.Errorf("could not get the device code. err: %w", err)
	}
	if h.isPast(dc.TMExpire) {
		return nil, nil, errUserCodeNotFound()
	}

	return dc, p, nil
}

func deviceRequest(dc *signin.DeviceCode, status signin.DeviceCodeStatus) *signin.DeviceRequest {
	return &signin.DeviceRequest{
		ClientID: dc.ClientID,
		Scopes:   dc.Scopes,
		Status:   status,
		TMExpire: dc.TMExpire,
	}
}

// DeviceCodeLookup returns what the user code asks for.
func (h *signinHandler) DeviceCodeLookup(ctx context.Context, poppyID uuid.UUID, userCode string) (*signin.DeviceRequest, error) {
	dc, p, err := h.userRequest(ctx, poppyID, userCode)
	if err != nil {
		return nil, err
	}
	if err := checkNewSignIn(p, dc.ClientID); err != nil {
		return nil, err
	}

	return deviceRequest(dc, dc.Status), nil
}

// DeviceCodeApprove approves the request of the user code.
func (h *signinHandler) DeviceCodeApprove(ctx context.Context, poppyID uuid.UUID, userCode string, phoneNumber string, email string, scopes []string) (*signin.DeviceRequest, error) {
	if !isAccount(phoneNumber, email) {
		return nil, errInvalidRequest("The account is invalid.")
	}

	dc, p, err := h.userRequest(ctx, poppyID, userCode)
	if err != nil {
		return nil, err
	}
	if dc.Status != signin.DeviceCodeStatusPending {
		return nil, errUserCodeNotFound()
	}
	if err := checkNewSignIn(p, dc.ClientID); err != nil {
		return nil, err
	}
	if err := checkAccountMethod(p, phoneNumber, email); err != nil {
		return nil, err
	}
	granted, ok := subset(scopes, effectiveScopes(p, dc.Scopes))
	if !ok {
		return nil, errInvalidScope()
	}

	// the grant ends with the device code until the code is redeemed
	approved, err := h.db.SigninDeviceCodeApprove(ctx, dc.DeviceCodeHash, &signin.Grant{
		Identity: commonidentity.Identity{
			ID:         h.utilHandler.UUIDCreate(),
			CustomerID: p.CustomerID,
		},
		PoppyID:     p.ID,
		ClientID:    dc.ClientID,
		PhoneNumber: phoneNumber,
		Email:       email,
		Scopes:      granted,
		TMExpire:    dc.TMExpire,
	})
	if err != nil {
		return nil, fmt.Errorf("could not approve the device code. err: %w", err)
	}
	if !approved {
		return nil, errUserCodeNotFound()
	}

	res := deviceRequest(dc, signin.DeviceCodeStatusApproved)
	res.Scopes = granted

	return res, nil
}

// DeviceCodeDeny denies the request of the user code.
func (h *signinHandler) DeviceCodeDeny(ctx context.Context, poppyID uuid.UUID, userCode string) (*signin.DeviceRequest, error) {
	dc, _, err := h.userRequest(ctx, poppyID, userCode)
	if err != nil {
		return nil, err
	}

	denied, err := h.db.SigninDeviceCodeDeny(ctx, dc.DeviceCodeHash)
	if err != nil {
		return nil, fmt.Errorf("could not deny the device code. err: %w", err)
	}
	if !denied {
		return nil, errUserCodeNotFound()
	}

	return deviceRequest(dc, signin.DeviceCodeStatusDenied), nil
}

// DeviceCodePoll exchanges an approved device code for a refresh token.
//
//nolint:gocyclo // the checks of one poll, in the order the protocol needs them
func (h *signinHandler) DeviceCodePoll(ctx context.Context, poppyID uuid.UUID, deviceCode string, clientID string) (*signin.TokenGrant, error) {
	dc, err := h.db.SigninDeviceCodeGet(ctx, hash(deviceCode))
	if errors.Is(err, dbhandler.ErrNotFound) {
		return nil, errInvalidGrant()
	} else if err != nil {
		return nil, fmt.Errorf("could not get the device code. err: %w", err)
	}
	if dc.PoppyID != poppyID || dc.ClientID != clientID {
		return nil, errInvalidGrant()
	}
	if dc.Status == signin.DeviceCodeStatusConsumed && dc.GrantID != nil {
		return nil, h.revokeReused(ctx, *dc.GrantID, reuseDeviceCode)
	}
	if h.isPast(dc.TMExpire) {
		return nil, errPrecondition(reasonExpiredToken, "The device code expired.")
	}

	notAfter := h.utilHandler.TimeNow().Add(-(signin.PollInterval - signin.PollIntervalSlack))
	ok, err := h.db.SigninDeviceCodePollMark(ctx, dc.DeviceCodeHash, notAfter)
	if err != nil {
		return nil, fmt.Errorf("could not record the poll. err: %w", err)
	}
	if !ok {
		return nil, errPrecondition(reasonSlowDown, "Poll less often.")
	}

	switch dc.Status {
	case signin.DeviceCodeStatusPending:
		return nil, errPrecondition(reasonAuthorizationPending, "The user has not decided yet.")
	case signin.DeviceCodeStatusDenied:
		return nil, errPrecondition(reasonAccessDenied, "The user denied the request.")
	case signin.DeviceCodeStatusApproved:
	default:
		return nil, errInvalidGrant()
	}
	if dc.GrantID == nil {
		return nil, errInvalidGrant()
	}

	g, err := h.grant(ctx, *dc.GrantID, poppyID, clientID)
	if err != nil {
		return nil, err
	}
	if !h.isLive(g) {
		return nil, errInvalidGrant()
	}

	p, err := h.config(ctx, poppyID)
	if err != nil {
		return nil, err
	}
	if err := checkNewSignIn(p, clientID); err != nil {
		return nil, err
	}
	if err := checkAccountMethod(p, g.PhoneNumber, g.Email); err != nil {
		return nil, err
	}
	scopes := effectiveScopes(p, g.Scopes)
	if len(scopes) == 0 {
		return nil, errInvalidScope()
	}
	if _, err := h.signer(ctx, p); err != nil {
		return nil, err
	}

	secret, err := newSecret()
	if err != nil {
		return nil, fmt.Errorf("could not generate a refresh token. err: %w", err)
	}
	grantExpire := h.utilHandler.TimeNow().Add(signin.GrantTTL)

	return h.exchange(ctx, &dbhandler.SigninExchange{
		GrantID:        g.ID,
		DeviceCodeHash: dc.DeviceCodeHash,
		GrantExpire:    &grantExpire,
	}, g, scopes, secret)
}
