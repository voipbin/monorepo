package listenhandler

import (
	"context"
	"encoding/json"
	"net/url"
	"reflect"
	"strconv"
	"strings"

	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-webchat-manager/models/poppy"
	"monorepo/bin-webchat-manager/pkg/listenhandler/models/request"
)

// poppyResponse marshals the value into a 200 response.
func poppyResponse(log *logrus.Entry, v any) (*sock.Response, error) {
	data, err := json.Marshal(v)
	if err != nil {
		log.Debugf("Could not marshal the response message. err: %v", err)
		return simpleResponse(500), nil
	}

	return &sock.Response{
		StatusCode: 200,
		DataType:   "application/json",
		Data:       data,
	}, nil
}

// poppyID parses the poppy id of /v1/poppies/<poppy-id>.
func poppyID(m *sock.Request) uuid.UUID {
	uriItems := strings.Split(m.URI, "/")
	if len(uriItems) < 4 {
		return uuid.Nil
	}

	return uuid.FromStringOrNil(uriItems[3])
}

// processV1PoppiesPost handles Post /v1/poppies request
func (h *listenHandler) processV1PoppiesPost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log := logrus.WithFields(logrus.Fields{
		"func": "processV1PoppiesPost",
		"uri":  m.URI,
	})

	var req request.V1DataPoppiesPost
	if err := json.Unmarshal([]byte(m.Data), &req); err != nil {
		log.Debugf("Could not unmarshal the data. err: %v", err)
		return simpleResponse(400), nil
	}

	tmp, err := h.poppyHandler.Create(
		ctx,
		req.CustomerID,
		req.Name,
		req.Slug,
		req.OrganizationName,
		req.AgentDescription,
		req.Domains,
		req.SessionFlowID,
		req.MessageFlowID,
	)
	if err != nil {
		log.Errorf("Could not create the poppy. err: %v", err)
		return errorResponse(err), nil
	}

	return poppyResponse(log, tmp)
}

// processV1PoppiesGet handles Get /v1/poppies request
func (h *listenHandler) processV1PoppiesGet(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log := logrus.WithFields(logrus.Fields{
		"func": "processV1PoppiesGet",
		"uri":  m.URI,
	})

	u, err := url.Parse(m.URI)
	if err != nil {
		return nil, err
	}

	// parse the pagination params
	tmpSize, _ := strconv.Atoi(u.Query().Get(PageSize))
	pageSize := uint64(0)
	if tmpSize > 0 {
		pageSize = uint64(tmpSize)
	}
	pageToken := u.Query().Get(PageToken)

	// get filters from request body
	tmpFilters, err := utilhandler.ParseFiltersFromRequestBody(m.Data)
	if err != nil {
		log.Errorf("Could not parse filters. err: %v", err)
		return simpleResponse(400), nil
	}

	// a filter value of a map, an array or null can not be applied; reject it as a bad request
	for k, v := range tmpFilters {
		if v == nil {
			log.Errorf("Invalid filter value. key: %s", k)
			return simpleResponse(400), nil
		}
		switch reflect.TypeOf(v).Kind() {
		case reflect.Map, reflect.Slice, reflect.Array:
			log.Errorf("Invalid filter value. key: %s", k)
			return simpleResponse(400), nil
		}
	}

	// convert to typed filters
	filters, err := utilhandler.ConvertFilters[poppy.FieldStruct, poppy.Field](poppy.FieldStruct{}, tmpFilters)
	if err != nil {
		log.Errorf("Could not convert filters. err: %v", err)
		return simpleResponse(400), nil
	}

	tmp, err := h.poppyHandler.List(ctx, pageSize, pageToken, filters)
	if err != nil {
		log.Errorf("Could not get poppy info. err: %v", err)
		return errorResponse(err), nil
	}

	return poppyResponse(log, tmp)
}

