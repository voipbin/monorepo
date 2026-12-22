package listenhandler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"testing"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-webchat-manager/models/poppy"
	"monorepo/bin-webchat-manager/pkg/dbhandler"
)

const testIDPoppy = "11111111-aaaa-bbbb-cccc-0000000000a1"

func testPoppy(id string) *poppy.Poppy {
	return &poppy.Poppy{
		Identity: commonidentity.Identity{
			ID:         uuid.FromStringOrNil(id),
			CustomerID: uuid.FromStringOrNil(testIDCust),
		},
		Name:             "test poppy",
		Slug:             "test-poppy",
		Status:           poppy.StatusActive,
		Domains:          []string{"example.com"},
		DomainStatus:     poppy.DomainStatusUnverified,
		BlockedClientIDs: []string{},
	}
}

func assertPoppyBody(t *testing.T, res *sock.Response, expect *poppy.Poppy) {
	t.Helper()

	if res.StatusCode != http.StatusOK {
		t.Fatalf("Wrong match. expect: %d, got: %d", http.StatusOK, res.StatusCode)
	}
	if res.DataType != "application/json" {
		t.Errorf("Wrong match. expect: application/json, got: %s", res.DataType)
	}

	var got poppy.Poppy
	if err := json.Unmarshal(res.Data, &got); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if !reflect.DeepEqual(&got, expect) {
		t.Errorf("Wrong match.\nexpect: %+v\ngot: %+v", expect, &got)
	}
}

func Test_processV1PoppiesPost(t *testing.T) {
	flowSession := "22222222-aaaa-bbbb-cccc-000000000001"

	t.Run("fields are forwarded", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, m := newTestHandler(mc)
		expect := testPoppy(testIDPoppy)

		m.poppy.EXPECT().Create(
			gomock.Any(),
			uuid.FromStringOrNil(testIDCust),
			"test poppy",
			"test-poppy",
			"Acme Inc",
			"Support agent",
			[]string{"example.com"},
			uuid.FromStringOrNil(flowSession),
			uuid.Nil,
		).Return(expect, nil)

		data := `{"customer_id":"` + testIDCust + `","name":"test poppy","slug":"test-poppy","organization_name":"Acme Inc","agent_description":"Support agent","domains":["example.com"],"session_flow_id":"` + flowSession + `"}`
		res, err := h.processV1PoppiesPost(context.Background(), newTestRequest(sock.RequestMethodPost, "/v1/poppies", data))
		if err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		assertPoppyBody(t, res, expect)
	})

	t.Run("bad json is 400", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, _ := newTestHandler(mc)

		res, _ := h.processV1PoppiesPost(context.Background(), newTestRequest(sock.RequestMethodPost, "/v1/poppies", `{bad`))
		if res.StatusCode != http.StatusBadRequest {
			t.Errorf("Wrong match. expect: 400, got: %d", res.StatusCode)
		}
	})

	errs := []struct {
		name   string
		err    error
		expect int
	}{
		{"invalid argument is 400", cerrors.InvalidArgument(outline.ServiceNameWebchatManager, "POPPY_SLUG_INVALID", "bad"), http.StatusBadRequest},
		{"duplicate slug is 409", cerrors.AlreadyExists(outline.ServiceNameWebchatManager, "POPPY_SLUG_ALREADY_EXISTS", "taken"), http.StatusConflict},
		{"untyped error is 500", errors.New("boom"), http.StatusInternalServerError},
	}
	for _, e := range errs {
		t.Run(e.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			h, m := newTestHandler(mc)

			m.poppy.EXPECT().Create(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, e.err)

			data := `{"customer_id":"` + testIDCust + `","name":"x","slug":"test-poppy"}`
			res, _ := h.processV1PoppiesPost(context.Background(), newTestRequest(sock.RequestMethodPost, "/v1/poppies", data))
			if res.StatusCode != e.expect {
				t.Errorf("Wrong match. expect: %d, got: %d", e.expect, res.StatusCode)
			}
		})
	}
}

