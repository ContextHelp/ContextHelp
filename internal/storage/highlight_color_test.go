package storage

import (
	"encoding/json"
	"errors"
	"testing"
)

// The colors are a closed set, exact: no case folding, no trimming.
func TestParseHighlightColor(t *testing.T) {
	for _, c := range HighlightColors {
		got, err := ParseHighlightColor(string(c))
		if err != nil || got != c {
			t.Errorf("ParseHighlightColor(%q) = %q, %v", c, got, err)
		}
	}
	for _, bad := range []string{"", "red", "Pink", " cyan", "yellow "} {
		if _, err := ParseHighlightColor(bad); !errors.Is(err, ErrInvalidHighlightColor) {
			t.Errorf("ParseHighlightColor(%q) = %v, want ErrInvalidHighlightColor", bad, err)
		}
	}
}

// A JSON body leaves the field out, sends null (clear) or a colour; any
// other value is refused naming the set.
func TestOptionalHighlightColorJSON(t *testing.T) {
	var body struct {
		C OptionalHighlightColor `json:"highlight_color,omitzero"`
	}
	for raw, want := range map[string]OptionalHighlightColor{
		`{}`:                         {},
		`{"highlight_color":null}`:   {Set: true},
		`{"highlight_color":"cyan"}`: {Set: true, Value: new(HighlightCyan)},
	} {
		body.C = OptionalHighlightColor{}
		if err := json.Unmarshal([]byte(raw), &body); err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		if body.C.Set != want.Set || !SameHighlightColor(body.C.Value, want.Value) {
			t.Errorf("%s = %+v, want %+v", raw, body.C, want)
		}
		out, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		if string(out) != raw {
			t.Errorf("round trip of %s = %s", raw, out)
		}
	}
	for _, raw := range []string{`{"highlight_color":"red"}`, `{"highlight_color":1}`, `{"highlight_color":""}`} {
		if err := json.Unmarshal([]byte(raw), &body); err == nil {
			t.Errorf("%s accepted", raw)
		}
	}
}

// The colour leaves the owner's store with the stance: never.
func TestWithoutOwnerPrivateDropsHighlightColor(t *testing.T) {
	o := KnowledgeObject{ID: "o", HighlightColor: new(HighlightPink), InboxNote: "kept"}
	got := WithoutOwnerPrivate(o)
	if got.HighlightColor != nil {
		t.Errorf("colour kept: %s", *got.HighlightColor)
	}
	if o.HighlightColor == nil {
		t.Error("the input was modified")
	}
}
