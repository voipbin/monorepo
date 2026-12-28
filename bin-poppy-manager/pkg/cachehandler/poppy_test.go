package cachehandler

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	commonidentity "monorepo/bin-common-handler/models/identity"

	"github.com/gofrs/uuid"

	"monorepo/bin-poppy-manager/models/poppy"
)

func testPoppyFixture() *poppy.Poppy {
	checked := time.Date(2026, time.December, 22, 1, 2, 3, 0, time.UTC)

	return &poppy.Poppy{
		Identity: commonidentity.Identity{
			ID:         uuid.FromStringOrNil("a0000000-0000-4000-8000-0000000000a1"),
			CustomerID: uuid.FromStringOrNil("c0000000-0000-4000-8000-0000000000a1"),
		},
		Name:             "Acme",
		Slug:             "cache-poppy",
		Status:           poppy.StatusActive,
		OrganizationName: "Acme Inc",
		AgentDescription: "Support agent",
		Domains:          []string{"example.com"},
		SessionFlowID:    uuid.FromStringOrNil("f0000000-0000-4000-8000-0000000000a1"),
		DomainStatus:     poppy.DomainStatusVerified,
		TMDomainCheck:    &checked,
		BlockedClientIDs: []string{},
	}
}

func Test_Poppy_Set_Get(t *testing.T) {
	h, mr := newTestHandler(t)
	ctx := testCtx(t)

	if err := h.PoppySet(ctx, testPoppyFixture()); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	key := "poppy:poppy:" + testPoppyFixture().ID.String()
	if !mr.Exists(key) {
		t.Errorf("Wrong match. expect: key %s", key)
	}

	res, err := h.PoppyGet(ctx, testPoppyFixture().ID)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if !reflect.DeepEqual(res, testPoppyFixture()) {
		t.Errorf("Wrong match.\nexpect: %+v\ngot: %+v", testPoppyFixture(), res)
	}

	// the empty lists stay lists in the cached copy
	var m map[string]any
	data, _ := json.Marshal(res)
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if _, ok := m["blocked_client_ids"].([]any); !ok {
		t.Errorf("Wrong match. expect: list, got: %v", m["blocked_client_ids"])
	}
}

func Test_Poppy_Get_miss(t *testing.T) {
	h, _ := newTestHandler(t)

	if _, err := h.PoppyGet(testCtx(t), uuid.FromStringOrNil("a0000000-0000-4000-8000-0000000000ff")); err == nil {
		t.Errorf("Wrong match. expect: err, got: ok")
	}
}

// Test_Poppy_Get_outdated: an entry without the email switch is a miss, so it is read again.
func Test_Poppy_Get_outdated(t *testing.T) {
	h, mr := newTestHandler(t)
	ctx := testCtx(t)
	id := testPoppyFixture().ID

	if err := mr.Set("poppy:poppy:"+id.String(), `{"id":"`+id.String()+`","sign_in_enabled":true}`); err != nil {
		t.Fatalf("could not set. err: %v", err)
	}
	if _, err := h.PoppyGet(ctx, id); err == nil {
		t.Errorf("Wrong match. expect: a miss, got: ok")
	}

	p := testPoppyFixture()
	p.SignInEmailEnabled = true
	if err := h.PoppySet(ctx, p); err != nil {
		t.Fatalf("could not set. err: %v", err)
	}
	res, err := h.PoppyGet(ctx, id)
	if err != nil || !res.SignInEmailEnabled {
		t.Errorf("Wrong match. expect: the email switch, got: %+v %v", res, err)
	}
}
