package providerhelper

// URIs of the ai-manager listen handler.
const (
	URIStatus    = "/v1/provider_helper/status"
	URIInterpret = "/v1/provider_helper/interpret"
)

// Error reasons (VoipbinError reasons).
const (
	ReasonUnavailable     = "PROVIDER_HELPER_UNAVAILABLE"    // a temporary failure: the key could not be read, the counter failed
	ReasonNotConfigured   = "PROVIDER_HELPER_NOT_CONFIGURED" // the platform has no key for the helper
	ReasonBusy            = "PROVIDER_HELPER_BUSY"
	ReasonDailyLimit      = "PROVIDER_HELPER_DAILY_LIMIT"
	ReasonTimeout         = "PROVIDER_HELPER_TIMEOUT"
	ReasonResponseInvalid = "PROVIDER_HELPER_RESPONSE_INVALID"
	ReasonInvalidArgument = "PROVIDER_HELPER_INVALID_ARGUMENT"
)

// Basis values of a suggestion.
const (
	BasisRule      = "rule"      // the suggestion follows a hint code that is in the report
	BasisInference = "inference" // the model's own estimate
)

// Suggestable fields of a provider.
const (
	FieldHostname    = "hostname"
	FieldTechPrefix  = "tech_prefix"
	FieldTechPostfix = "tech_postfix"
	FieldCodecs      = "codecs"
	FieldTechHeaders = "tech_headers"
)

// Settings is the provider configuration as the helper sees it. Prefix and postfix are shapes (digits become 9,
// letters a, other characters stay), header values are never sent.
type Settings struct {
	Hostname         string   `json:"hostname"`
	TechPrefixShape  string   `json:"tech_prefix_shape"`
	TechPostfixShape string   `json:"tech_postfix_shape"`
	Codecs           string   `json:"codecs"`
	TechHeaderNames  []string `json:"tech_header_names"`
}

// Step is a report step reduced to allowlisted fields.
type Step struct {
	ID       string         `json:"id"`
	Scenario string         `json:"scenario"`
	Status   string         `json:"status"`
	Summary  string         `json:"summary"`
	HintCode string         `json:"hint_code,omitempty"`
	Evidence map[string]any `json:"evidence,omitempty"`
}

// InterpretRequest is the body of the interpret call.
type InterpretRequest struct {
	Provider Settings `json:"provider"`
	Steps    []Step   `json:"steps"`
}

// Suggestion is one advice. CurrentValue is filled by api-manager from the real provider, never by the model.
type Suggestion struct {
	Field          string `json:"field"`
	CurrentValue   string `json:"current_value"`
	SuggestedValue string `json:"suggested_value"`
	Reason         string `json:"reason"`
	Basis          string `json:"basis"`
}

// InterpretResponse is the answer of the helper. Message is plain English text, not markdown.
type InterpretResponse struct {
	Available   bool         `json:"available"`
	Message     string       `json:"message"`
	Suggestions []Suggestion `json:"suggestions"`
}

// StatusResponse tells whether the helper can be used (the key is configured).
type StatusResponse struct {
	Available bool `json:"available"`
}
