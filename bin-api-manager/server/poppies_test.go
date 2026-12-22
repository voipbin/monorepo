package server

import (
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"monorepo/bin-api-manager/gens/openapi_server"
	"monorepo/bin-api-manager/lib/middleware"
	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	"monorepo/bin-api-manager/pkg/servicehandler"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"

	wcpoppy "monorepo/bin-webchat-manager/models/poppy"

	"github.com/gin-gonic/gin"
	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"
)

const (
	poppiesPath   = "/poppies"
	poppyIDString = "00000000-0000-4000-8000-0000000000a1"
	poppyFlow1    = "00000000-0000-4000-8000-0000000000b1"
	poppyFlow2    = "00000000-0000-4000-8000-0000000000b2"
	poppyNilUUID  = "00000000-0000-0000-0000-000000000000"
)

func poppyMessage(id string, tm *time.Time) *wcpoppy.WebhookMessage {
	return &wcpoppy.WebhookMessage{
		Identity: commonidentity.Identity{
			ID:         uuid.FromStringOrNil(id),
			CustomerID: uuid.FromStringOrNil("00000000-0000-4000-8000-0000000000c1"),
		},
		Name:             "n",
		Slug:             "acme-support",
		Status:           wcpoppy.StatusActive,
		Domains:          []string{"example.com"},
		SessionFlowID:    poppyNilUUID,
		MessageFlowID:    poppyNilUUID,
		DomainStatus:     wcpoppy.DomainStatusUnverified,
		BlockedClientIDs: []string{},
		TMCreate:         tm,
	}
}

func poppyTime(s string) *time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		panic(err)
	}
	return &t
}

// poppyServiceErrorCases are the service errors every operation maps to the same HTTP result.
func poppyServiceErrorCases(method, path, body string, expect func(m *servicehandler.MockServiceHandler, a *auth.AuthIdentity, err error)) []s3Case {
	mk := func(name string, err error, status cerrors.Status, reason string) s3Case {
		return s3Case{
			name: name, method: method, path: path, body: body,
			setup: func(m *servicehandler.MockServiceHandler, a *auth.AuthIdentity) {
				expect(m, a, err)
			},
			wantStatus: status, wantReason: reason,
		}
	}

	return []s3Case{
		mk("service permission denied", serviceerrors.ErrPermissionDenied, cerrors.StatusPermissionDenied, "PERMISSION_DENIED"),
		mk("service direct access", serviceerrors.ErrDirectAccessNotSupported, cerrors.StatusPermissionDenied, "DIRECT_ACCESS_NOT_SUPPORTED"),
		mk("service not found", serviceerrors.ErrNotFound, cerrors.StatusNotFound, "RESOURCE_NOT_FOUND"),
		mk("typed invalid argument is passed on", cerrors.InvalidArgument(commonoutline.ServiceNameWebchatManager, "POPPY_NAME_INVALID", "bad"), cerrors.StatusInvalidArgument, "POPPY_NAME_INVALID"),
		mk("typed duplicate slug is passed on", cerrors.AlreadyExists(commonoutline.ServiceNameWebchatManager, "POPPY_SLUG_ALREADY_EXISTS", "taken"), cerrors.StatusAlreadyExists, "POPPY_SLUG_ALREADY_EXISTS"),
	}
}

