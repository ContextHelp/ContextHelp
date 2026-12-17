package storage

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"slices"
)

// MetadataElements is the object metadata key holding an element
// capture's parts in order (ElementRefs): where on the page each part of
// the content came from. The content itself is not repeated there.
const MetadataElements = "elements"

// ElementRef is one part of an element capture without its content: the
// CSS selector that names the element and, when the client sent one,
// the nearest heading above it.
type ElementRef struct {
	Selector string `json:"selector"`
	Heading  string `json:"heading,omitempty"`
}

// ElementRefs are an element capture's parts, in the capture's order.
// Nil is none.
type ElementRefs []ElementRef

// Value stores the refs as JSON text, "" for none.
func (e ElementRefs) Value() (driver.Value, error) {
	if len(e) == 0 {
		return "", nil
	}
	b, err := json.Marshal([]ElementRef(e))
	if err != nil {
		return nil, fmt.Errorf("elements: %w", err)
	}
	return string(b), nil
}

// Scan reads what Value stored; NULL or "" is none (nil).
func (e *ElementRefs) Scan(src any) error {
	var raw []byte
	switch v := src.(type) {
	case nil:
		*e = nil
		return nil
	case string:
		raw = []byte(v)
	case []byte:
		raw = v
	default:
		return fmt.Errorf("elements: cannot scan %T", src)
	}
	if len(raw) == 0 {
		*e = nil
		return nil
	}
	var out []ElementRef
	if err := json.Unmarshal(raw, &out); err != nil {
		return fmt.Errorf("elements: %w", err)
	}
	*e = out
	return nil
}

// SetOn writes the refs to (*m)[MetadataElements], replacing what was
// there, making the map when nil, and reports whether that changed it.
func (e ElementRefs) SetOn(m *map[string]any) bool {
	if cur, ok := ElementsOf(*m); ok && slices.Equal(cur, e) {
		return false
	}
	if *m == nil {
		*m = map[string]any{}
	}
	items := make([]any, len(e))
	for i, r := range e {
		item := map[string]any{"selector": r.Selector}
		if r.Heading != "" {
			item["heading"] = r.Heading
		}
		items[i] = item
	}
	(*m)[MetadataElements] = items
	return true
}

// ElementsOf reads the refs from object metadata m; false when m holds
// none.
func ElementsOf(m map[string]any) (ElementRefs, bool) {
	var items []map[string]any
	switch raw := m[MetadataElements].(type) {
	case []any:
		for _, it := range raw {
			if mm, ok := it.(map[string]any); ok {
				items = append(items, mm)
			}
		}
	case []map[string]any:
		items = raw
	}
	if len(items) == 0 {
		return nil, false
	}
	out := make(ElementRefs, 0, len(items))
	for _, it := range items {
		sel, _ := it["selector"].(string)
		head, _ := it["heading"].(string)
		out = append(out, ElementRef{Selector: sel, Heading: head})
	}
	return out, true
}
