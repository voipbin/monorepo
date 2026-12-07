package providerhandler

import (
	"context"
	"errors"
	"testing"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-number-manager/models/number"
)

// Test_noCredential pins the two sides of a provider without a secret: the search is a typed 409 with a reason, the
// release keeps its plain error with the text that it always had.
func Test_noCredential(t *testing.T) {
	ctx := context.Background()
	setCredentialEnv(t, nil)
	h := newTestHandler(t, newFakeDB())

	t.Run("search returns the typed error", func(t *testing.T) {
		_, err := h.ForSearch(ctx)

		var ve *cerrors.VoipbinError
		if !errors.As(err, &ve) {
			t.Fatalf("Wrong match. expect: typed error, got: %v", err)
		}
		if ve.Domain != string(commonoutline.ServiceNameNumberManager) || ve.Reason != ReasonProviderCredentialNotConfigured || ve.Status != cerrors.StatusFailedPrecondition {
			t.Errorf("Wrong match. got: %s %s %s", ve.Domain, ve.Reason, ve.Status)
		}

		// the cause stays in the chain for the server-side log
		var nc *NoCredentialError
		if !errors.As(err, &nc) {
			t.Errorf("Wrong match. expect: NoCredentialError in the chain, got: %v", err)
		}
	})

	t.Run("release keeps the plain error and its text", func(t *testing.T) {
		_, err := h.ForRelease(ctx, number.ProviderNameTelnyx)

		var ve *cerrors.VoipbinError
		if err == nil || errors.As(err, &ve) {
			t.Fatalf("Wrong match. expect: plain error, got: %v", err)
		}
		expect := "the provider has no usable credential. provider_name: telnyx, credential_source: none"
		if err.Error() != expect {
			t.Errorf("Wrong match. expect: %q, got: %q", expect, err.Error())
		}
	})
}