func Test_processV1PoppiesIDGet(t *testing.T) {
	uri := "/v1/poppies/" + testIDPoppy

	t.Run("customer is forwarded", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, m := newTestHandler(mc)
		expect := testPoppy(testIDPoppy)

		m.poppy.EXPECT().Get(gomock.Any(), uuid.FromStringOrNil(testIDCust), uuid.FromStringOrNil(testIDPoppy)).Return(expect, nil)

		res, err := h.processV1PoppiesIDGet(context.Background(), newTestRequest(sock.RequestMethodGet, uri, `{"customer_id":"`+testIDCust+`"}`))
		if err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		assertPoppyBody(t, res, expect)
	})

	t.Run("not found is 404", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, m := newTestHandler(mc)

		m.poppy.EXPECT().Get(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, dbhandler.ErrNotFound)

		res, _ := h.processV1PoppiesIDGet(context.Background(), newTestRequest(sock.RequestMethodGet, uri, `{"customer_id":"`+testIDCust+`"}`))
		if res.StatusCode != http.StatusNotFound {
			t.Errorf("Wrong match. expect: 404, got: %d", res.StatusCode)
		}
	})

	bad := []struct {
		name string
		uri  string
		data string
	}{
		{"empty body", uri, ""},
		{"bad json", uri, `{bad`},
		{"missing customer", uri, `{}`},
		{"nil customer", uri, `{"customer_id":"` + testIDNil + `"}`},
		{"null body", uri, `null`},
		{"nil poppy id", "/v1/poppies/" + testIDNil, `{"customer_id":"` + testIDCust + `"}`},
		{"short uri", "/v1/poppies", `{"customer_id":"` + testIDCust + `"}`},
	}
	for _, b := range bad {
		t.Run(b.name+" is 400", func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			h, _ := newTestHandler(mc)

			res, _ := h.processV1PoppiesIDGet(context.Background(), newTestRequest(sock.RequestMethodGet, b.uri, b.data))
			if res.StatusCode != http.StatusBadRequest {
				t.Errorf("Wrong match. expect: 400, got: %d", res.StatusCode)
			}
		})
	}
}

func Test_processV1PoppiesIDDelete(t *testing.T) {
	uri := "/v1/poppies/" + testIDPoppy

	t.Run("customer is forwarded", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, m := newTestHandler(mc)
		expect := testPoppy(testIDPoppy)

		m.poppy.EXPECT().Delete(gomock.Any(), uuid.FromStringOrNil(testIDCust), uuid.FromStringOrNil(testIDPoppy)).Return(expect, nil)

		res, err := h.processV1PoppiesIDDelete(context.Background(), newTestRequest(sock.RequestMethodDelete, uri, `{"customer_id":"`+testIDCust+`"}`))
		if err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		assertPoppyBody(t, res, expect)
	})

	t.Run("another customer is 404", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, m := newTestHandler(mc)

		m.poppy.EXPECT().Delete(gomock.Any(), uuid.FromStringOrNil(testIDOther), uuid.FromStringOrNil(testIDPoppy)).Return(nil, dbhandler.ErrNotFound)

		res, _ := h.processV1PoppiesIDDelete(context.Background(), newTestRequest(sock.RequestMethodDelete, uri, `{"customer_id":"`+testIDOther+`"}`))
		if res.StatusCode != http.StatusNotFound {
			t.Errorf("Wrong match. expect: 404, got: %d", res.StatusCode)
		}
	})

	for _, data := range []string{"", `{bad`, `{}`, `{"customer_id":"` + testIDNil + `"}`} {
		t.Run("bad body is 400: "+data, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			h, _ := newTestHandler(mc)

			res, _ := h.processV1PoppiesIDDelete(context.Background(), newTestRequest(sock.RequestMethodDelete, uri, data))
			if res.StatusCode != http.StatusBadRequest {
				t.Errorf("Wrong match. expect: 400, got: %d", res.StatusCode)
			}
		})
	}

	t.Run("nil poppy id is 400", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, _ := newTestHandler(mc)

		res, _ := h.processV1PoppiesIDDelete(context.Background(), newTestRequest(sock.RequestMethodDelete, "/v1/poppies/"+testIDNil, `{"customer_id":"`+testIDCust+`"}`))
		if res.StatusCode != http.StatusBadRequest {
			t.Errorf("Wrong match. expect: 400, got: %d", res.StatusCode)
		}
	})
}

