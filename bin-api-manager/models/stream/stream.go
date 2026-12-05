package stream

import (
	"github.com/gofrs/uuid"
)

// Stream is the result of streamhandler.Start: the identifiers of one pull media stream
// (VOIP-1750). The caller only needs these for logging; the stream itself runs and is torn
// down entirely inside Start.
type Stream struct {
	ID              uuid.UUID
	ExternalMediaID uuid.UUID
}
