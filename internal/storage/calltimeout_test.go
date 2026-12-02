package storage

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// A job's timeout is a duration string in JSON, never nanoseconds, and
// unset is absent.
func TestJobUserLLMTimeoutJSON(t *testing.T) {
	b, err := json.Marshal(Job{ID: "j", UserLLMTimeout: CallTimeout(10 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"user_llm_timeout":"10m0s"`) {
		t.Errorf("job JSON %s lacks the duration string", b)
	}
	var back Job
	if err := json.Unmarshal(b, &back); err != nil || back.UserLLMTimeout.Duration() != 10*time.Minute {
		t.Errorf("round trip: %v, %v", back.UserLLMTimeout, err)
	}
	b, _ = json.Marshal(Job{ID: "j"})
	if strings.Contains(string(b), "user_llm_timeout") {
		t.Errorf("unset timeout must be absent: %s", b)
	}
	if err := json.Unmarshal([]byte(`{"user_llm_timeout":600000000000}`), &back); err == nil {
		t.Error("the nanosecond form must be refused")
	}
}

// JSON null is unset, not an error, and keeps the value of a reused struct
// as an absent key does.
func TestCallTimeoutNullIsUnset(t *testing.T) {
	var j Job
	if err := json.Unmarshal([]byte(`{"id":"j","user_llm_timeout":null}`), &j); err != nil {
		t.Fatalf("null must decode: %v", err)
	}
	if j.UserLLMTimeout != 0 {
		t.Errorf("null decoded to %s, want unset", j.UserLLMTimeout.Duration())
	}
}
