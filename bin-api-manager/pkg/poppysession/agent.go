package poppysession

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"monorepo/bin-api-manager/models/poppy"

	"github.com/sirupsen/logrus"
)

// errLookup marks a failed lookup of an agent whose cause is on the side of the agent (its host, its documents).
var errLookup = errors.New("the agent identity could not be fetched")

const jwksURIMaxLength = 2048

// validateClientID validates the client id of an agent: the URL of its client metadata document.
func validateClientID(raw string) (*url.URL, error) {
	if raw == "" || len(raw) > poppy.ClientIDMaxLength {
		return nil, fmt.Errorf("the client id has a wrong length")
	}

	return validateAgentURL(raw)
}

// validateJWKSURI validates the jwks_uri of a client metadata document: https, port 443, the host of the client id.
func validateJWKSURI(raw string, client *url.URL) (*url.URL, error) {
	if raw == "" || len(raw) > jwksURIMaxLength {
		return nil, fmt.Errorf("the jwks_uri has a wrong length")
	}

	u, err := validateAgentURL(raw)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(u.Hostname(), client.Hostname()) {
		return nil, fmt.Errorf("the jwks_uri is not on the host of the client id")
	}

	return u, nil
}

func validateAgentURL(raw string) (*url.URL, error) {
	if strings.ContainsAny(raw, "?#\\ \t\r\n") {
		return nil, fmt.Errorf("the URL has a query, a fragment or a character that is not allowed")
	}

	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("the URL does not parse")
	}
	if u.Scheme != "https" || u.Opaque != "" || u.User != nil || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("the URL is not a plain https URL")
	}
	if port := u.Port(); port != "" && port != "443" {
		return nil, fmt.Errorf("the URL port is not 443")
	}

	host := u.Hostname()
	if host == "" || strings.Contains(host, "%") {
		return nil, fmt.Errorf("the URL host is not a name")
	}
	if _, errAddr := netip.ParseAddr(host); errAddr == nil {
		return nil, fmt.Errorf("the URL host is an IP address")
	}

	for _, seg := range strings.Split(u.EscapedPath(), "/") {
		if seg == "." || seg == ".." {
			return nil, fmt.Errorf("the URL path has a dot segment")
		}
	}

	return u, nil
}

// agentKeys returns the key set of the agent: from the cache when its set does, or by a lookup.
// does tells whether a cached set has what the caller needs (a key id, or a verifying key).
// poppy.ErrBusy means that no lookup slot was free; errLookup means a failed lookup by the agent's side.
func (v *verifier) agentKeys(ctx context.Context, clientID string, does func([]poppy.AgentKey) bool) ([]poppy.AgentKey, error) {
	log := logrus.WithFields(logrus.Fields{"func": "agentKeys"})
	now := v.now()

	rec, err := v.cache.PoppyAgentGet(ctx, clientID)
	if err != nil {
		log.Debugf("Could not read the agent record, treating it as a miss. err: %v", err)
		rec = nil
	}

	if rec != nil && len(rec.Keys) > 0 && now.Sub(time.Unix(rec.FetchedAt, 0)) > recordLifetime {
		rec = nil
	}

	if rec != nil && len(rec.Keys) == 0 {
		if rec.Failed && now.Sub(time.Unix(rec.RefreshedAt, 0)) < failedLifetime {
			return nil, errLookup
		}
		rec = nil
	}

	if rec == nil {
		return v.lookup(ctx, clientID, nil)
	}

	if does(rec.Keys) || now.Sub(time.Unix(rec.RefreshedAt, 0)) < refreshInterval {
		return rec.Keys, nil
	}

	keys, err := v.lookup(ctx, clientID, rec)
	if err != nil {
		if errors.Is(err, errLookup) {
			return rec.Keys, nil
		}
		return nil, err
	}

	return keys, nil
}

// hostSlotKey returns the name that the per host slots count under: the host in lower case without the
// trailing dot, so that every notation of one host shares the limit.
func hostSlotKey(u *url.URL) string {
	return strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
}

func hasKID(keys []poppy.AgentKey, kid string) bool {
	for _, k := range keys {
		if k.KID == kid {
			return true
		}
	}

	return false
}

// lookup fetches the identity of the agent. Callers that ask for the same client id at the same time share one fetch,
// which runs on its own context, so that one cancelled request does not fail the others.
func (v *verifier) lookup(ctx context.Context, clientID string, prior *poppy.AgentRecord) ([]poppy.AgentKey, error) {
	ch := v.group.DoChan(clientID, func() (any, error) { //nolint:contextcheck // intentionally detached from the caller ctx, so one cancelled request does not fail the others
		fetchCtx, cancel := context.WithTimeout(context.Background(), v.slotWait+2*v.fetchTimeout)
		defer cancel()

		return v.fetchAndStore(fetchCtx, clientID, prior)
	})

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res := <-ch:
		if res.Err != nil {
			return nil, res.Err
		}
		keys, _ := res.Val.([]poppy.AgentKey)
		return keys, nil
	}
}

