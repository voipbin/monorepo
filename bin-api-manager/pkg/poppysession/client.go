package poppysession

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"monorepo/bin-api-manager/models/poppy"

	"github.com/sirupsen/logrus"
)

const (
	// clientDocLifetime is how long the client metadata of a sign-in is cached.
	clientDocLifetime = 5 * time.Minute

	redirectURIsMax = 32
)

// ErrClientDocument says that the agent has no usable client metadata document.
var ErrClientDocument = errors.New("the client metadata document is not usable")

// ClientDocument returns the name and the redirect URIs of the agent of a sign-in. A failure by the
// agent's side is ErrClientDocument, no free lookup slot is poppy.ErrBusy. The pages that ask for it
// need no authentication, so the lookups have their own slots and cache entries.
func (v *verifier) ClientDocument(ctx context.Context, clientID string) (*poppy.ClientDocument, error) {
	log := logrus.WithFields(logrus.Fields{"func": "ClientDocument"})

	u, err := validateClientID(clientID)
	if err != nil {
		return nil, ErrClientDocument
	}

	sum := sha256.Sum256([]byte(clientID))
	key := hex.EncodeToString(sum[:])

	rec, err := v.cache.PoppyClientDocGet(ctx, key)
	if err != nil {
		log.Debugf("Could not read the client record, treating it as a miss. err: %v", err)
		rec = nil
	}
	if rec != nil {
		if rec.Failed {
			return nil, ErrClientDocument
		}
		return rec, nil
	}

	slotCtx, slotCancel := context.WithTimeout(ctx, v.slotWait)
	release, err := v.clientLimit.acquire(slotCtx, hostSlotKey(u), false)
	slotCancel()
	if err != nil {
		return nil, err
	}
	defer release()

	res, errFetch := v.fetchClientDocument(ctx, clientID)
	if errFetch != nil {
		log.Debugf("The lookup of the client metadata failed. err: %v", errFetch)
		// a request that ends before the answer says nothing about the agent
		if ctx.Err() == nil {
			v.storeClientDoc(ctx, key, &poppy.ClientDocument{Failed: true}, failedLifetime)
		}
		return nil, ErrClientDocument
	}
	v.storeClientDoc(ctx, key, res, clientDocLifetime)

	return res, nil
}

func (v *verifier) storeClientDoc(ctx context.Context, key string, doc *poppy.ClientDocument, ttl time.Duration) {
	if err := v.cache.PoppyClientDocSet(ctx, key, doc, ttl); err != nil {
		logrus.WithFields(logrus.Fields{"func": "storeClientDoc"}).Warnf("Could not cache the client metadata. err: %v", err)
	}
}

func (v *verifier) fetchClientDocument(ctx context.Context, clientID string) (*poppy.ClientDocument, error) {
	var meta map[string]any
	if err := v.getJSON(ctx, clientID, &meta); err != nil {
		return nil, err
	}

	if id, _ := meta["client_id"].(string); id != clientID {
		return nil, fmt.Errorf("the client_id of the document is not the client id")
	}

	res := &poppy.ClientDocument{RedirectURIs: []string{}}
	res.Name, _ = meta["client_name"].(string)
	uris, _ := meta["redirect_uris"].([]any)
	for _, item := range uris {
		uri, ok := item.(string)
		if !ok || uri == "" || len(uri) > poppy.SignInRedirectURIMaxLength {
			continue
		}
		if len(res.RedirectURIs) == redirectURIsMax {
			break
		}
		res.RedirectURIs = append(res.RedirectURIs, uri)
	}

	return res, nil
}
