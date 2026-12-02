package rtpstat

// Stats are the packet counters of the live media legs of a call, read from RTPEngine.
// The counters are cumulative since the start of the media.
type Stats struct {
	// Available is false when RTPEngine gave no usable counters (no rtpengine address, no statistics).
	Available bool `json:"available"`

	// InboundPackets is the number of RTP packets RTPEngine received from the provider.
	InboundPackets int64 `json:"inbound_packets"`
	// OutboundPackets is the number of RTP packets RTPEngine received from Asterisk, to send to the provider.
	OutboundPackets int64 `json:"outbound_packets"`

	// Codec is the codec of the provider side stream, empty when RTPEngine did not tell.
	Codec string `json:"codec,omitempty"`
}
