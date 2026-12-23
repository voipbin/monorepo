package signinhandler

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gofrs/uuid"

	"monorepo/bin-webchat-manager/models/poppy"
	"monorepo/bin-webchat-manager/models/signin"
	"monorepo/bin-webchat-manager/pkg/dbhandler"
)

func rotatedAt(t *testing.T, token string, at time.Time) {
	t.Helper()
	if _, err := testDB.Exec("update webchat_poppy_refresh_tokens set tm_used = ? where token_hash = ?", at.UTC(), hash(token)); err != nil {
		t.Fatalf("could not set tm_used. err: %v", err)
	}
}

func (f *fixture) revoked(t *testing.T, res *signin.TokenGrant) bool {
	t.Helper()
	g, err := f.db.SigninGrantGet(context.Background(), res.Grant.ID)
	if err != nil {
		t.Fatalf("could not get the grant. err: %v", err)
	}

	return g.TMRevoke != nil
}

// An agent that did not get the answer of a rotation gets the same successor with the used token.
func Test_refreshRepeat(t *testing.T) {
	f := newFixture(t)
	first := f.token(t)

	// the answer of this rotation is thrown away: a lost response or a time-out of the request
	second, err := f.rotate(first.RefreshToken)
	if err != nil {
		t.Fatalf("could not rotate. err: %v", err)
	}
	for i := 0; i < 2; i++ {
		repeat, err := f.rotate(first.RefreshToken, "orders.read")
		if err != nil {
			t.Fatalf("could not repeat. err: %v", err)
		}
		if repeat.RefreshToken != second.RefreshToken {
			t.Errorf("A repeat gave another token.")
		}
		if len(repeat.Grant.Scopes) != 1 || repeat.Grant.Scopes[0] != "orders.read" {
			t.Errorf("Wrong scopes. got: %v", repeat.Grant.Scopes)
		}
		if repeat.RefreshTokenExpiresIn <= 0 || repeat.RefreshTokenExpiresIn > int(signin.RefreshTokenTTL/time.Second) {
			t.Errorf("Wrong lifetime. got: %d", repeat.RefreshTokenExpiresIn)
		}
	}
	if f.revoked(t, first) {
		t.Fatalf("A repeat revoked the grant.")
	}
	if _, err := f.rotate(second.RefreshToken); err != nil {
		t.Errorf("could not rotate the successor. err: %v", err)
	}
}

// A repeat of a token that expired since its rotation still gets the successor.
func Test_refreshRepeatExpiredToken(t *testing.T) {
	f := newFixture(t)
	first := f.token(t)
	second, err := f.rotate(first.RefreshToken)
	if err != nil {
		t.Fatalf("could not rotate. err: %v", err)
	}
	expire(t, "webchat_poppy_refresh_tokens", "token_hash", hash(first.RefreshToken))

	repeat, err := f.rotate(first.RefreshToken)
	if err != nil || repeat.RefreshToken != second.RefreshToken {
		t.Errorf("could not repeat. err: %v", err)
	}
}

func Test_refreshRepeatRevokes(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, f *fixture, first, second *signin.TokenGrant)
	}{
		{"after the window", func(t *testing.T, _ *fixture, first, _ *signin.TokenGrant) {
			rotatedAt(t, first.RefreshToken, time.Now().Add(-signin.RefreshRepeatWindow-time.Second))
		}},
		{"the successor was used", func(t *testing.T, f *fixture, _, second *signin.TokenGrant) {
			if _, err := f.rotate(second.RefreshToken); err != nil {
				t.Fatalf("could not rotate. err: %v", err)
			}
		}},
		{"rotated without a seed", func(t *testing.T, _ *fixture, first, _ *signin.TokenGrant) {
			if _, err := testDB.Exec("update webchat_poppy_refresh_tokens set successor_seed = null where token_hash = ?", hash(first.RefreshToken)); err != nil {
				t.Fatalf("could not clear the seed. err: %v", err)
			}
		}},
		{"no successor stored", func(t *testing.T, _ *fixture, _, second *signin.TokenGrant) {
			if _, err := testDB.Exec("delete from webchat_poppy_refresh_tokens where token_hash = ?", hash(second.RefreshToken)); err != nil {
				t.Fatalf("could not delete. err: %v", err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			first := f.token(t)
			second, err := f.rotate(first.RefreshToken)
			if err != nil {
				t.Fatalf("could not rotate. err: %v", err)
			}
			tt.setup(t, f, first, second)
			delta := reuseDelta()

			_, err = f.rotate(first.RefreshToken)
			checkReason(t, err, reasonInvalidGrant)
			expectReuse(t, delta(), 0, 0, 1)
			if !f.revoked(t, first) {
				t.Errorf("The grant was not revoked.")
			}
		})
	}
}

// A repeat passes every check of a rotation; a failed one revokes nothing.
func Test_refreshRepeatRefused(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(t *testing.T, f *fixture, second *signin.TokenGrant)
		scopes  []string
		revoked bool
	}{
		{"revoked grant", func(t *testing.T, f *fixture, second *signin.TokenGrant) {
			if err := f.db.SigninGrantRevoke(context.Background(), second.Grant.ID); err != nil {
				t.Fatalf("could not revoke. err: %v", err)
			}
		}, nil, true},
		{"expired grant", func(t *testing.T, _ *fixture, second *signin.TokenGrant) {
			expire(t, "webchat_poppy_grants", "id", second.Grant.ID.Bytes())
		}, nil, false},
		{"expired successor", func(t *testing.T, _ *fixture, second *signin.TokenGrant) {
			expire(t, "webchat_poppy_refresh_tokens", "token_hash", hash(second.RefreshToken))
		}, nil, false},
		{"blocked client", func(t *testing.T, f *fixture, _ *signin.TokenGrant) {
			blocked := []string{testClient}
			if _, err := f.poppies.Update(context.Background(), f.poppy.CustomerID, f.poppy.ID, "Acme", "", "", nil, uuid.Nil, uuid.Nil, nil, &blocked, poppy.SignInChange{}); err != nil {
				t.Fatalf("could not block. err: %v", err)
			}
		}, nil, false},
		{"scope not granted", func(*testing.T, *fixture, *signin.TokenGrant) {}, []string{"unknown"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			first := f.token(t)
			second, err := f.rotate(first.RefreshToken)
			if err != nil {
				t.Fatalf("could not rotate. err: %v", err)
			}
			tt.setup(t, f, second)

			res, err := f.rotate(first.RefreshToken, tt.scopes...)
			if err == nil || res != nil {
				t.Fatalf("The repeat was accepted.")
			}
			if got := f.revoked(t, first); got != tt.revoked {
				t.Errorf("Wrong revocation. got: %v", got)
			}
		})
	}
}

