package request

import (
	"github.com/gofrs/uuid"

	"monorepo/bin-ai-manager/models/providerhelper"
)

// V1DataProviderHelperInterpretPost is the body of POST /v1/provider_helper/interpret.
type V1DataProviderHelperInterpretPost struct {
	CustomerID uuid.UUID               `json:"customer_id"`
	Provider   providerhelper.Settings `json:"provider"`
	Steps      []providerhelper.Step   `json:"steps"`
}
