package poppy

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
)

func Test_BuildPoppyJSON(t *testing.T) {
	const issuer = "https://api.example.net/poppies/7a1d5a1e-0b5e-4c2a-9a0f-3f0a2b9c4d11"

	tests := []struct {
		name   string
		poppy  *Poppy
		domain string

		expect string
	}{
		{
			name: "all fields",
			poppy: &Poppy{
				Name:             "Acme",
				OrganizationName: "Acme Inc",
				AgentDescription: "Order and returns help",
			},
			domain: "example.com",
			expect: `{
  "protocol_version": "1.0",
  "organization": {
    "name": "Acme Inc",
    "domain": "example.com"
  },
  "auth": {
    "disabled": true,
    "issuer": "https://api.example.net/poppies/7a1d5a1e-0b5e-4c2a-9a0f-3f0a2b9c4d11"
  },
  "agent": {
    "protocols": [
      {
        "type": "poppy",
        "endpoint": "https://api.example.net/poppies/7a1d5a1e-0b5e-4c2a-9a0f-3f0a2b9c4d11/conversations",
        "description": "Order and returns help"
      }
    ]
  }
}
`,
		},
		{
			name: "empty optional fields use the name and the fallback description",
			poppy: &Poppy{
				Name: "Acme <&> Support",
			},
			domain: "shop.example.com",
			expect: `{
  "protocol_version": "1.0",
  "organization": {
    "name": "Acme <&> Support",
    "domain": "shop.example.com"
  },
  "auth": {
    "disabled": true,
    "issuer": "https://api.example.net/poppies/7a1d5a1e-0b5e-4c2a-9a0f-3f0a2b9c4d11"
  },
  "agent": {
    "protocols": [
      {
        "type": "poppy",
        "endpoint": "https://api.example.net/poppies/7a1d5a1e-0b5e-4c2a-9a0f-3f0a2b9c4d11/conversations",
        "description": "Questions and requests about this company's products and services."
      }
    ]
  }
}
`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := BuildPoppyJSON(tt.poppy, tt.domain, issuer)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if string(res) != tt.expect {
				t.Errorf("Wrong match.\nexpect: %s\ngot: %s", tt.expect, res)
			}

			// the same input gives the same bytes
			again, err := BuildPoppyJSON(tt.poppy, tt.domain, issuer)
			if err != nil || !bytes.Equal(res, again) {
				t.Errorf("Wrong match. the output is not deterministic. err: %v", err)
			}
		})
	}
}

// Test_BuildPoppyJSON_keySet pins every key of the document, so a forbidden key can not appear unnoticed.
func Test_BuildPoppyJSON_keySet(t *testing.T) {
	res, err := BuildPoppyJSON(&Poppy{Name: "Acme"}, "example.com", "https://api.example.net/poppies/7a1d5a1e-0b5e-4c2a-9a0f-3f0a2b9c4d11")
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	var doc map[string]any
	if errUnmarshal := json.Unmarshal(res, &doc); errUnmarshal != nil {
		t.Fatalf("Wrong match. expect: valid json, got: %v", errUnmarshal)
	}

	keys := func(m map[string]any) map[string]bool {
		r := map[string]bool{}
		for k := range m {
			r[k] = true
		}
		return r
	}

	expectTop := map[string]bool{"protocol_version": true, "organization": true, "auth": true, "agent": true}
	if !reflect.DeepEqual(keys(doc), expectTop) {
		t.Errorf("Wrong match. expect: %v, got: %v", expectTop, keys(doc))
	}
	if got := keys(doc["organization"].(map[string]any)); !reflect.DeepEqual(got, map[string]bool{"name": true, "domain": true}) {
		t.Errorf("Wrong match. organization keys: %v", got)
	}
	if got := keys(doc["auth"].(map[string]any)); !reflect.DeepEqual(got, map[string]bool{"disabled": true, "issuer": true}) {
		t.Errorf("Wrong match. auth keys: %v", got)
	}
	agent := doc["agent"].(map[string]any)
	if got := keys(agent); !reflect.DeepEqual(got, map[string]bool{"protocols": true}) {
		t.Errorf("Wrong match. agent keys: %v", got)
	}
	protocols := agent["protocols"].([]any)
	if len(protocols) != 1 {
		t.Fatalf("Wrong match. expect: 1 protocol, got: %d", len(protocols))
	}
	if got := keys(protocols[0].(map[string]any)); !reflect.DeepEqual(got, map[string]bool{"type": true, "endpoint": true, "description": true}) {
		t.Errorf("Wrong match. protocol keys (no access hint): %v", got)
	}
	if doc["auth"].(map[string]any)["disabled"] != true {
		t.Errorf("Wrong match. auth.disabled must be true")
	}
}

func Test_BuildProtectedResource(t *testing.T) {
	res, err := BuildProtectedResource("example.com", "https://api.example.net/poppies/7a1d5a1e-0b5e-4c2a-9a0f-3f0a2b9c4d11")
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	expect := `{
  "resource": "https://example.com",
  "authorization_servers": [
    "https://api.example.net/poppies/7a1d5a1e-0b5e-4c2a-9a0f-3f0a2b9c4d11"
  ]
}
`
	if string(res) != expect {
		t.Errorf("Wrong match.\nexpect: %s\ngot: %s", expect, res)
	}
}

func Test_EffectiveValues(t *testing.T) {
	if got := EffectiveOrganizationName("Acme Inc", "Acme"); got != "Acme Inc" {
		t.Errorf("Wrong match. expect: Acme Inc, got: %s", got)
	}
	if got := EffectiveOrganizationName("", "Acme"); got != "Acme" {
		t.Errorf("Wrong match. expect: Acme, got: %s", got)
	}
	if got := EffectiveAgentDescription(""); got != FallbackAgentDescription {
		t.Errorf("Wrong match. expect: the fallback, got: %s", got)
	}
	if got := EffectiveAgentDescription("help"); got != "help" {
		t.Errorf("Wrong match. expect: help, got: %s", got)
	}
}

func Test_IssuerAndEndpoint(t *testing.T) {
	issuer := Issuer("https://api.example.net", uuid.FromStringOrNil("7a1d5a1e-0b5e-4c2a-9a0f-3f0a2b9c4d11"))
	if issuer != "https://api.example.net/poppies/7a1d5a1e-0b5e-4c2a-9a0f-3f0a2b9c4d11" {
		t.Errorf("Wrong match. issuer: %s", issuer)
	}
	if got := ConversationEndpoint(issuer); got != "https://api.example.net/poppies/7a1d5a1e-0b5e-4c2a-9a0f-3f0a2b9c4d11/conversations" {
		t.Errorf("Wrong match. endpoint: %s", got)
	}
}

func Test_ParsePublicID(t *testing.T) {
	const id = "7a1d5a1e-0b5e-4c2a-9a0f-3f0a2b9c4d11"

	if res, ok := ParsePublicID(id); !ok || res.String() != id {
		t.Errorf("Wrong match. expect: %s, got: %v %s", id, ok, res)
	}

	for _, raw := range []string{
		"",
		"acme-support",
		"00000000-0000-0000-0000-000000000000",
		strings.ToUpper(id),
		"{" + id + "}",
		"urn:uuid:" + id,
		strings.ReplaceAll(id, "-", ""),
		id + " ",
		id + "/",
	} {
		if res, ok := ParsePublicID(raw); ok || res != uuid.Nil {
			t.Errorf("Wrong match. raw: %q, expect: refused, got: %v %s", raw, ok, res)
		}
	}
}
