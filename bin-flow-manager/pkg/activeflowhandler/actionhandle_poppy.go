package activeflowhandler

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"
)

// variables of the Poppy sign-in. Only the system writes the prefix "voipbin.poppy.".
const (
	variablePoppySignedIn             = "voipbin.poppy.signed_in"
	variablePoppyScope                = "voipbin.poppy.scope"
	variablePoppyAuthorizationGranted = "voipbin.poppy.authorization_granted"
)

// actionHandlePoppyAuthorizationRequest handles the poppy_authorization_request action type.
//
// It always writes voipbin.poppy.authorization_granted first: true when the message of the activeflow is
// signed in with every named scope. Otherwise it asks conversation-manager to record the authorization
// event in the conversation of the activeflow. The flow goes on also when the event can not be recorded:
// only a failed variable write is returned as an error.
func (h *activeflowHandler) actionHandlePoppyAuthorizationRequest(ctx context.Context, af *activeflow.Activeflow) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandlePoppyAuthorizationRequest",
		"activeflow_id": af.ID,
	})

	tmpOption, err := json.Marshal(af.CurrentAction.Option)
	if err != nil {
		return errors.Wrapf(err, "could not marshal the option")
	}

	var opt action.OptionPoppyAuthorizationRequest
	if err := json.Unmarshal(tmpOption, &opt); err != nil {
		return errors.Wrapf(err, "could not unmarshal the poppy_authorization_request option")
	}
	scopes := strings.Fields(opt.Scope)

	v, err := h.variableHandler.Get(ctx, af.ID)
	if err != nil {
		return errors.Wrapf(err, "could not get the variables")
	}

	held := strings.Fields(v.Variables[variablePoppyScope])
	granted := v.Variables[variablePoppySignedIn] == "true" && len(scopes) > 0 &&
		!slices.ContainsFunc(scopes, func(s string) bool { return !slices.Contains(held, s) })

	if errSet := h.variableHandler.SetPoppyVariables(ctx, af.ID, map[string]string{
		variablePoppyAuthorizationGranted: strconv.FormatBool(granted),
	}); errSet != nil {
		return errors.Wrapf(errSet, "could not set the granted variable")
	}

	if granted || len(scopes) == 0 || af.ReferenceType != activeflow.ReferenceTypeConversation {
		return nil
	}

	if errRequest := h.reqHandler.ConversationV1PoppyConversationAuthorizationRequest(ctx, af.ReferenceID, af.CustomerID, strings.Join(scopes, " ")); errRequest != nil {
		log.Infof("Could not record the authorization request. The flow goes on. err: %v", errRequest)
	}

	return nil
}
