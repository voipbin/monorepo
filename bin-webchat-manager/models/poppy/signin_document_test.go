package poppy

import (
	"strings"
	"testing"
)

func Test_BuildPoppyJSON_signIn(t *testing.T) {
	personal := true
	base := Poppy{
		Name:               "Shop",
		SignInEnabled:      true,
		SignInSourceNumber: "+15550100",
		SignInScopes: []Scope{
			{Name: "orders:read", Description: "See your orders", ScopeHints: ScopeHints{Changes: ScopeChangesNone, PersonalData: &personal}},
		},
	}

	off := `{
  "protocol_version": "1.0",
  "organization": {
    "name": "Shop",
    "domain": "example.com"
  },
  "auth": {
    "disabled": true,
    "issuer": "https://api.example.net/poppies/shop"
  },
  "agent": {
    "protocols": [
      {
        "type": "poppy",
        "endpoint": "https://api.example.net/poppies/shop/conversations",
        "description": "Questions and requests about this company's products and services."
      }
    ]
  }
}
`
	issuer := "    \"disabled\": true,\n    \"issuer\": \"https://api.example.net/poppies/shop\"\n"
	history := "\"voipbin:history\": {\n        \"changes\": \"none\",\n        \"personal_data\": true\n      }\n"

	on := strings.Replace(off, issuer, `    "disabled": false,
    "issuer": "https://api.example.net/poppies/shop",
    "scopes": {
      "orders:read": "See your orders",
      "voipbin:history": "Read your previous conversations with this company."
    },
    "scope_hints": {
      "orders:read": {
        "changes": "none",
        "personal_data": true
      },
      `+history+`    }
`, 1)
	onPlatformOnly := strings.Replace(off, issuer, `    "disabled": false,
    "issuer": "https://api.example.net/poppies/shop",
    "scopes": {
      "voipbin:history": "Read your previous conversations with this company."
    },
    "scope_hints": {
      `+history+`    }
`, 1)

	noScope := base
	noScope.SignInScopes = []Scope{}
	noNumber := base
	noNumber.SignInSourceNumber = ""
	disabled := base
	disabled.SignInEnabled = false

	tests := []struct {
		name   string
		poppy  Poppy
		expect string
	}{
		{"sign-in on", base, on},
		{"sign-in off keeps the bytes", disabled, off},
		{"only the platform permission", noScope, onPlatformOnly},
		{"no source number", noNumber, off},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := BuildPoppyJSON(&tt.poppy, "example.com", "https://api.example.net/poppies/shop")
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if string(res) != tt.expect {
				t.Errorf("Wrong match.\nexpect: %s\ngot: %s", tt.expect, res)
			}
		})
	}
}