func Test_processV1PoppiesIDPut(t *testing.T) {
	uri := "/v1/poppies/" + testIDPoppy
	inactive := poppy.StatusInactive
	blocked := []string{"client-a"}

	t.Run("fields are forwarded", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, m := newTestHandler(mc)
		expect := testPoppy(testIDPoppy)

		m.poppy.EXPECT().Update(
			gomock.Any(),
			uuid.FromStringOrNil(testIDCust),
			uuid.FromStringOrNil(testIDPoppy),
			"renamed", "Acme Inc", "Support agent", []string{"example.com"},
			uuid.Nil, uuid.Nil,
			&inactive, &blocked,
			poppy.SignInChange{},
		).Return(expect, nil)

		data := `{"customer_id":"` + testIDCust + `","name":"renamed","organization_name":"Acme Inc","agent_description":"Support agent","domains":["example.com"],"status":"inactive","blocked_client_ids":["client-a"]}`
		res, err := h.processV1PoppiesIDPut(context.Background(), newTestRequest(sock.RequestMethodPut, uri, data))
		if err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		assertPoppyBody(t, res, expect)
	})

	t.Run("omitted status and blocked ids are nil, an empty list is kept as empty", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, m := newTestHandler(mc)
		empty := []string{}

		m.poppy.EXPECT().Update(gomock.Any(), gomock.Any(), gomock.Any(), "a", "", "", gomock.Any(), gomock.Any(), gomock.Any(), nil, nil, poppy.SignInChange{}).Return(testPoppy(testIDPoppy), nil)
		m.poppy.EXPECT().Update(gomock.Any(), gomock.Any(), gomock.Any(), "b", "", "", gomock.Any(), gomock.Any(), gomock.Any(), nil, &empty, poppy.SignInChange{}).Return(testPoppy(testIDPoppy), nil)

		for _, data := range []string{
			`{"customer_id":"` + testIDCust + `","name":"a"}`,
			`{"customer_id":"` + testIDCust + `","name":"b","blocked_client_ids":[]}`,
		} {
			res, _ := h.processV1PoppiesIDPut(context.Background(), newTestRequest(sock.RequestMethodPut, uri, data))
			if res.StatusCode != http.StatusOK {
				t.Errorf("Wrong match. expect: 200, got: %d", res.StatusCode)
			}
		}
	})

	// the strict mocks fail on any call to the business handler
	badBodies := []struct {
		name string
		data string
	}{
		{"slug key", `{"customer_id":"` + testIDCust + `","name":"x","slug":"other"}`},
		{"slug key null", `{"customer_id":"` + testIDCust + `","name":"x","slug":null}`},
		{"slug key capitalized", `{"customer_id":"` + testIDCust + `","name":"x","Slug":"other"}`},
		{"slug key upper case", `{"customer_id":"` + testIDCust + `","name":"x","SLUG":"other"}`},
		{"slug key only", `{"slug":"other"}`},
		{"empty body", ``},
		{"bad json", `{bad`},
		{"missing customer", `{"name":"x"}`},
		{"nil customer", `{"customer_id":"` + testIDNil + `","name":"x"}`},
		{"null body", `null`},
	}
	for _, b := range badBodies {
		t.Run(b.name+" is 400", func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			h, _ := newTestHandler(mc)

			res, _ := h.processV1PoppiesIDPut(context.Background(), newTestRequest(sock.RequestMethodPut, uri, b.data))
			if res.StatusCode != http.StatusBadRequest {
				t.Errorf("Wrong match. expect: 400, got: %d", res.StatusCode)
			}
		})
	}

	t.Run("nil poppy id is 400", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, _ := newTestHandler(mc)

		res, _ := h.processV1PoppiesIDPut(context.Background(), newTestRequest(sock.RequestMethodPut, "/v1/poppies/"+testIDNil, `{"customer_id":"`+testIDCust+`","name":"x"}`))
		if res.StatusCode != http.StatusBadRequest {
			t.Errorf("Wrong match. expect: 400, got: %d", res.StatusCode)
		}
	})

	t.Run("another customer is 404", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, m := newTestHandler(mc)

		m.poppy.EXPECT().Update(gomock.Any(), uuid.FromStringOrNil(testIDOther), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, dbhandler.ErrNotFound)

		res, _ := h.processV1PoppiesIDPut(context.Background(), newTestRequest(sock.RequestMethodPut, uri, `{"customer_id":"`+testIDOther+`","name":"x"}`))
		if res.StatusCode != http.StatusNotFound {
			t.Errorf("Wrong match. expect: 404, got: %d", res.StatusCode)
		}
	})
}