// processV1PoppiesIDGet handles Get /v1/poppies/<poppy-id> request
func (h *listenHandler) processV1PoppiesIDGet(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log := logrus.WithFields(logrus.Fields{
		"func": "processV1PoppiesIDGet",
		"uri":  m.URI,
	})

	id := poppyID(m)
	if id == uuid.Nil {
		log.Errorf("Invalid poppy ID.")
		return simpleResponse(400), nil
	}

	var req request.V1DataPoppiesIDGet
	if err := json.Unmarshal([]byte(m.Data), &req); err != nil || req.CustomerID == uuid.Nil {
		log.Debugf("Could not unmarshal the data or the customer id is missing. err: %v", err)
		return simpleResponse(400), nil
	}

	get := h.poppyHandler.Get
	if req.Fresh {
		get = h.poppyHandler.GetFresh
	}
	tmp, err := get(ctx, req.CustomerID, id)
	if err != nil {
		log.Errorf("Could not get poppy info. err: %v", err)
		return errorResponse(err), nil
	}

	return poppyResponse(log, tmp)
}

// processV1PoppiesSlugGet handles Get /v1/poppies/slug/<slug> request
func (h *listenHandler) processV1PoppiesSlugGet(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log := logrus.WithFields(logrus.Fields{
		"func": "processV1PoppiesSlugGet",
		"uri":  m.URI,
	})

	matches := regV1PoppiesSlug.FindStringSubmatch(m.URI)
	if len(matches) != 2 {
		return simpleResponse(404), nil
	}

	tmp, err := h.poppyHandler.GetBySlug(ctx, matches[1])
	if err != nil {
		log.Debugf("Could not get poppy info by the slug. err: %v", err)
		return errorResponse(err), nil
	}

	return poppyResponse(log, tmp)
}

// processV1PoppiesIDPut handles Put /v1/poppies/<poppy-id> request
func (h *listenHandler) processV1PoppiesIDPut(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log := logrus.WithFields(logrus.Fields{
		"func": "processV1PoppiesIDPut",
		"uri":  m.URI,
	})

	id := poppyID(m)
	if id == uuid.Nil {
		log.Errorf("Invalid poppy ID.")
		return simpleResponse(400), nil
	}

	// The slug can not be changed. A slug key of any case and any value (null included)
	// is rejected: the decoder below would bind "Slug" or "SLUG" to a field too, so the
	// key is looked for in the raw object first.
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(m.Data), &raw); err != nil {
		log.Debugf("Could not unmarshal the data. err: %v", err)
		return simpleResponse(400), nil
	}
	for k := range raw {
		if strings.EqualFold(k, "slug") {
			log.Errorf("The slug can not be changed.")
			return simpleResponse(400), nil
		}
	}

	var req request.V1DataPoppiesIDPut
	if err := json.Unmarshal([]byte(m.Data), &req); err != nil || req.CustomerID == uuid.Nil {
		log.Debugf("Could not unmarshal the data or the customer id is missing. err: %v", err)
		return simpleResponse(400), nil
	}

	tmp, err := h.poppyHandler.Update(
		ctx,
		req.CustomerID,
		id,
		req.Name,
		req.OrganizationName,
		req.AgentDescription,
		req.Domains,
		req.SessionFlowID,
		req.MessageFlowID,
		req.Status,
		req.BlockedClientIDs,
		poppy.SignInChange{
			Enabled:        req.SignInEnabled,
			SourceNumber:   req.SignInSourceNumber,
			Scopes:         req.SignInScopes,
			DailySendLimit: req.SignInDailySendLimit,
		},
	)
	if err != nil {
		log.Errorf("Could not update the poppy info. err: %v", err)
		return errorResponse(err), nil
	}

	return poppyResponse(log, tmp)
}

// processV1PoppiesIDDelete handles Delete /v1/poppies/<poppy-id> request
func (h *listenHandler) processV1PoppiesIDDelete(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log := logrus.WithFields(logrus.Fields{
		"func": "processV1PoppiesIDDelete",
		"uri":  m.URI,
	})

	id := poppyID(m)
	if id == uuid.Nil {
		log.Errorf("Invalid poppy ID.")
		return simpleResponse(400), nil
	}

	var req request.V1DataPoppiesIDDelete
	if err := json.Unmarshal([]byte(m.Data), &req); err != nil || req.CustomerID == uuid.Nil {
		log.Debugf("Could not unmarshal the data or the customer id is missing. err: %v", err)
		return simpleResponse(400), nil
	}

	tmp, err := h.poppyHandler.Delete(ctx, req.CustomerID, id)
	if err != nil {
		log.Errorf("Could not delete poppy info. err: %v", err)
		return errorResponse(err), nil
	}

	return poppyResponse(log, tmp)
}