func (v *verifier) fetchAndStore(ctx context.Context, clientID string, prior *poppy.AgentRecord) ([]poppy.AgentKey, error) {
	log := logrus.WithFields(logrus.Fields{"func": "fetchAndStore"})

	u, err := validateClientID(clientID)
	if err != nil {
		return nil, errLookup
	}

	slotCtx, slotCancel := context.WithTimeout(ctx, v.slotWait)
	release, err := v.limit.acquire(slotCtx, hostSlotKey(u), prior != nil)
	slotCancel()
	if err != nil {
		return nil, err
	}
	defer release()

	keys, errFetch := v.fetchKeys(ctx, clientID, u)
	now := v.now()

	if errFetch != nil {
		log.Debugf("The lookup of the agent failed. err: %v", errFetch)

		if prior != nil && len(prior.Keys) > 0 {
			rec := *prior
			rec.RefreshedAt = now.Unix()
			if ttl := recordLifetime - now.Sub(time.Unix(rec.FetchedAt, 0)); ttl > 0 {
				v.store(ctx, clientID, &rec, ttl)
			}
		} else {
			v.store(ctx, clientID, &poppy.AgentRecord{FetchedAt: now.Unix(), RefreshedAt: now.Unix(), Failed: true}, failedLifetime)
		}

		return nil, errLookup
	}

	v.store(ctx, clientID, &poppy.AgentRecord{FetchedAt: now.Unix(), RefreshedAt: now.Unix(), Keys: keys}, recordLifetime)

	return keys, nil
}

// storeTimeout bounds one write of an agent record. The write has a budget of its own, so that a lookup that
// used up the time of its fetches still records its result.
const storeTimeout = 2 * time.Second

func (v *verifier) store(ctx context.Context, clientID string, rec *poppy.AgentRecord, ttl time.Duration) {
	storeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer cancel()

	if err := v.cache.PoppyAgentSet(storeCtx, clientID, rec, ttl); err != nil {
		logrus.WithField("func", "store").Debugf("Could not store the agent record. err: %v", err)
	}
}

// fetchKeys reads the client metadata document and the key set of the agent.
func (v *verifier) fetchKeys(ctx context.Context, clientID string, client *url.URL) ([]poppy.AgentKey, error) {
	var meta map[string]any
	if err := v.getJSON(ctx, clientID, &meta); err != nil {
		return nil, err
	}

	if id, _ := meta["client_id"].(string); id != clientID {
		return nil, fmt.Errorf("the client_id of the document is not the client id")
	}

	rawURI, _ := meta["jwks_uri"].(string)
	jwksURL, err := validateJWKSURI(rawURI, client)
	if err != nil {
		return nil, err
	}

	var set struct {
		Keys []any `json:"keys"`
	}
	if errGet := v.getJSON(ctx, jwksURL.String(), &set); errGet != nil {
		return nil, errGet
	}

	return parseKeySet(set.Keys)
}

// parseKeySet validates a key set: at most 32 keys, a repeated kid makes the whole set invalid,
// and a key that does not fit the rules is skipped.
func parseKeySet(raw []any) ([]poppy.AgentKey, error) {
	if len(raw) > keysMax {
		return nil, fmt.Errorf("the key set has too many keys")
	}

	seen := map[string]bool{}
	res := []poppy.AgentKey{}
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}

		if kid, isString := m["kid"].(string); isString && kid != "" {
			if seen[kid] {
				return nil, fmt.Errorf("the key set repeats a kid")
			}
			seen[kid] = true
		}

		if k, valid := agentKey(m); valid {
			res = append(res, k)
		}
	}

	if len(res) == 0 {
		return nil, fmt.Errorf("the key set has no usable key")
	}

	return res, nil
}

func (v *verifier) getJSON(ctx context.Context, rawURL string, out any) error {
	reqCtx, cancel := context.WithTimeout(ctx, v.fetchTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")

	resp, err := v.client.Do(req)
	if err != nil {
		return fmt.Errorf("the request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the status is %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, documentMaxBytes+1))
	if err != nil {
		return fmt.Errorf("could not read the body: %w", err)
	}
	if len(body) > documentMaxBytes {
		return fmt.Errorf("the document is too large")
	}

	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("the document is not valid JSON: %w", err)
	}

	return nil
}
