package listenhandler

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/sirupsen/logrus"

	"monorepo/bin-ai-manager/models/providerhelper"
	"monorepo/bin-ai-manager/pkg/listenhandler/models/request"
	"monorepo/bin-ai-manager/pkg/providerhelperhandler"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"
)

// isProviderHelperRoute reports whether m is for the provider helper (VOIP-1746). Like isBuilderRoute it
// compares the URI exactly and ignores the method, so that a wrong method is answered by
// processProviderHelper and never reaches the default branch of processRequest, whose log line carries the
// whole request.
func isProviderHelperRoute(m *sock.Request) bool {
	return m.URI == providerhelper.URIInterpret || m.URI == providerhelper.URIStatus
}

// processProviderHelper handles the provider helper routes. It is called BEFORE processRequest builds its log
// entry, because the request body is a diagnosis report. The contract is the one of processBuilder: m and
// m.Data are never logged; every failure is converted with errorResponse and returned as (response, nil); a
// panic becomes a bare 500 with no body.
func (h *listenHandler) processProviderHelper(m *sock.Request) (response *sock.Response, err error) {
	defer func() {
		if r := recover(); r != nil {
			// r is deliberately not logged or formatted.
			logrus.WithField("func", "processProviderHelper").Error("A provider helper request panicked.")
			providerhelperhandler.RecordPanic()
			response = simpleResponse(http.StatusInternalServerError)
			err = nil
		}
	}()

	ctx := context.Background()

	switch {
	case m.URI == providerhelper.URIInterpret && m.Method == sock.RequestMethodPost:
		return h.processProviderHelperInterpretPost(ctx, m), nil

	case m.URI == providerhelper.URIStatus && m.Method == sock.RequestMethodGet:
		return h.processProviderHelperStatusGet(ctx), nil

	default:
		return errorResponse(cerrors.InvalidArgument(commonoutline.ServiceNameAIManager, providerhelper.ReasonInvalidArgument, "the method is not allowed for this route")), nil
	}
}

func (h *listenHandler) processProviderHelperInterpretPost(ctx context.Context, m *sock.Request) *sock.Response {
	var req request.V1DataProviderHelperInterpretPost
	if errUnmarshal := json.Unmarshal(m.Data, &req); errUnmarshal != nil {
		// The error text is not used: json errors can quote the offending bytes.
		return errorResponse(cerrors.InvalidArgument(commonoutline.ServiceNameAIManager, providerhelper.ReasonInvalidArgument, "the request body could not be read"))
	}
	if req.CustomerID.IsNil() {
		return errorResponse(cerrors.InvalidArgument(commonoutline.ServiceNameAIManager, providerhelper.ReasonInvalidArgument, "the customer is missing"))
	}

	res, errInterpret := h.providerHelperHandler.Interpret(ctx, req.CustomerID, &providerhelper.InterpretRequest{
		Provider: req.Provider,
		Steps:    req.Steps,
	})
	if errInterpret != nil {
		return errorResponse(errInterpret)
	}

	data, errMarshal := json.Marshal(res)
	if errMarshal != nil {
		return errorResponse(cerrors.Internal(commonoutline.ServiceNameAIManager, providerhelper.ReasonUnavailable, "the response could not be written"))
	}
	return &sock.Response{StatusCode: http.StatusOK, DataType: "application/json", Data: data}
}

func (h *listenHandler) processProviderHelperStatusGet(ctx context.Context) *sock.Response {
	data, errMarshal := json.Marshal(h.providerHelperHandler.Status(ctx))
	if errMarshal != nil {
		return errorResponse(cerrors.Internal(commonoutline.ServiceNameAIManager, providerhelper.ReasonUnavailable, "the response could not be written"))
	}
	return &sock.Response{StatusCode: http.StatusOK, DataType: "application/json", Data: data}
}