// processV1PoppiesIDDocumentsGet handles Get /v1/poppies/<poppy-id>/documents request
func (h *listenHandler) processV1PoppiesIDDocumentsGet(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log := logrus.WithFields(logrus.Fields{
		"func": "processV1PoppiesIDDocumentsGet",
		"uri":  m.URI,
	})

	id := poppyID(m)
	if id == uuid.Nil {
		log.Errorf("Invalid poppy ID.")
		return simpleResponse(400), nil
	}

	var req request.V1DataPoppiesIDDocumentsGet
	if err := json.Unmarshal([]byte(m.Data), &req); err != nil || req.CustomerID == uuid.Nil {
		log.Debugf("Could not unmarshal the data or the customer id is missing. err: %v", err)
		return simpleResponse(400), nil
	}

	tmp, err := h.poppyHandler.DocumentsGenerate(ctx, req.CustomerID, id, req.Domain)
	if err != nil {
		log.Errorf("Could not generate the documents. err: %v", err)
		return errorResponse(err), nil
	}

	return poppyResponse(log, tmp)
}

// processV1PoppiesIDPublicDocumentsGet handles Get /v1/poppies/<poppy-id>/public-documents request.
// It serves the public route, which has no customer. A refusal is only a debug line.
func (h *listenHandler) processV1PoppiesIDPublicDocumentsGet(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log := logrus.WithFields(logrus.Fields{
		"func": "processV1PoppiesIDPublicDocumentsGet",
		"uri":  m.URI,
	})

	id := poppyID(m)
	if id == uuid.Nil {
		log.Debugf("Invalid poppy ID.")
		return simpleResponse(400), nil
	}

	var req request.V1DataPoppiesIDPublicDocumentsGet
	if err := json.Unmarshal([]byte(m.Data), &req); err != nil {
		log.Debugf("Could not unmarshal the data. err: %v", err)
		return simpleResponse(400), nil
	}

	tmp, err := h.poppyHandler.PublicDocuments(ctx, id, req.Domain)
	if err != nil {
		res := errorResponse(err)
		if res.StatusCode >= 500 {
			log.Errorf("Could not get the public documents. err: %v", err)
		} else {
			log.Debugf("Could not get the public documents. err: %v", err)
		}
		return res, nil
	}

	return poppyResponse(log, tmp)
}

// processV1PoppiesIDDomainCheckPost handles Post /v1/poppies/<poppy-id>/domain-check request
func (h *listenHandler) processV1PoppiesIDDomainCheckPost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log := logrus.WithFields(logrus.Fields{
		"func": "processV1PoppiesIDDomainCheckPost",
		"uri":  m.URI,
	})

	id := poppyID(m)
	if id == uuid.Nil {
		log.Errorf("Invalid poppy ID.")
		return simpleResponse(400), nil
	}

	var req request.V1DataPoppiesIDDomainCheckPost
	if err := json.Unmarshal([]byte(m.Data), &req); err != nil || req.CustomerID == uuid.Nil {
		log.Debugf("Could not unmarshal the data or the customer id is missing. err: %v", err)
		return simpleResponse(400), nil
	}

	tmp, err := h.poppyHandler.DomainCheck(ctx, req.CustomerID, id)
	if err != nil {
		log.Errorf("Could not check the domains. err: %v", err)
		return errorResponse(err), nil
	}

	return poppyResponse(log, tmp)
}

// processV1PoppiesSlugPublicStateGet handles Get /v1/poppies/slug/<slug>/public-state request
func (h *listenHandler) processV1PoppiesSlugPublicStateGet(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log := logrus.WithFields(logrus.Fields{
		"func": "processV1PoppiesSlugPublicStateGet",
		"uri":  m.URI,
	})

	matches := regV1PoppiesSlugPublicState.FindStringSubmatch(m.URI)
	if len(matches) != 2 {
		return simpleResponse(404), nil
	}

	tmp, err := h.poppyHandler.PublicState(ctx, matches[1])
	if err != nil {
		log.Debugf("Could not get the public state. err: %v", err)
		return errorResponse(err), nil
	}

	return poppyResponse(log, tmp)
}