func Test_GetPoppies(t *testing.T) {
	tm1 := poppyTime("2026-12-22T01:02:03.000004Z")
	tm2 := poppyTime("2026-12-21T01:02:03.000005Z")
	item1 := poppyMessage(poppyIDString, tm1)
	item2 := poppyMessage("00000000-0000-4000-8000-0000000000a2", tm2)

	listCase := func(name, query string, size uint64, token string, items []*wcpoppy.WebhookMessage, nextToken string) s3Case {
		return s3Case{
			name: name, method: "GET", path: poppiesPath + query,
			setup: func(m *servicehandler.MockServiceHandler, a *auth.AuthIdentity) {
				m.EXPECT().WebchatPoppyList(gomock.Any(), a, size, token).Return(items, nil)
			},
			wantCode: 200, wantBody: s3JSON(GenerateListResponse(items, nextToken)),
		}
	}

	cases := []s3Case{
		listCase("default size and the token of the last item", "", 100, "", []*wcpoppy.WebhookMessage{item1, item2}, "2026-12-21T01:02:03.000005Z"),
		listCase("size and token are forwarded", "?page_size=5&page_token=2026-12-22T00:00:00.000000Z", 5, "2026-12-22T00:00:00.000000Z", []*wcpoppy.WebhookMessage{item1}, "2026-12-22T01:02:03.000004Z"),
		listCase("token of a non-UTC last item is converted to UTC", "", 100, "", []*wcpoppy.WebhookMessage{poppyMessage(poppyIDString, poppyTime("2026-12-22T10:02:03.000004+09:00"))}, "2026-12-22T01:02:03.000004Z"),
		listCase("size zero is corrected to 100", "?page_size=0", 100, "", []*wcpoppy.WebhookMessage{item1}, "2026-12-22T01:02:03.000004Z"),
		listCase("size above the maximum is corrected to 100", "?page_size=101", 100, "", []*wcpoppy.WebhookMessage{item1}, "2026-12-22T01:02:03.000004Z"),
		{
			name: "an empty list is an empty array without a token", method: "GET", path: poppiesPath,
			setup: func(m *servicehandler.MockServiceHandler, a *auth.AuthIdentity) {
				m.EXPECT().WebchatPoppyList(gomock.Any(), a, uint64(100), "").Return([]*wcpoppy.WebhookMessage{}, nil)
			},
			wantCode: 200, wantBody: `{"result":[],"next_page_token":""}`,
		},
		{
			name: "no auth identity", method: "GET", path: poppiesPath, noAuth: true,
			wantStatus: cerrors.StatusUnauthenticated, wantReason: "AUTHENTICATION_REQUIRED",
		},
	}
	cases = append(cases, poppyServiceErrorCases("GET", poppiesPath, "", func(m *servicehandler.MockServiceHandler, a *auth.AuthIdentity, err error) {
		m.EXPECT().WebchatPoppyList(gomock.Any(), a, uint64(100), "").Return(nil, err)
	})...)

	s3Run(t, cases)
}

func Test_GetPoppiesId(t *testing.T) {
	item := poppyMessage(poppyIDString, poppyTime("2026-12-22T01:02:03.000004Z"))

	cases := []s3Case{
		{
			name: "success", method: "GET", path: poppiesPath + "/" + poppyIDString,
			setup: func(m *servicehandler.MockServiceHandler, a *auth.AuthIdentity) {
				m.EXPECT().WebchatPoppyGet(gomock.Any(), a, uuid.FromStringOrNil(poppyIDString)).Return(item, nil)
			},
			wantCode: 200, wantBody: s3JSON(item),
		},
		{name: "nil id", method: "GET", path: poppiesPath + "/" + poppyNilUUID, wantStatus: cerrors.StatusInvalidArgument, wantReason: "INVALID_ID"},
		{name: "no auth identity", method: "GET", path: poppiesPath + "/" + poppyIDString, noAuth: true, wantStatus: cerrors.StatusUnauthenticated, wantReason: "AUTHENTICATION_REQUIRED"},
	}
	cases = append(cases, poppyServiceErrorCases("GET", poppiesPath+"/"+poppyIDString, "", func(m *servicehandler.MockServiceHandler, a *auth.AuthIdentity, err error) {
		m.EXPECT().WebchatPoppyGet(gomock.Any(), a, uuid.FromStringOrNil(poppyIDString)).Return(nil, err)
	})...)

	s3Run(t, cases)
}

// Test_GetPoppiesId_otherCustomer pins the ownership denial at the HTTP level:
// the service reports another customer's poppy as not found, and so does the API.
func Test_GetPoppiesId_otherCustomer(t *testing.T) {
	s3Run(t, []s3Case{{
		name: "another customer's poppy is 404", method: "GET", path: poppiesPath + "/" + poppyIDString,
		setup: func(m *servicehandler.MockServiceHandler, a *auth.AuthIdentity) {
			m.EXPECT().WebchatPoppyGet(gomock.Any(), a, uuid.FromStringOrNil(poppyIDString)).Return(nil, serviceerrors.ErrNotFound)
		},
		wantStatus: cerrors.StatusNotFound, wantReason: "RESOURCE_NOT_FOUND",
	}})
}

