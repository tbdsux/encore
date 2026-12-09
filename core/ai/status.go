package ai

// Worker states reported by Status (openapi.yaml#/components/schemas/SystemInfo aiWorker.state).
const (
	StateOff      = "off"
	StateChecking = "checking"
	StateReady    = "ready"
	StateBroken   = "broken"
)

// Status is the AI worker's health, as GET /api/v1/system/info reports it.
type Status struct {
	State         string `json:"state"`
	Device        string `json:"device,omitempty"`
	Error         string `json:"error,omitempty"`
	ModelsMissing bool   `json:"modelsMissing,omitempty"`
}

// Status reports the worker's health, as Run's checks found it; a nil Runner is off. It is safe
// for concurrent use.
func (r *Runner) Status() Status {
	if r == nil {
		return Status{State: StateOff}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.status
}
