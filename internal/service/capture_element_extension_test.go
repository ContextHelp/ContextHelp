package service

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The browser extension's element capture body, every field it can send
// set (extensions/browser/src/api/contract/capture-element.json; the
// extension's tests build the same body from a staged capture), is taken
// by the route's strict decoder and passes Validate.
func TestCaptureElement_ExtensionBody(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "extensions", "browser", "src", "api", "contract", "capture-element.json"))
	require.NoError(t, err)
	w, err := DecodeCaptureElementWire(data)
	require.NoError(t, err)
	require.NoError(t, w.Validate())
	assert.Equal(t, []CaptureElement{{Selector: "main > table:nth-of-type(1)", Content: "| a | b |\n|---|---|\n| 1 | 2 |"}}, w.Elements)
	assert.Equal(t, "https://example.com/report", w.URL)
	assert.Equal(t, "obj-1", w.AttachTo)
	assert.Equal(t, "lean-agree", w.Stance)
}
