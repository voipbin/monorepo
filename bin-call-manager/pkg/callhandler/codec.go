package callhandler

import (
	"strings"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/common"
	"monorepo/bin-call-manager/models/dialspec"
	outboundconfig "monorepo/bin-call-manager/models/outboundconfig"
)

// embedCodecs copies the codec preference from an OutboundConfig into call
// metadata if the call does not already carry a per-call codecs override.
// Returns the (possibly newly allocated) metadata map.
func embedCodecs(metadata map[string]any, config *outboundconfig.OutboundConfig) map[string]any {
	if config == nil || config.Codecs == "" {
		return metadata
	}
	if metadata == nil {
		metadata = map[string]any{}
	}
	if _, alreadySet := metadata[call.MetadataKeyCodecs]; alreadySet {
		return metadata // per-call override wins
	}
	metadata[call.MetadataKeyCodecs] = config.Codecs
	return metadata
}

// setChannelVariableCodecs adds the VBOUT-CODECS SIP header to outgoing channel
// variables if a codec preference is present in call metadata.
// CRLF characters in the value are rejected silently (header-injection defence).
func setChannelVariableCodecs(variables map[string]string, metadata map[string]any) {
	codecs, ok := metadata[call.MetadataKeyCodecs].(string)
	if !ok || codecs == "" {
		return
	}
	if strings.ContainsAny(codecs, "\r\n") {
		return
	}
	variables["PJSIP_HEADER(add,"+common.SIPHeaderCodecs+")"] = codecs
}

// setProviderCodecs writes the VBOUT-CODECS channel variable for PSTN dial
// attempts. Separate from setChannelVariableCodecs (which reads call metadata
// for SIP paths) to scope provider codecs to a single dial attempt.
// Provider codecs win on map-key collision — they represent the authoritative
// carrier trunk constraint.
func setProviderCodecs(variables map[string]string, codecs string) {
	h := providerCodecHeader(codecs)
	if h == nil {
		return
	}
	variables["PJSIP_HEADER(add,"+h.Name+")"] = h.Value
}

// providerCodecHeader returns the internal codec header of a provider. It is nil when the codecs are empty or hold
// CR or LF (header injection defence). The real dial and the dial preview both take the header from here.
func providerCodecHeader(codecs string) *dialspec.Header {
	if codecs == "" || strings.ContainsAny(codecs, "\r\n") {
		return nil
	}
	return &dialspec.Header{Name: common.SIPHeaderCodecs, Value: codecs}
}

// setSpecCodecs writes the codec header of a dial spec as the channel variable of the dial.
func setSpecCodecs(variables map[string]string, spec *dialspec.DialSpec) {
	if spec == nil || spec.CodecHeader == nil {
		return
	}
	variables["PJSIP_HEADER(add,"+spec.CodecHeader.Name+")"] = spec.CodecHeader.Value
}
