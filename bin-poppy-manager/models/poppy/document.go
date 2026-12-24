package poppy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/gofrs/uuid"
)

// ProtocolVersion is the Poppy protocol version of the generated documents.
const ProtocolVersion = "1.0"

// FallbackAgentDescription is used when the configuration has no agent description:
// every entry of agent.protocols needs a description.
const FallbackAgentDescription = "Questions and requests about this company's products and services."

// EffectiveOrganizationName returns the organization name of the documents:
// the organization name, or the configuration name when it is empty.
func EffectiveOrganizationName(organizationName, name string) string {
	if organizationName != "" {
		return organizationName
	}

	return name
}

// EffectiveAgentDescription returns the agent description of the documents.
func EffectiveAgentDescription(agentDescription string) string {
	if agentDescription != "" {
		return agentDescription
	}

	return FallbackAgentDescription
}

// Issuer returns the issuer identifier of the poppy under the normalized base URL.
func Issuer(base string, id uuid.UUID) string {
	return base + "/poppies/" + id.String()
}

// ParsePublicID returns the poppy id of an issuer path. Only the lowercase canonical form of an id
// that is not nil is taken, so that one poppy has one address.
func ParsePublicID(raw string) (uuid.UUID, bool) {
	id := uuid.FromStringOrNil(raw)
	if id == uuid.Nil || id.String() != raw {
		return uuid.Nil, false
	}

	return id, true
}

// ConversationEndpoint returns the conversation endpoint of the issuer.
func ConversationEndpoint(issuer string) string {
	return issuer + "/conversations"
}

type documentPoppyJSON struct {
	ProtocolVersion string               `json:"protocol_version"`
	Organization    documentOrganization `json:"organization"`
	Auth            documentAuth         `json:"auth"`
	Agent           documentAgent        `json:"agent"`
}

type documentOrganization struct {
	Name   string `json:"name"`
	Domain string `json:"domain"`
}

type documentAuth struct {
	Disabled   bool                  `json:"disabled"`
	Issuer     string                `json:"issuer"`
	Scopes     map[string]string     `json:"scopes,omitempty"`
	ScopeHints map[string]ScopeHints `json:"scope_hints,omitempty"`
}

type documentAgent struct {
	Protocols []documentProtocol `json:"protocols"`
}

type documentProtocol struct {
	Type        string `json:"type"`
	Endpoint    string `json:"endpoint"`
	Description string `json:"description"`
}

type documentProtectedResource struct {
	Resource             string   `json:"resource"`
	AuthorizationServers []string `json:"authorization_servers"`
}

// encodeDocument serializes the value the same way every time: field order of the struct,
// two-space indent, no HTML escaping and one trailing newline.
func encodeDocument(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, fmt.Errorf("could not encode the document. err: %w", err)
	}

	return buf.Bytes(), nil
}

// documentSignIn returns the "auth" member of poppy.json. A configuration that offers no sign-in
// still names its issuer, which exists from the start.
func documentSignIn(p *Poppy, issuer string) documentAuth {
	res := documentAuth{Disabled: true, Issuer: issuer}
	if !p.OffersSignIn() {
		return res
	}

	res.Disabled = false
	res.Scopes = map[string]string{}
	res.ScopeHints = map[string]ScopeHints{}
	for _, s := range p.OfferedScopes() {
		res.Scopes[s.Name] = s.Description
		res.ScopeHints[s.Name] = s.ScopeHints
	}

	return res
}

// BuildPoppyJSON returns the poppy.json document the customer publishes on the domain.
// No access hint or extension is listed.
func BuildPoppyJSON(p *Poppy, domain string, issuer string) ([]byte, error) {
	return encodeDocument(&documentPoppyJSON{
		ProtocolVersion: ProtocolVersion,
		Organization: documentOrganization{
			Name:   EffectiveOrganizationName(strings.TrimSpace(p.OrganizationName), p.Name),
			Domain: domain,
		},
		Auth: documentSignIn(p, issuer),
		Agent: documentAgent{
			Protocols: []documentProtocol{
				{
					Type:        "poppy",
					Endpoint:    ConversationEndpoint(issuer),
					Description: EffectiveAgentDescription(strings.TrimSpace(p.AgentDescription)),
				},
			},
		},
	})
}

// BuildProtectedResource returns the oauth-protected-resource document the customer publishes on the domain.
func BuildProtectedResource(domain string, issuer string) ([]byte, error) {
	return encodeDocument(&documentProtectedResource{
		Resource:             "https://" + domain,
		AuthorizationServers: []string{issuer},
	})
}
