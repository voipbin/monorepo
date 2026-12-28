package poppy

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	commonidentity "monorepo/bin-common-handler/models/identity"

	"github.com/gofrs/uuid"
)

func Test_ConvertWebhookMessage(t *testing.T) {
	tmCreate := time.Date(2026, 12, 22, 1, 2, 3, 0, time.UTC)
	tmCheck := time.Date(2026, 12, 22, 2, 2, 3, 0, time.UTC)

	tests := []struct {
		name string

		poppy *Poppy

		expectRes *WebhookMessage
	}{
		{
			name: "full record",

			poppy: &Poppy{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("11111111-1111-1111-1111-111111111111"),
					CustomerID: uuid.FromStringOrNil("22222222-2222-2222-2222-222222222222"),
				},
				Name:             "Support",
				Slug:             "acme-support",
				Status:           StatusActive,
				OrganizationName: "Acme",
				AgentDescription: "Answers support questions.",
				Domains:          []string{"example.com"},
				SessionFlowID:    uuid.FromStringOrNil("33333333-3333-3333-3333-333333333333"),
				MessageFlowID:    uuid.FromStringOrNil("44444444-4444-4444-4444-444444444444"),
				DomainStatus:     DomainStatusVerified,
				TMDomainCheck:    &tmCheck,
				BlockedClientIDs: []string{"https://agent.example.com/client.json"},
				TMCreate:         &tmCreate,

				SignInEnabled:        true,
				SignInSourceNumber:   "+15550100",
				SignInScopes:         []Scope{{Name: "orders.read"}},
				SignInDailySendLimit: 50,
			},

			expectRes: &WebhookMessage{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("11111111-1111-1111-1111-111111111111"),
					CustomerID: uuid.FromStringOrNil("22222222-2222-2222-2222-222222222222"),
				},
				Name:             "Support",
				Status:           StatusActive,
				OrganizationName: "Acme",
				AgentDescription: "Answers support questions.",
				Domains:          []string{"example.com"},
				SessionFlowID:    "33333333-3333-3333-3333-333333333333",
				MessageFlowID:    "44444444-4444-4444-4444-444444444444",
				DomainStatus:     DomainStatusVerified,
				TMDomainCheck:    &tmCheck,
				BlockedClientIDs: []string{"https://agent.example.com/client.json"},
				TMCreate:         &tmCreate,

				SignInEnabled:        true,
				SignInPhoneEnabled:   true,
				SignInSourceNumber:   "+15550100",
				SignInScopes:         []Scope{{Name: "orders.read"}},
				SignInDailySendLimit: 50,
			},
		},
		{
			name: "nil lists become empty lists and nil flows are the nil uuid",

			poppy: &Poppy{
				Name:         "Support",
				Slug:         "acme-support",
				Status:       StatusInactive,
				DomainStatus: DomainStatusUnverified,
			},

			expectRes: &WebhookMessage{
				Name:             "Support",
				Status:           StatusInactive,
				Domains:          []string{},
				SessionFlowID:    "00000000-0000-0000-0000-000000000000",
				MessageFlowID:    "00000000-0000-0000-0000-000000000000",
				DomainStatus:     DomainStatusUnverified,
				BlockedClientIDs: []string{},
				SignInScopes:     []Scope{},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := tt.poppy.ConvertWebhookMessage()
			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_ConvertWebhookMessage_copiesLists(t *testing.T) {
	p := &Poppy{Domains: []string{"example.com"}, BlockedClientIDs: []string{"a"}}

	res := p.ConvertWebhookMessage()
	res.Domains[0] = "changed.example.com"
	res.BlockedClientIDs[0] = "b"

	if p.Domains[0] != "example.com" || p.BlockedClientIDs[0] != "a" {
		t.Errorf("The conversion must not share the lists with the model. domains: %v, blocked: %v", p.Domains, p.BlockedClientIDs)
	}
}

func Test_WebhookMessage_json(t *testing.T) {
	res := (&Poppy{Name: "n", Slug: "acme-support"}).ConvertWebhookMessage()

	b, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("Could not marshal. err: %v", err)
	}

	var got map[string]json.RawMessage
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("Could not unmarshal. err: %v", err)
	}

	for _, key := range []string{
		"id", "customer_id", "name", "status", "organization_name", "agent_description",
		"domains", "session_flow_id", "message_flow_id", "domain_status", "blocked_client_ids",
	} {
		if _, ok := got[key]; !ok {
			t.Errorf("The key %q is missing. body: %s", key, b)
		}
	}
	if _, ok := got["slug"]; ok {
		t.Errorf("The response must not carry the slug. body: %s", b)
	}
	for _, key := range []string{"tm_domain_check", "tm_create", "tm_update", "tm_delete"} {
		if _, ok := got[key]; ok {
			t.Errorf("The key %q must be omitted when unset. body: %s", key, b)
		}
	}
	if string(got["domains"]) != "[]" || string(got["blocked_client_ids"]) != "[]" {
		t.Errorf("The lists must be empty arrays, not null. body: %s", b)
	}
}
