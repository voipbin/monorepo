package activeflowhandler

import (
	"context"
	stderrors "errors"
	"fmt"

	cmcall "monorepo/bin-call-manager/models/call"
	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/pkg/requesthandler"

	"github.com/sirupsen/logrus"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"
)

// resolveCallActionAnonymous returns the anonymous option and the destinations of a call action.
//
// A call action that is not chained passes no master call id, so call-manager can not see the privacy
// request of the call that runs the action. When the option is "auto" and a tel leg is possible (a tel
// or an agent destination), this reads that call and returns "yes_tel" or "no". It is "yes_tel" and not
// "yes" because "yes" also shows "Anonymous" in the incoming call notification of the agent app. If
// the read fails, the caller ID must not be shown by mistake, so the tel and agent destinations are
// dropped. It returns an error only when no destination remains.
func (h *activeflowHandler) resolveCallActionAnonymous(ctx context.Context, af *activeflow.Activeflow, opt *action.OptionCall) (string, []commonaddress.Address, error) {
	switch {
	case opt.Chained, af.ReferenceType != activeflow.ReferenceTypeCall:
		return opt.Anonymous, opt.Destinations, nil

	// every value other than "yes" and "no", including the empty default, is "auto".
	case opt.Anonymous == string(cmcall.AnonymousOptionYes), opt.Anonymous == string(cmcall.AnonymousOptionNo):
		return opt.Anonymous, opt.Destinations, nil
	}

	var others []commonaddress.Address
	for _, destination := range opt.Destinations {
		if destination.Type != commonaddress.TypeTel && destination.Type != commonaddress.TypeAgent {
			others = append(others, destination)
		}
	}
	if len(others) == len(opt.Destinations) {
		return opt.Anonymous, opt.Destinations, nil
	}

	c, err := h.reqHandler.CallV1CallGet(ctx, af.ReferenceID)
	if err != nil {
		var ve *cerrors.VoipbinError
		if stderrors.Is(err, requesthandler.ErrNotFound) || (stderrors.As(err, &ve) && ve.Status == cerrors.StatusNotFound) {
			return string(cmcall.AnonymousOptionNo), opt.Destinations, nil
		}

		logrus.WithFields(logrus.Fields{
			"func":          "resolveCallActionAnonymous",
			"activeflow_id": af.ID,
			"call_id":       af.ReferenceID,
		}).Errorf("Could not check the privacy request of the call. Skipping the tel and agent destinations. err: %v", err)
		if len(others) == 0 {
			return "", nil, fmt.Errorf("could not check the privacy request of the call. err: %v", err) //nolint:errorlint // keep the error opaque: wrapping would let a typed upstream error change the RPC response
		}
		return opt.Anonymous, others, nil
	}

	if c.IsCallerIDPrivacyRequested() {
		return string(cmcall.AnonymousOptionYesTel), opt.Destinations, nil
	}

	return string(cmcall.AnonymousOptionNo), opt.Destinations, nil
}
