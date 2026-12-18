package storage

import (
	"encoding/json"
	"fmt"
)

// JobAmendment is what in-window resubmits added to a pending or
// running job's capture: each note appended in order, and the hints to
// add. The worker applies it to the result object on completion.
type JobAmendment struct {
	Notes []string `json:"notes,omitempty"`
	Hints []string `json:"hints,omitempty"`
}

// IsZero reports an amendment that adds nothing.
func (a JobAmendment) IsZero() bool { return len(a.Notes) == 0 && len(a.Hints) == 0 }

// EncodeJobAmendment is the jobs.amendment column value of a: "" for an
// amendment that adds nothing, else its JSON.
func EncodeJobAmendment(a JobAmendment) (string, error) {
	if a.IsZero() {
		return "", nil
	}
	b, err := json.Marshal(a)
	if err != nil {
		return "", fmt.Errorf("encode job amendment: %w", err)
	}
	return string(b), nil
}

// DecodeJobAmendment reads a jobs.amendment column value; "" is none.
func DecodeJobAmendment(raw string) (JobAmendment, error) {
	var a JobAmendment
	if raw == "" {
		return a, nil
	}
	if err := json.Unmarshal([]byte(raw), &a); err != nil {
		return JobAmendment{}, fmt.Errorf("decode job amendment: %w", err)
	}
	return a, nil
}
