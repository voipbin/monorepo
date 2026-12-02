package request

import "github.com/gofrs/uuid"

// V1DataDialPreviewsPost is the body of POST /v1/dial-previews.
type V1DataDialPreviewsPost struct {
	ProviderID  uuid.UUID `json:"provider_id"`
	Destination string    `json:"destination"` // the target of the destination address (E.164)
}