// hookDB runs a hook before an exchange, or fails the read of a token.
type hookDB struct {
	dbhandler.DBHandler
	before      func()
	failGet     []byte
	unavailable bool
}

func (h *hookDB) SigninExchange(ctx context.Context, e *dbhandler.SigninExchange) (dbhandler.SigninExchangeResult, error) {
	if h.before != nil {
		before := h.before
		h.before = nil
		before()
	}
	if h.unavailable {
		return dbhandler.SigninExchangeUnavailable, nil
	}

	return h.DBHandler.SigninExchange(ctx, e)
}

func (h *hookDB) SigninRefreshTokenGet(ctx context.Context, tokenHash []byte) (*signin.RefreshToken, error) {
	if h.failGet != nil && string(h.failGet) == string(tokenHash) {
		return nil, errors.New("the database is away")
	}

	return h.DBHandler.SigninRefreshTokenGet(ctx, tokenHash)
}

// A repeat that arrives while the first request is being written gets the successor of the first.
func Test_refreshRepeatConcurrent(t *testing.T) {
	f := newFixture(t)
	first := f.token(t)

	var winner *signin.TokenGrant
	db := &hookDB{DBHandler: f.db}
	db.before = func() {
		var err error
		if winner, err = f.rotate(first.RefreshToken); err != nil {
			t.Fatalf("could not rotate. err: %v", err)
		}
	}
	loser := NewSigninHandler(db, f.keys, testBaseURL)

	res, err := loser.RefreshTokenRotate(context.Background(), f.poppy.ID, first.RefreshToken, testClient, nil)
	if err != nil {
		t.Fatalf("The second request failed. err: %v", err)
	}
	if res.RefreshToken != winner.RefreshToken || f.revoked(t, first) {
		t.Errorf("Wrong result of the second request.")
	}
}

// A successor that can not be read says nothing about a re-use.
func Test_refreshRepeatReadFailure(t *testing.T) {
	f := newFixture(t)
	first := f.token(t)
	second, err := f.rotate(first.RefreshToken)
	if err != nil {
		t.Fatalf("could not rotate. err: %v", err)
	}
	h := NewSigninHandler(&hookDB{DBHandler: f.db, failGet: hash(second.RefreshToken)}, f.keys, testBaseURL)

	if _, err := h.RefreshTokenRotate(context.Background(), f.poppy.ID, first.RefreshToken, testClient, nil); err == nil {
		t.Errorf("Expected an error.")
	}
	if f.revoked(t, first) {
		t.Errorf("The grant was revoked.")
	}
}

// An exchange that finds the grant row unchanged is decided by the stored token.
func Test_refreshRepeatUnavailable(t *testing.T) {
	f := newFixture(t)
	first := f.token(t)

	// nothing rotated the token: refused, nothing revoked
	h := NewSigninHandler(&hookDB{DBHandler: f.db, unavailable: true}, f.keys, testBaseURL)
	_, err := h.RefreshTokenRotate(context.Background(), f.poppy.ID, first.RefreshToken, testClient, nil)
	checkReason(t, err, reasonInvalidGrant)

	// another request rotated it: the successor of that request
	var winner *signin.TokenGrant
	db := &hookDB{DBHandler: f.db, unavailable: true}
	db.before = func() {
		var errRotate error
		if winner, errRotate = f.rotate(first.RefreshToken); errRotate != nil {
			t.Fatalf("could not rotate. err: %v", errRotate)
		}
	}
	h = NewSigninHandler(db, f.keys, testBaseURL)
	res, err := h.RefreshTokenRotate(context.Background(), f.poppy.ID, first.RefreshToken, testClient, nil)
	if err != nil || res.RefreshToken != winner.RefreshToken || f.revoked(t, first) {
		t.Errorf("Wrong result. err: %v", err)
	}
}
