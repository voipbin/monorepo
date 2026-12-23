package signinhandler

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/pkg/utilhandler"

	"monorepo/bin-webchat-manager/models/signin"
	"monorepo/bin-webchat-manager/pkg/dbhandler"
)

// reuseDelta returns how much each item grew since the call.
func reuseDelta() func() map[string]float64 {
	items := []string{reuseAuthorizationCode, reuseDeviceCode, reuseRefreshToken}
	read := func() map[string]float64 {
		res := map[string]float64{}
		for _, item := range items {
			res[item] = testutil.ToFloat64(promTokenReuseTotal.WithLabelValues(item))
		}
		return res
	}
	before := read()

	return func() map[string]float64 {
		res := read()
		for _, item := range items {
			res[item] -= before[item]
		}
		return res
	}
}

func expectReuse(t *testing.T, got map[string]float64, code, device, refresh float64) {
	t.Helper()
	if got[reuseAuthorizationCode] != code || got[reuseDeviceCode] != device || got[reuseRefreshToken] != refresh {
		t.Errorf("Wrong match. expect: %v/%v/%v, got: %v", code, device, refresh, got)
	}
}

func Test_tokenReuseMetric(t *testing.T) {
	t.Run("authorization code", func(t *testing.T) {
		f := newFixture(t)
		code := f.code(t)
		delta := reuseDelta()
		if _, err := f.redeem(code.Code); err != nil {
			t.Fatalf("could not redeem. err: %v", err)
		}
		expectReuse(t, delta(), 0, 0, 0)
		_, err := f.redeem(code.Code)
		checkReason(t, err, reasonInvalidGrant)
		expectReuse(t, delta(), 1, 0, 0)
	})

	t.Run("device code", func(t *testing.T) {
		f := newFixture(t)
		ctx := context.Background()
		d, err := f.signin.DeviceCodeCreate(ctx, f.poppy.ID, testClient, []string{"orders.read"})
		if err != nil {
			t.Fatalf("could not create. err: %v", err)
		}
		if _, err := f.signin.DeviceCodeApprove(ctx, f.poppy.ID, d.UserCode, testPhone, []string{"orders.read"}); err != nil {
			t.Fatalf("could not approve. err: %v", err)
		}
		delta := reuseDelta()
		if _, err := f.signin.DeviceCodePoll(ctx, f.poppy.ID, d.DeviceCode, testClient); err != nil {
			t.Fatalf("could not poll. err: %v", err)
		}
		expectReuse(t, delta(), 0, 0, 0)
		_, err = f.signin.DeviceCodePoll(ctx, f.poppy.ID, d.DeviceCode, testClient)
		checkReason(t, err, reasonInvalidGrant)
		expectReuse(t, delta(), 0, 1, 0)
	})

	t.Run("refresh token, a repeated rotation is not a reuse", func(t *testing.T) {
		f := newFixture(t)
		first := f.token(t)
		second, err := f.rotate(first.RefreshToken)
		if err != nil {
			t.Fatalf("could not rotate. err: %v", err)
		}
		delta := reuseDelta()
		if _, err := f.rotate(first.RefreshToken); err != nil {
			t.Fatalf("could not repeat. err: %v", err)
		}
		expectReuse(t, delta(), 0, 0, 0)

		if _, err := f.rotate(second.RefreshToken); err != nil {
			t.Fatalf("could not rotate. err: %v", err)
		}
		_, err = f.rotate(first.RefreshToken)
		checkReason(t, err, reasonInvalidGrant)
		expectReuse(t, delta(), 0, 0, 1)
	})
}

func Test_tokenReuseMetric_exchange(t *testing.T) {
	future := time.Now().Add(time.Hour)
	tests := []struct {
		name                  string
		exchange              dbhandler.SigninExchange
		code, device, refresh float64
	}{
		{"authorization code", dbhandler.SigninExchange{AuthorizationCodeHash: []byte("a")}, 1, 0, 0},
		{"device code", dbhandler.SigninExchange{DeviceCodeHash: []byte("d")}, 0, 1, 0},
		// a rotation reads the token again and decides there
		{"rotation", dbhandler.SigninExchange{RefreshTokenHash: []byte("r"), KeepGrantOnReuse: true}, 0, 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			db := dbhandler.NewMockDBHandler(mc)
			h := &signinHandler{db: db, utilHandler: utilhandler.NewUtilHandler()}
			db.EXPECT().SigninExchange(gomock.Any(), gomock.Any()).Return(dbhandler.SigninExchangeReused, nil)

			delta := reuseDelta()
			e := tt.exchange
			if _, err := h.exchange(context.Background(), &e, &signin.Grant{TMExpire: &future}, nil, "secret"); err == nil {
				t.Errorf("Wrong match. expect: error")
			}
			expectReuse(t, delta(), tt.code, tt.device, tt.refresh)
		})
	}
}

func Test_tokenReuseMetric_revokeFails(t *testing.T) {
	mc := gomock.NewController(t)
	db := dbhandler.NewMockDBHandler(mc)
	h := &signinHandler{db: db}
	db.EXPECT().SigninGrantRevoke(gomock.Any(), gomock.Any()).Return(errors.New("down"))

	delta := reuseDelta()
	if err := h.revokeReused(context.Background(), uuid.Must(uuid.NewV4()), reuseRefreshToken); err == nil {
		t.Errorf("Wrong match. expect: error")
	}
	expectReuse(t, delta(), 0, 0, 1)
}