func Test_DeletePoppiesId(t *testing.T) {
	tmDelete := poppyTime("2026-12-22T02:00:00.000000Z")
	item := poppyMessage(poppyIDString, poppyTime("2026-12-22T01:02:03.000004Z"))
	item.TMDelete = tmDelete

	cases := []s3Case{
		{
			name: "success returns the deleted record", method: "DELETE", path: poppiesPath + "/" + poppyIDString,
			setup: func(m *servicehandler.MockServiceHandler, a *auth.AuthIdentity) {
				m.EXPECT().WebchatPoppyDelete(gomock.Any(), a, uuid.FromStringOrNil(poppyIDString)).Return(item, nil)
			},
			wantCode: 200, wantBody: s3JSON(item),
		},
		{name: "nil id", method: "DELETE", path: poppiesPath + "/" + poppyNilUUID, wantStatus: cerrors.StatusInvalidArgument, wantReason: "INVALID_ID"},
		{name: "no auth identity", method: "DELETE", path: poppiesPath + "/" + poppyIDString, noAuth: true, wantStatus: cerrors.StatusUnauthenticated, wantReason: "AUTHENTICATION_REQUIRED"},
	}
	cases = append(cases, poppyServiceErrorCases("DELETE", poppiesPath+"/"+poppyIDString, "", func(m *servicehandler.MockServiceHandler, a *auth.AuthIdentity, err error) {
		m.EXPECT().WebchatPoppyDelete(gomock.Any(), a, uuid.FromStringOrNil(poppyIDString)).Return(nil, err)
	})...)

	s3Run(t, cases)
}

// poppyBodyErrorCases are the bodies that never reach the service.
func poppyBodyErrorCases(method, path string) []s3Case {
	// a PUT body must not carry a slug key: that is a different error
	slug := `,"slug":"acme-support"`
	if method == "PUT" {
		slug = ""
	}
	mk := func(name, body, reason string) s3Case {
		return s3Case{name: name, method: method, path: path, body: strings.Replace(body, "%s", slug, 1), wantStatus: cerrors.StatusInvalidArgument, wantReason: reason}
	}

	return []s3Case{
		mk("empty body", "", "INVALID_JSON_BODY"),
		mk("body null", "null", "INVALID_JSON_BODY"),
		mk("body array", "[]", "INVALID_JSON_BODY"),
		mk("body string", `"x"`, "INVALID_JSON_BODY"),
		mk("truncated body", `{"name":`, "INVALID_JSON_BODY"),
		mk("name of the wrong type", `{"name":5%s}`, "INVALID_JSON_BODY"),
		mk("domains of the wrong type", `{"name":"n"%s,"domains":"a"}`, "INVALID_JSON_BODY"),
		mk("empty session flow id", `{"name":"n"%s,"session_flow_id":""}`, "INVALID_FLOW_ID"),
		mk("malformed session flow id", `{"name":"n"%s,"session_flow_id":"not-a-uuid"}`, "INVALID_FLOW_ID"),
		mk("empty message flow id", `{"name":"n"%s,"message_flow_id":""}`, "INVALID_FLOW_ID"),
		mk("malformed message flow id", `{"name":"n"%s,"message_flow_id":"not-a-uuid"}`, "INVALID_FLOW_ID"),
	}
}

func Test_PostPoppies(t *testing.T) {
	item := poppyMessage(poppyIDString, poppyTime("2026-12-22T01:02:03.000004Z"))
	flow1 := uuid.FromStringOrNil(poppyFlow1)
	flow2 := uuid.FromStringOrNil(poppyFlow2)

	create := func(name, body string, orgName, desc string, domains []string, sf, mf uuid.UUID) s3Case {
		return s3Case{
			name: name, method: "POST", path: poppiesPath, body: body,
			setup: func(m *servicehandler.MockServiceHandler, a *auth.AuthIdentity) {
				m.EXPECT().WebchatPoppyCreate(gomock.Any(), a, "n", "acme-support", orgName, desc, domains, sf, mf).Return(item, nil)
			},
			wantCode: 200, wantBody: s3JSON(item),
		}
	}

	cases := []s3Case{
		create("all fields", fmt.Sprintf(`{"name":"n","slug":"acme-support","organization_name":"o","agent_description":"d","domains":["example.com"],"session_flow_id":%q,"message_flow_id":%q}`, poppyFlow1, poppyFlow2), "o", "d", []string{"example.com"}, flow1, flow2),
		create("required fields only", `{"name":"n","slug":"acme-support"}`, "", "", nil, uuid.Nil, uuid.Nil),
		create("null values mean not set", `{"name":"n","slug":"acme-support","domains":null,"session_flow_id":null,"message_flow_id":null}`, "", "", nil, uuid.Nil, uuid.Nil),
		create("the nil uuid means no flow", fmt.Sprintf(`{"name":"n","slug":"acme-support","session_flow_id":%q,"message_flow_id":%q}`, poppyNilUUID, poppyNilUUID), "", "", nil, uuid.Nil, uuid.Nil),
		create("read-only and unknown keys are ignored", `{"name":"n","slug":"acme-support","id":"x","customer_id":"y","domain_status":"verified","tm_domain_check":"z","unknown":1}`, "", "", nil, uuid.Nil, uuid.Nil),
		{name: "no auth identity", method: "POST", path: poppiesPath, body: `{"name":"n","slug":"acme-support"}`, noAuth: true, wantStatus: cerrors.StatusUnauthenticated, wantReason: "AUTHENTICATION_REQUIRED"},
	}
	cases = append(cases, poppyBodyErrorCases("POST", poppiesPath)...)
	cases = append(cases, poppyServiceErrorCases("POST", poppiesPath, `{"name":"n","slug":"acme-support"}`, func(m *servicehandler.MockServiceHandler, a *auth.AuthIdentity, err error) {
		m.EXPECT().WebchatPoppyCreate(gomock.Any(), a, "n", "acme-support", "", "", []string(nil), uuid.Nil, uuid.Nil).Return(nil, err)
	})...)

	s3Run(t, cases)
}

