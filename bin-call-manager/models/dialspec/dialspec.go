package dialspec

// Header is one SIP header line (name and value) that goes to the provider.
type Header struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// DialSpec is what call-manager derives from a provider and a destination for an outgoing call.
// The real dial and the preview use the same function, so they can not differ.
type DialSpec struct {
	// RequestURI is the SIP URI Asterisk puts in the INVITE: sip:<prefix><target><postfix>@<host>;transport=udp.
	RequestURI string `json:"request_uri"`
	// DialString is the Asterisk dial string: pjsip/<endpoint>/<RequestURI>.
	DialString string `json:"dial_string"`

	// Headers are the tech headers of the provider that were applied, ordered by name.
	Headers []Header `json:"headers"`
	// SkippedHeaders are the names of tech headers that were refused (reserved or malformed key, CRLF in the value).
	SkippedHeaders []string `json:"skipped_headers"`

	// Codecs is the codec preference of the provider. CodecHeader is the internal header that carries it
	// from Asterisk to Kamailio; Kamailio removes it before the carrier, so it is not part of Headers.
	Codecs      string  `json:"codecs"`
	CodecHeader *Header `json:"codec_header,omitempty"`

	// TechVariables are the Asterisk channel variables of the applied tech headers (PJSIP_HEADER(add,<name>)).
	TechVariables map[string]string `json:"-"`
}
