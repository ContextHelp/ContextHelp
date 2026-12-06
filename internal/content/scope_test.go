package content

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRequestValidate(t *testing.T) {
	ok := Scope{Tagged: "ux"}
	cases := []struct {
		name string
		req  Request
		bad  string
	}{
		{"type", Request{Mode: ModeType, Type: "brief", Scope: ok}, ""},
		{"prompt", Request{Mode: ModePrompt, Instruction: "into 10 slides", Scope: ok}, ""},
		{"query alone is a scope", Request{Mode: ModePrompt, Instruction: "x", Scope: Scope{Query: "q"}}, ""},
		{"ids alone", Request{Mode: ModePrompt, Instruction: "x", Scope: Scope{IDs: []string{"a"}}}, ""},
		{"empty scope", Request{Mode: ModeType, Type: "brief"}, "empty scope"},
		{"unknown type", Request{Mode: ModeType, Type: "memo", Scope: ok}, "type must be"},
		{"empty instruction", Request{Mode: ModePrompt, Instruction: "  ", Scope: ok}, "instruction"},
		{"unknown mode", Request{Mode: "x", Scope: ok}, "mode must be"},
		{"unknown format", Request{Mode: ModeType, Type: "plan", Scope: ok, Options: Options{Format: "pdf"}}, "format must be"},
		{"collection reserved", Request{Mode: ModeType, Type: "plan", Scope: Scope{Collection: "c1"}}, "reserved"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := c.req.Validate()
			if c.bad == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.True(t, errors.Is(err, ErrInvalid))
			assert.Contains(t, err.Error(), c.bad)
		})
	}
}