func Test_PutPoppiesId(t *testing.T) {
	item := poppyMessage(poppyIDString, poppyTime("2026-12-22T01:02:03.000004Z"))
	id := uuid.FromStringOrNil(poppyIDString)
	flow1 := uuid.FromStringOrNil(poppyFlow1)
	flow2 := uuid.FromStringOrNil(poppyFlow2)
	path := poppiesPath + "/" + poppyIDString

	active := wcpoppy.StatusActive
	inactive := wcpoppy.StatusInactive
	blocked := []string{"https://agent.example.org/client.json"}
	empty := []string{}

	update := func(name, body string, orgName, desc string, domains []string, sf, mf uuid.UUID, status *wcpoppy.Status, blk *[]string) s3Case {
		return s3Case{
			name: name, method: "PUT", path: path, body: body,
			setup: func(m *servicehandler.MockServiceHandler, a *auth.AuthIdentity) {
				m.EXPECT().WebchatPoppyUpdate(gomock.Any(), a, id, "n", orgName, desc, domains, sf, mf, status, blk, wcpoppy.SignInChange{}).Return(item, nil)
			},
			wantCode: 200, wantBody: s3JSON(item),
		}
	}
	noList := (*[]string)(nil)
	noStatus := (*wcpoppy.Status)(nil)

	cases := []s3Case{
		update("all fields", fmt.Sprintf(`{"name":"n","organization_name":"o","agent_description":"d","domains":["example.com"],"session_flow_id":%q,"message_flow_id":%q,"status":"inactive","blocked_client_ids":["https://agent.example.org/client.json"]}`, poppyFlow1, poppyFlow2), "o", "d", []string{"example.com"}, flow1, flow2, &inactive, &blocked),
		update("status active", `{"name":"n","status":"active"}`, "", "", nil, uuid.Nil, uuid.Nil, &active, noList),
		update("omitted fields: descriptive fields cleared, control fields kept", `{"name":"n"}`, "", "", nil, uuid.Nil, uuid.Nil, noStatus, noList),
		update("null control fields are kept like omitted ones", `{"name":"n","status":null,"blocked_client_ids":null}`, "", "", nil, uuid.Nil, uuid.Nil, noStatus, noList),
		update("null descriptive fields are cleared", `{"name":"n","domains":null,"session_flow_id":null,"message_flow_id":null}`, "", "", nil, uuid.Nil, uuid.Nil, noStatus, noList),
		update("an empty blocked list clears the list", `{"name":"n","blocked_client_ids":[]}`, "", "", nil, uuid.Nil, uuid.Nil, noStatus, &empty),
		update("the nil uuid means no flow", fmt.Sprintf(`{"name":"n","session_flow_id":%q,"message_flow_id":%q}`, poppyNilUUID, poppyNilUUID), "", "", nil, uuid.Nil, uuid.Nil, noStatus, noList),
		update("read-only and unknown keys are ignored", `{"name":"n","id":"x","customer_id":"y","domain_status":"verified","tm_domain_check":"z","tm_create":"t","unknown":1}`, "", "", nil, uuid.Nil, uuid.Nil, noStatus, noList),
		{
			name: "sign-in settings are forwarded", method: "PUT", path: path,
			body: `{"name":"n","sign_in_enabled":true,"sign_in_source_number":"+15550100100","sign_in_daily_send_limit":10,"sign_in_scopes":[{"name":"orders.read","description":"Read orders","risk":"low","scope_hints":{"changes":"none","personal_data":false}},{"name":"x","description":"d","risk":"high","scope_hints":{"changes":"none"}}]}`,
			setup: func(m *servicehandler.MockServiceHandler, a *auth.AuthIdentity) {
				enabled, number, limit, personal := true, "+15550100100", 10, false
				scopes := []wcpoppy.Scope{
					{Name: "orders.read", Description: "Read orders", Risk: wcpoppy.ScopeRiskLow, ScopeHints: wcpoppy.ScopeHints{Changes: wcpoppy.ScopeChangesNone, PersonalData: &personal}},
					// a high risk and a missing hint reach the service, which refuses them
					{Name: "x", Description: "d", Risk: wcpoppy.ScopeRiskHigh, ScopeHints: wcpoppy.ScopeHints{Changes: wcpoppy.ScopeChangesNone}},
				}
				m.EXPECT().WebchatPoppyUpdate(gomock.Any(), a, id, "n", "", "", []string(nil), uuid.Nil, uuid.Nil, noStatus, noList,
					wcpoppy.SignInChange{Enabled: &enabled, SourceNumber: &number, Scopes: &scopes, DailySendLimit: &limit}).Return(item, nil)
			},
			wantCode: 200, wantBody: s3JSON(item),
		},
		{
			name: "empty sign-in values clear, null keeps", method: "PUT", path: path,
			body: `{"name":"n","sign_in_enabled":null,"sign_in_source_number":"","sign_in_scopes":[],"sign_in_daily_send_limit":null}`,
			setup: func(m *servicehandler.MockServiceHandler, a *auth.AuthIdentity) {
				number, scopes := "", []wcpoppy.Scope{}
				m.EXPECT().WebchatPoppyUpdate(gomock.Any(), a, id, "n", "", "", []string(nil), uuid.Nil, uuid.Nil, noStatus, noList,
					wcpoppy.SignInChange{SourceNumber: &number, Scopes: &scopes}).Return(item, nil)
			},
			wantCode: 200, wantBody: s3JSON(item),
		},
		{name: "nil id", method: "PUT", path: poppiesPath + "/" + poppyNilUUID, body: `{"name":"n"}`, wantStatus: cerrors.StatusInvalidArgument, wantReason: "INVALID_ID"},
		{name: "no auth identity", method: "PUT", path: path, body: `{"name":"n"}`, noAuth: true, wantStatus: cerrors.StatusUnauthenticated, wantReason: "AUTHENTICATION_REQUIRED"},
	}

	// the slug is immutable: any case, any value, null included
	for _, body := range []string{
		`{"name":"n","slug":"other"}`,
		`{"name":"n","Slug":"other"}`,
		`{"name":"n","SLUG":"other"}`,
		`{"name":"n","slug":null}`,
		`{"name":"n","slug":"acme-support"}`,
	} {
		cases = append(cases, s3Case{name: "slug key rejected: " + body, method: "PUT", path: path, body: body, wantStatus: cerrors.StatusInvalidArgument, wantReason: "SLUG_NOT_CHANGEABLE"})
	}

	cases = append(cases, poppyBodyErrorCases("PUT", path)...)
	cases = append(cases, poppyServiceErrorCases("PUT", path, `{"name":"n"}`, func(m *servicehandler.MockServiceHandler, a *auth.AuthIdentity, err error) {
		m.EXPECT().WebchatPoppyUpdate(gomock.Any(), a, id, "n", "", "", []string(nil), uuid.Nil, uuid.Nil, noStatus, noList, wcpoppy.SignInChange{}).Return(nil, err)
	})...)

	s3Run(t, cases)
}

