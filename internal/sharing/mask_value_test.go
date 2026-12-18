package sharing

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A metadata value is masked whatever Go type holds its strings: typed
// string maps and slices, nested ones, and a struct, as well as the
// generic JSON types storage loads. Numbers, booleans and nil pass.
func TestMaskValueWalksTypedValues(t *testing.T) {
	const email = "sam.rivera@acme.com"
	m := func(s string) string {
		if s == "" {
			return s
		}
		return "[masked:" + s + "]"
	}
	type card struct {
		Mail  string   `json:"mail"`
		Other []string `json:"other"`
	}
	for name, v := range map[string]any{
		"map[string]string":   map[string]string{"k": email},
		"map[string][]string": map[string][]string{"k": {email}},
		"[]map[string]string": []map[string]string{{"k": email}},
		"map[string]any":      map[string]any{"k": map[string]string{"k": email}},
		"[]any":               []any{[]string{email}},
		"struct":              card{Mail: email, Other: []string{email}},
		"pointer":             &card{Mail: email},
		"[2]string":           [2]string{email, email},
	} {
		t.Run(name, func(t *testing.T) {
			out, err := json.Marshal(maskValue(v, m))
			require.NoError(t, err)
			assert.NotContains(t, string(out), `"`+email+`"`, "an unmasked value passes: %s", out)
			assert.Contains(t, string(out), "[masked:"+email+"]")
		})
	}
	for name, v := range map[string]any{"int": 3, "float": 1.5, "bool": true, "nil": nil, "json.Number": json.Number("7")} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, v, maskValue(v, m))
		})
	}
	t.Run("a value that does not encode is dropped", func(t *testing.T) {
		assert.Nil(t, maskValue(map[string]any{"ch": make(chan int)}["ch"], m))
	})
}
