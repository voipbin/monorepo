package listenhandler

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"

	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-flow-manager/models/verification"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-flow-manager/pkg/listenhandler/models/request"
	"monorepo/bin-flow-manager/pkg/listenhandler/models/response"
	"monorepo/bin-flow-manager/pkg/variablehandler"
)

// v1VariablesIDGet handles /v1/variables/{id} GET request
func (h *listenHandler) v1VariablesIDGet(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":    "v1VariablesIDGet",
		"request": m,
	})

	u, err := url.Parse(m.URI)
	if err != nil {
		return nil, err
	}

	// "/v1/variables/a6f4eae8-8a74-11ea-af75-3f1e61b9a236"
	tmpVals := strings.Split(u.Path, "/")
	variableID := uuid.FromStringOrNil(tmpVals[3])

	tmp, err := h.variableHandler.Get(ctx, variableID)
	if err != nil {
		log.Errorf("Could not get variable info. err: %v", err)
		return nil, err
	}

	data, err := json.Marshal(tmp)
	if err != nil {
		log.Errorf("Could not marshal the res. err: %v", err)
		return nil, err
	}

	res := &sock.Response{
		StatusCode: 200,
		DataType:   "application/json",
		Data:       data,
	}

	return res, nil
}

// v1VariablesIDVariablesPost handles /v1/variables/{id}/variables POST request
func (h *listenHandler) v1VariablesIDVariablesPost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":    "v1VariablesIDVariablesPost",
		"request": m,
	})

	u, err := url.Parse(m.URI)
	if err != nil {
		return nil, err
	}

	// "/v1/variables/a6f4eae8-8a74-11ea-af75-3f1e61b9a236/variables"
	tmpVals := strings.Split(u.Path, "/")
	variableID := uuid.FromStringOrNil(tmpVals[3])

	var req request.V1DataVariablesIDVariablesPost
	if err := json.Unmarshal(m.Data, &req); err != nil {
		log.Errorf("Could not marshal the data. err: %v", err)
		return nil, err
	}

	// the verification variables are written by flow-manager only; no request can set them.
	for k := range req.Variables {
		if verification.IsReservedKey(k) {
			return nil, errors.Wrap(variablehandler.ErrReservedVariableKey, "the key belongs to the verification")
		}
	}

	if err := h.variableHandler.SetVariable(ctx, variableID, req.Variables); err != nil {
		log.WithField("variables", req.Variables).Errorf("Could not set variable info err: %v", err)
		return nil, err
	}

	res := &sock.Response{
		StatusCode: 200,
		DataType:   "application/json",
	}

	return res, nil
}

// v1VariablesIDPoppyVariablesPost handles /v1/variables/{id}/poppy_variables POST request.
// It is the trusted write of the voipbin.poppy.* variables. The generic variables route rejects
// those keys, and this route accepts nothing else.
func (h *listenHandler) v1VariablesIDPoppyVariablesPost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log := logrus.WithFields(logrus.Fields{
		"func": "v1VariablesIDPoppyVariablesPost",
	})

	u, err := url.Parse(m.URI)
	if err != nil {
		return nil, err
	}

	// "/v1/variables/a6f4eae8-8a74-11ea-af75-3f1e61b9a236/poppy_variables"
	tmpVals := strings.Split(u.Path, "/")
	variableID := uuid.FromStringOrNil(tmpVals[3])

	var req request.V1DataVariablesIDVariablesPost
	if err := json.Unmarshal(m.Data, &req); err != nil {
		log.Errorf("Could not unmarshal the data. err: %v", err)
		return nil, err
	}

	if err := h.variableHandler.SetPoppyVariables(ctx, variableID, req.Variables); err != nil {
		log.Errorf("Could not set the poppy variables. variable_id: %s, err: %v", variableID, err)
		return nil, err
	}

	res := &sock.Response{
		StatusCode: 200,
		DataType:   "application/json",
	}

	return res, nil
}

// v1VariablesIDVariablesKeyDelete handles /v1/variables/{id}/variables/{key} POST request
func (h *listenHandler) v1VariablesIDVariablesKeyDelete(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":    "v1VariablesIDVariablesKeyDelete",
		"request": m,
	})

	u, err := url.Parse(m.URI)
	if err != nil {
		return nil, err
	}

	// "/v1/variables/a6f4eae8-8a74-11ea-af75-3f1e61b9a236/variables/key1"
	tmpVals := strings.Split(u.Path, "/")
	variableID := uuid.FromStringOrNil(tmpVals[3])
	variableKey, err := url.QueryUnescape(tmpVals[5])
	if err != nil {
		log.Errorf("Could not parse the variable key. err: %v", err)
	}

	if err := h.variableHandler.DeleteVariable(ctx, variableID, variableKey); err != nil {
		log.Errorf("Could not delete variable info. variable_id: %s, key: %s, err: %v", variableID, variableKey, err)
		return nil, err
	}

	res := &sock.Response{
		StatusCode: 200,
		DataType:   "application/json",
	}

	return res, nil
}

// v1VariablesIDSubstitutePost handles /v1/variables/{id}/substitute POST request
func (h *listenHandler) v1VariablesIDSubstitutePost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":    "v1VariablesIDSubstitutePost",
		"request": m,
	})

	u, err := url.Parse(m.URI)
	if err != nil {
		return nil, err
	}

	// "/v1/variables/a6f4eae8-8a74-11ea-af75-3f1e61b9a236/variables"
	tmpVals := strings.Split(u.Path, "/")
	variableID := uuid.FromStringOrNil(tmpVals[3])

	var req request.V1DataVariablesIDSubstitutePost
	if err := json.Unmarshal(m.Data, &req); err != nil {
		log.Errorf("Could not marshal the data. err: %v", err)
		return nil, err
	}

	tmp, err := h.variableHandler.Substitute(ctx, variableID, req.Data)
	if err != nil {
		return nil, err
	}

	data, err := json.Marshal(&response.V1ResponseVariablesIDSubstitutePost{
		Data: tmp,
	})
	if err != nil {
		return nil, errors.Wrapf(err, "could not marshal the response data. data: %s", tmp)
	}

	res := &sock.Response{
		StatusCode: 200,
		DataType:   "application/json",
		Data:       data,
	}

	return res, nil
}
