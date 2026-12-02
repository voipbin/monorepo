package request

import (
	"github.com/gofrs/uuid"

	"monorepo/bin-route-manager/models/diagnosis"
)

// V1DataProvidersIDDiagnosesPost is the body of POST /v1/providers/<id>/diagnoses.
type V1DataProvidersIDDiagnosesPost struct {
	CustomerID      uuid.UUID            `json:"customer_id"`
	Scenarios       []diagnosis.Scenario `json:"scenarios"`
	Destination     string               `json:"destination"`
	Source          string               `json:"source"`
	InboundNumberID uuid.UUID            `json:"inbound_number_id"`
	ObserveInbound  bool                 `json:"observe_inbound"`
}
