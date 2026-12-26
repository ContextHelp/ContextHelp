package sharing

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/ideacrafterslabs/ctxt/internal/pii"
)

// A masked preview is cut where no value is split.
func TestSafeCut(t *testing.T) {
	const mail, phone, ip = "sam.lee@acme.example", "+1 415 555 0134", "203.0.113.7"
	for name, tc := range map[string]struct{ before, value, after string }{
		"email":            {"note about ", mail, " and more"},
		"phone with space": {"note call ", phone, " and more"},
		"ip":               {"note host ", ip, " and more"},
		"no spaces":        {`{"mail":"`, mail, `","n":1}`},
		"wide runes":       {"連絡先は", mail, "です"},
	} {
		t.Run(name, func(t *testing.T) {
			window := tc.before + tc.value + tc.after
			for limit := len(tc.before) + 1; limit < len(tc.before)+len(tc.value); limit++ {
				got := window[:safeCut(window, limit)]
				masked, _ := pii.Mask(got, pii.Categories, false)
				assert.LessOrEqual(t, len(got), limit)
				for i := 4; i <= len(tc.value); i++ {
					assert.NotContains(t, masked, tc.value[:i], "limit %d", limit)
				}
			}
		})
	}
	// A value the window holds only the start of is one unbroken token:
	// none of it is kept.
	long := "see " + strings.Repeat("a", 200)
	assert.Equal(t, "see ", long[:safeCut(long, 100)])
	assert.Zero(t, safeCut(strings.Repeat("a", 200), 100))
}
