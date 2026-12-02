package storage

import (
	"bytes"
	"encoding/json"
	"fmt"
	"time"
)

// CallTimeout is a per-run model call bound. It is a time.Duration in
// Go and the database (nanoseconds), and a Go duration string such as
// "10m0s" in JSON; the nanosecond form is refused on input and null is
// unset.
type CallTimeout time.Duration

// Duration is the bound as a time.Duration.
func (c CallTimeout) Duration() time.Duration { return time.Duration(c) }

// MarshalJSON writes the Go duration string.
func (c CallTimeout) MarshalJSON() ([]byte, error) {
	return json.Marshal(time.Duration(c).String())
}

// UnmarshalJSON reads a Go duration string.
func (c *CallTimeout) UnmarshalJSON(b []byte) error {
	if string(bytes.TrimSpace(b)) == "null" {
		return nil // JSON null is unset, as an absent key
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("call timeout must be a duration string such as \"10m\": %w", err)
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("call timeout: %w", err)
	}
	*c = CallTimeout(d)
	return nil
}
