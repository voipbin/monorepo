package outplanhandler

import (
	"context"
	"errors"
	"testing"

	cmcall "monorepo/bin-call-manager/models/call"
	cerrors "monorepo/bin-common-handler/models/errors"

	"github.com/gofrs/uuid"
)

// Test_invalidDialTimeout: create and dial info update reject an out of range value before any db access.
func Test_invalidDialTimeout(t *testing.T) {
	check := func(t *testing.T, err error) {
		var ve *cerrors.VoipbinError
		if !errors.As(err, &ve) || ve.Reason != cmcall.ReasonInvalidDialTimeout || ve.Status != cerrors.StatusInvalidArgument {
			t.Errorf("Wrong error: %v", err)
		}
	}

	// no handlers: any db access would panic.
	h := &outplanHandler{}
	for _, v := range []int{-1, 30, 4999, 120001} {
		_, err := h.Create(context.Background(), uuid.Nil, "", "", nil, v, 0, 0, 0, 0, 0, 0)
		check(t, err)

		_, err = h.UpdateDialInfo(context.Background(), uuid.Nil, nil, &v, nil, nil, nil, nil, nil, nil)
		check(t, err)
	}
}