func Test_processV1PoppiesSlugGet(t *testing.T) {
	t.Run("found", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, m := newTestHandler(mc)
		expect := testPoppy(testIDPoppy)

		m.poppy.EXPECT().GetBySlug(gomock.Any(), "test-poppy").Return(expect, nil)

		res, err := h.processV1PoppiesSlugGet(context.Background(), newTestRequest(sock.RequestMethodGet, "/v1/poppies/slug/test-poppy", ""))
		if err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		assertPoppyBody(t, res, expect)
	})

	t.Run("not found is 404", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, m := newTestHandler(mc)

		m.poppy.EXPECT().GetBySlug(gomock.Any(), "gone").Return(nil, dbhandler.ErrNotFound)

		res, _ := h.processV1PoppiesSlugGet(context.Background(), newTestRequest(sock.RequestMethodGet, "/v1/poppies/slug/gone", ""))
		if res.StatusCode != http.StatusNotFound {
			t.Errorf("Wrong match. expect: 404, got: %d", res.StatusCode)
		}
	})

	t.Run("uri that is not a slug is 404 without a business call", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, _ := newTestHandler(mc)

		res, _ := h.processV1PoppiesSlugGet(context.Background(), newTestRequest(sock.RequestMethodGet, "/v1/poppies/slug/Bad_Slug", ""))
		if res.StatusCode != http.StatusNotFound {
			t.Errorf("Wrong match. expect: 404, got: %d", res.StatusCode)
		}
	})
}

func Test_processV1PoppiesGet(t *testing.T) {
	t.Run("filters and pagination are forwarded", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, m := newTestHandler(mc)
		expect := testPoppy(testIDPoppy)

		m.poppy.EXPECT().List(
			gomock.Any(),
			uint64(10),
			"2023-02-15T03:22:17.994000Z",
			gomock.Any(),
		).DoAndReturn(func(_ context.Context, _ uint64, _ string, f map[poppy.Field]any) ([]*poppy.Poppy, error) {
			if f[poppy.FieldCustomerID] != uuid.FromStringOrNil(testIDCust) || len(f) != 2 || f[poppy.FieldStatus] == nil {
				t.Errorf("Wrong match. filters: %v", f)
			}
			return []*poppy.Poppy{expect}, nil
		})

		uri := "/v1/poppies?page_size=10&page_token=2023-02-15T03:22:17.994000Z"
		res, err := h.processV1PoppiesGet(context.Background(), newTestRequest(sock.RequestMethodGet, uri, `{"customer_id":"`+testIDCust+`","status":"active"}`))
		if err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		if res.StatusCode != http.StatusOK {
			t.Fatalf("Wrong match. expect: 200, got: %d", res.StatusCode)
		}
		var got []*poppy.Poppy
		if err := json.Unmarshal(res.Data, &got); err != nil || len(got) != 1 {
			t.Errorf("Wrong match. expect: 1 item, got: %v, %v", got, err)
		}
	})

	t.Run("missing page size is forwarded as zero", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, m := newTestHandler(mc)

		m.poppy.EXPECT().List(gomock.Any(), uint64(0), "", gomock.Any()).Return([]*poppy.Poppy{}, nil)

		res, _ := h.processV1PoppiesGet(context.Background(), newTestRequest(sock.RequestMethodGet, "/v1/poppies?page_size=-5", `{"customer_id":"`+testIDCust+`"}`))
		if res.StatusCode != http.StatusOK {
			t.Errorf("Wrong match. expect: 200, got: %d", res.StatusCode)
		}
	})

	bad := []struct {
		name string
		data string
	}{
		{"filter value of an object", `{"customer_id":{"a":1}}`},
		{"filter value of an array", `{"customer_id":["` + testIDCust + `"]}`},
		{"filter value of null", `{"customer_id":null}`},
		{"invalid uuid string", `{"customer_id":"not-a-uuid"}`},
		{"bad json", `{bad`},
	}
	for _, b := range bad {
		t.Run(b.name+" is 400", func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			h, _ := newTestHandler(mc)

			res, _ := h.processV1PoppiesGet(context.Background(), newTestRequest(sock.RequestMethodGet, "/v1/poppies?page_size=10", b.data))
			if res.StatusCode != http.StatusBadRequest {
				t.Errorf("Wrong match. expect: 400, got: %d", res.StatusCode)
			}
		})
	}

	t.Run("handler error is mapped", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, m := newTestHandler(mc)

		m.poppy.EXPECT().List(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, cerrors.InvalidArgument(outline.ServiceNameWebchatManager, "POPPY_CUSTOMER_REQUIRED", "x"))

		res, _ := h.processV1PoppiesGet(context.Background(), newTestRequest(sock.RequestMethodGet, "/v1/poppies?page_size=10", `{}`))
		if res.StatusCode != http.StatusBadRequest {
			t.Errorf("Wrong match. expect: 400, got: %d", res.StatusCode)
		}
	})
}

