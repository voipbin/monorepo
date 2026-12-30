package activeflow

// ServiceExitResult is the result of the activeflow service exit request.
type ServiceExitResult struct {
	Exited bool `json:"exited"` // true when the activeflow has left the service's stack
}