// Test_Poppies_malformedParameters runs the routes with the production binding error
// handler: a path id or a page size that does not parse is refused by the generated
// wrapper before the handler (and the service) is reached.
func Test_Poppies_malformedParameters(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for _, tt := range []struct{ method, path, body string }{
		{"GET", poppiesPath + "/abc", ""},
		{"PUT", poppiesPath + "/abc", `{"name":"n"}`},
		{"DELETE", poppiesPath + "/abc", ""},
		{"GET", poppiesPath + "?page_size=abc", ""},
	} {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			// no call is expected: the mock fails the test on any call
			h := &server{serviceHandler: servicehandler.NewMockServiceHandler(mc)}

			r := gin.New()
			r.Use(middleware.RequestID())
			r.Use(func(c *gin.Context) { c.Set("auth_identity", s3Identity()) })
			openapi_server.RegisterHandlersWithOptions(r, h, openapi_server.GinServerOptions{ErrorHandler: BindingErrorHandler})

			var body io.Reader
			if tt.body != "" {
				body = strings.NewReader(tt.body)
			}
			req := httptest.NewRequest(tt.method, tt.path, body)
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			assertErrorResponse(t, w, cerrors.StatusInvalidArgument, "INVALID_REQUEST_PARAMETER")
		})
	}
}
