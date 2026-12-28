// Package connectwait defines what a connect action waits for.
package connectwait

import "github.com/gofrs/uuid"

// Wait is the record of a caller that waits for the legs of one connect action. Every connect has its own temporary
// flow, so the flow id identifies it.
type Wait struct {
	CustomerID     uuid.UUID // of the temporary flow and so of its legs
	FlowID         uuid.UUID
	MasterCallID   uuid.UUID
	MasterActionID uuid.UUID // action of the caller before it reached the confbridge of the connect
	ConfbridgeID   uuid.UUID
	CallIDs        []uuid.UUID // direct legs
	GroupcallIDs   []uuid.UUID // top level groupcalls
}
