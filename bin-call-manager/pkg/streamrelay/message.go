// Package streamrelay implements the VOIP-1750 media stream wire protocol between a
// customer WebSocket connection and the Asterisk chan_websocket external media channel.
// It is shared by bin-call-manager (push, Flow action media_stream_start) and
// bin-api-manager (pull, GET /calls/{id}/media_stream and /conferences/{id}/media_stream).
//
// It is not placed in bin-common-handler because it has only two consumers today
// (the admission rule requires 3+, see bin-common-handler/CLAUDE.md).
package streamrelay

import (
	"encoding/json"
	"fmt"

	"monorepo/bin-call-manager/models/externalmedia"
)

// MediaMode selects how voice is carried on the customer side of the stream.
type MediaMode string

// list of media modes
const (
	// MediaModeJSON: voice is a JSON "media" text message (base64 payload). Default.
	MediaModeJSON MediaMode = "json"
	// MediaModeBinary: voice is a raw binary frame (linear PCM). Control is JSON text.
	MediaModeBinary MediaMode = "binary"
)

// IsValid returns true for a known, non-empty media mode.
func (m MediaMode) IsValid() bool {
	switch m {
	case MediaModeJSON, MediaModeBinary:
		return true
	default:
		return false
	}
}

// Direction is the listen/speak direction of one leg of a call-type stream.
type Direction string

// list of directions
const (
	DirectionNone Direction = "none"
	DirectionIn   Direction = "in"
	DirectionOut  Direction = "out"
	DirectionBoth Direction = "both"
)

// IsValid returns true for a known direction value.
func (d Direction) IsValid() bool {
	switch d {
	case DirectionNone, DirectionIn, DirectionOut, DirectionBoth:
		return true
	default:
		return false
	}
}

// ExternalMediaDirection converts the wire direction to the external media direction.
// The two types spell "none" differently (the wire uses "none", the external media model
// uses the empty string), so a plain type conversion would make "none" an unknown value
// that the external media start logic does not treat as "no direction".
func (d Direction) ExternalMediaDirection() externalmedia.Direction {
	switch d {
	case DirectionNone:
		return externalmedia.DirectionNone
	case DirectionIn:
		return externalmedia.DirectionIn
	case DirectionOut:
		return externalmedia.DirectionOut
	case DirectionBoth:
		return externalmedia.DirectionBoth
	default:
		return externalmedia.Direction(d)
	}
}

// ReferenceType is the kind of resource a stream is attached to.
type ReferenceType string

// list of reference types
const (
	ReferenceTypeCall       ReferenceType = "call"
	ReferenceTypeConference ReferenceType = "conference"
)

// StopReason is sent to the customer on the final "stop" message.
type StopReason string

// list of stop reasons
const (
	StopReasonEnded StopReason = "ended" // the media channel ended (call end, external_media_stop, conference end)
	StopReasonError StopReason = "error" // a relay error or a queue overflow
)

// Event is the "event" discriminator of every customer-facing JSON control message.
type Event string

// list of events
const (
	EventStart Event = "start"
	EventMedia Event = "media"
	EventClear Event = "clear"
	EventMark  Event = "mark"
	EventStop  Event = "stop"
)

// Format describes the fixed audio format of the stream. It never changes: linear PCM,
// 16-bit little endian, 8 kHz, mono. It is included in the "start" message so a customer
// does not have to hardcode it.
type Format struct {
	Encoding   string `json:"encoding"`
	SampleRate int    `json:"sample_rate"`
	Channels   int    `json:"channels"`
}

// DefaultFormat is the only format this protocol produces/accepts.
var DefaultFormat = Format{Encoding: "slin", SampleRate: 8000, Channels: 1}

// DirectionPair carries the listen/speak direction of a call-type stream in the "start" message.
type DirectionPair struct {
	Listen Direction `json:"listen"`
	Speak  Direction `json:"speak"`
}

// StartMessage is sent VoIPBin -> customer exactly once, right after both connections are up.
type StartMessage struct {
	Event         Event         `json:"event"`
	StreamID      string        `json:"stream_id"`
	ReferenceType ReferenceType `json:"reference_type"`
	ReferenceID   string        `json:"reference_id"`
	MediaMode     MediaMode     `json:"media_mode"`
	Format        Format        `json:"format"`
	Direction     DirectionPair `json:"direction"`
	Custom        string        `json:"custom,omitempty"`
}

// MediaMessage carries base64 audio in MediaModeJSON, both directions.
type MediaMessage struct {
	Event   Event  `json:"event"`
	Payload string `json:"payload"`
}

// ClearMessage is sent customer -> VoIPBin: discard audio sent and not yet played.
type ClearMessage struct {
	Event Event `json:"event"`
}

// MarkMessage is exchanged both ways: customer -> VoIPBin to request a mark, and
// VoIPBin -> customer to answer it with the same name once the audio sent before
// it has been handed to the telephony core.
type MarkMessage struct {
	Event Event  `json:"event"`
	Name  string `json:"name"`
}

// StopMessage is sent VoIPBin -> customer exactly once, last, right before the connection closes.
type StopMessage struct {
	Event  Event      `json:"event"`
	Reason StopReason `json:"reason"`
}

// rawEvent is used only to read the "event" discriminator of an inbound customer message
// before deciding which concrete type to unmarshal into.
type rawEvent struct {
	Event Event `json:"event"`
}

// ParseCustomerEvent returns the Event discriminator of a customer JSON text message,
// or an error if the message is not valid JSON or has no "event" field.
func ParseCustomerEvent(data []byte) (Event, error) {
	var re rawEvent
	if err := json.Unmarshal(data, &re); err != nil {
		return "", fmt.Errorf("could not parse customer message. err: %w", err)
	}
	if re.Event == "" {
		return "", fmt.Errorf("the customer message has no event field")
	}
	return re.Event, nil
}

// markNameMaxLength is the longest allowed customer-provided mark name.
const markNameMaxLength = 64

// customMaxLength is the longest allowed push "custom" value.
const customMaxLength = 256

// ValidateCustom checks the push action's "custom" option length (section 3.4).
func ValidateCustom(custom string) error {
	if len(custom) > customMaxLength {
		return fmt.Errorf("the custom value is longer than %d bytes", customMaxLength)
	}
	return nil
}

// mustMarshal marshals a control message. The concrete types in this file always marshal
// successfully, so a marshal error here would be a programming error; logging and
// continuing with no payload is safer than panicking a relay goroutine.
func mustMarshal(v interface{}) []byte {
	data, err := json.Marshal(v)
	if err != nil {
		return []byte(`{}`)
	}
	return data
}

// unmarshal is a small wrapper kept local to this package so relay.go does not import
// encoding/json directly for every call site.
func unmarshal(data []byte, v interface{}) error {
	return json.Unmarshal(data, v)
}

// isValidMarkName reports whether name matches [A-Za-z0-9_.:-]{1,64}.
func isValidMarkName(name string) bool {
	if len(name) == 0 || len(name) > markNameMaxLength {
		return false
	}
	for _, c := range name {
		switch {
		case c >= 'A' && c <= 'Z':
		case c >= 'a' && c <= 'z':
		case c >= '0' && c <= '9':
		case c == '_' || c == '.' || c == ':' || c == '-':
		default:
			return false
		}
	}
	return true
}