// Test_processRequest_poppiesRouting checks the dispatch of the poppy routes, including that the
// slug route is not taken for the id route and the other way around.
func Test_processRequest_poppiesRouting(t *testing.T) {
	uuidLikeSlug := "11111111-aaaa-bbbb-cccc-0000000000b2"

	tests := []struct {
		name   string
		method sock.RequestMethod
		uri    string
		data   string
		expect func(m *testMocks)

		expectStatus int
	}{
		{
			name: "post", method: sock.RequestMethodPost, uri: "/v1/poppies", data: `{"customer_id":"` + testIDCust + `"}`,
			expect: func(m *testMocks) {
				m.poppy.EXPECT().Create(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(testPoppy(testIDPoppy), nil)
			},
			expectStatus: 200,
		},
		{
			name: "list", method: sock.RequestMethodGet, uri: "/v1/poppies?page_size=10", data: `{"customer_id":"` + testIDCust + `"}`,
			expect: func(m *testMocks) {
				m.poppy.EXPECT().List(gomock.Any(), uint64(10), "", gomock.Any()).Return([]*poppy.Poppy{}, nil)
			},
			expectStatus: 200,
		},
		{
			name: "get by id", method: sock.RequestMethodGet, uri: "/v1/poppies/" + testIDPoppy, data: `{"customer_id":"` + testIDCust + `"}`,
			expect: func(m *testMocks) {
				m.poppy.EXPECT().Get(gomock.Any(), uuid.FromStringOrNil(testIDCust), uuid.FromStringOrNil(testIDPoppy)).Return(testPoppy(testIDPoppy), nil)
			},
			expectStatus: 200,
		},
		{
			name: "put by id", method: sock.RequestMethodPut, uri: "/v1/poppies/" + testIDPoppy, data: `{"customer_id":"` + testIDCust + `","name":"x"}`,
			expect: func(m *testMocks) {
				m.poppy.EXPECT().Update(gomock.Any(), gomock.Any(), uuid.FromStringOrNil(testIDPoppy), "x", "", "", gomock.Any(), gomock.Any(), gomock.Any(), nil, nil, poppy.SignInChange{}).Return(testPoppy(testIDPoppy), nil)
			},
			expectStatus: 200,
		},
		{
			name: "delete by id", method: sock.RequestMethodDelete, uri: "/v1/poppies/" + testIDPoppy, data: `{"customer_id":"` + testIDCust + `"}`,
			expect: func(m *testMocks) {
				m.poppy.EXPECT().Delete(gomock.Any(), gomock.Any(), uuid.FromStringOrNil(testIDPoppy)).Return(testPoppy(testIDPoppy), nil)
			},
			expectStatus: 200,
		},
		{
			name: "get by slug", method: sock.RequestMethodGet, uri: "/v1/poppies/slug/acme-support",
			expect: func(m *testMocks) {
				m.poppy.EXPECT().GetBySlug(gomock.Any(), "acme-support").Return(testPoppy(testIDPoppy), nil)
			},
			expectStatus: 200,
		},
		{
			name: "a slug that looks like an id still goes to the slug route", method: sock.RequestMethodGet, uri: "/v1/poppies/slug/" + uuidLikeSlug,
			expect: func(m *testMocks) {
				m.poppy.EXPECT().GetBySlug(gomock.Any(), uuidLikeSlug).Return(testPoppy(testIDPoppy), nil)
			},
			expectStatus: 200,
		},
		{name: "post on the slug route is not found", method: sock.RequestMethodPost, uri: "/v1/poppies/slug/acme-support", expectStatus: 404},
		{name: "delete on the slug route is not found", method: sock.RequestMethodDelete, uri: "/v1/poppies/slug/acme-support", expectStatus: 404},
		{name: "a uri that only ends with the poppy path is not routed", method: sock.RequestMethodGet, uri: "/x/v1/poppies/" + testIDPoppy, data: `{"customer_id":"` + testIDCust + `"}`, expectStatus: 404},
		{name: "put on the list route is not found", method: sock.RequestMethodPut, uri: "/v1/poppies", expectStatus: 404},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			h, m := newTestHandler(mc)

			if tt.expect != nil {
				tt.expect(m)
			}

			res, err := h.processRequest(newTestRequest(tt.method, tt.uri, tt.data))
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res.StatusCode != tt.expectStatus {
				t.Errorf("Wrong match. expect: %d, got: %d", tt.expectStatus, res.StatusCode)
			}
		})
	}
}

func Test_poppyResponse_marshalFailure(t *testing.T) {
	res, err := poppyResponse(logrus.NewEntry(logrus.StandardLogger()), make(chan int))
	if err != nil || res.StatusCode != http.StatusInternalServerError {
		t.Errorf("Wrong match. expect: 500, got: %v, %v", res, err)
	}
}
