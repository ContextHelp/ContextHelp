package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
)

var updateDedupFixture = flag.Bool("update-dedup-fixture", false, "rewrite testdata/dedup-key-v1.json keys from the Go implementation")

const dedupFixturePath = "testdata/dedup-key-v1.json"

// dedupFixture is the canonical cross-implementation fixture: each case
// is a request body of one kind and the key it must give (empty: no key).
// Relations are written by hand and checked against the keys, so a key
// rewritten by -update-dedup-fixture still has to keep them.
type dedupFixture struct {
	Version     int               `json:"version"`
	Description string            `json:"description"`
	Cases       []dedupCase       `json:"cases"`
	Same        [][]string        `json:"same"`
	Different   [][]string        `json:"different"`
	Notes       map[string]string `json:"notes,omitempty"`
}

type dedupCase struct {
	Name   string          `json:"name"`
	Kind   string          `json:"kind"`
	Body   json.RawMessage `json:"body"`
	Key    string          `json:"key"`
	GoOnly bool            `json:"go_only,omitempty"`
}

// keyOfCase decodes c's body as its kind's wire type and keys it.
func keyOfCase(t *testing.T, c dedupCase) string {
	t.Helper()
	key, ok, err := dedupKeyOfBody(c.Kind, c.Body)
	if err != nil {
		t.Fatalf("%s: %v", c.Name, err)
	}
	if !ok {
		return ""
	}
	return key
}

func loadDedupFixture(t *testing.T) dedupFixture {
	t.Helper()
	raw, err := os.ReadFile(dedupFixturePath)
	if err != nil {
		t.Fatal(err)
	}
	var f dedupFixture
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

// TestDedupKeyV1Fixture: every fixture case keys as recorded, and every
// hand-written same/different relation holds.
func TestDedupKeyV1Fixture(t *testing.T) {
	f := loadDedupFixture(t)
	if *updateDedupFixture {
		for i := range f.Cases {
			f.Cases[i].Key = keyOfCase(t, f.Cases[i])
		}
		out, err := json.MarshalIndent(f, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dedupFixturePath, append(out, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	keys := map[string]string{}
	for _, c := range f.Cases {
		if _, dup := keys[c.Name]; dup {
			t.Fatalf("case %q twice", c.Name)
		}
		got := keyOfCase(t, c)
		keys[c.Name] = got
		if got != c.Key {
			t.Errorf("%s: key %q, fixture %q", c.Name, got, c.Key)
		}
	}
	lookup := func(name string) string {
		k, ok := keys[name]
		if !ok {
			t.Fatalf("relation names unknown case %q", name)
		}
		return k
	}
	for _, group := range f.Same {
		first := lookup(group[0])
		for _, n := range group[1:] {
			if lookup(n) != first {
				t.Errorf("%s and %s should key the same", group[0], n)
			}
		}
	}
	for _, group := range f.Different {
		seen := map[string]string{}
		for _, n := range group {
			k := lookup(n)
			if k == "" {
				t.Errorf("%s: no key, cannot differ", n)
				continue
			}
			if other, dup := seen[k]; dup {
				t.Errorf("%s and %s should key differently", other, n)
			}
			seen[k] = n
		}
	}
	if len(f.Cases) < 40 {
		t.Errorf("fixture holds %d cases, want at least 40", len(f.Cases))
	}
}

// TestDedupKeyV1Encoding pins the byte encoding on one case worked by
// hand: the length-prefixed parts, hashed with SHA-256.
func TestDedupKeyV1Encoding(t *testing.T) {
	body := `{"url":"HTTPS://Example.COM/a#frag","title":"ignored","content":"  Hello\tWorld  "}`
	got, ok, err := dedupKeyOfBody("page", []byte(body))
	if err != nil || !ok {
		t.Fatalf("key: %v %v", ok, err)
	}
	parts := "v=1:1" + "kind=4:page" + "profile=0:" + "note=0:" + "hints=0:" + "mentions=0:" +
		"stance=0:" + "source_key=0:" + "attach_to=0:" + "pipeline=0:" + "auth=0" + "expires_at=0:" +
		"expiry_scope=0:" + "encrypt=0" + "encrypt_scope=0:" +
		"url=21:https://example.com/a" + "content=11:hello world"
	sum := sha256.Sum256([]byte(parts))
	if want := hex.EncodeToString(sum[:]); got != want {
		t.Fatalf("key %s, hand-encoded %s", got, want)
	}
}

// TestDedupKeyV1ElementEncoding pins an element capture's encoding on
// two elements worked by hand: the element count, then each element's
// selector, normalised content and heading, in order.
func TestDedupKeyV1ElementEncoding(t *testing.T) {
	body := `{"url":"https://example.com/a","elements":[` +
		`{"selector":"#main","content":"Hello  World","heading":"Intro"},` +
		`{"selector":"#side","content":"More"}]}`
	got, ok, err := dedupKeyOfBody("element", []byte(body))
	if err != nil || !ok {
		t.Fatalf("key: %v %v", ok, err)
	}
	parts := "v=1:1" + "kind=7:element" + "profile=0:" + "note=0:" + "hints=0:" + "mentions=0:" +
		"stance=0:" + "source_key=0:" + "attach_to=0:" + "pipeline=0:" + "auth=0" + "expires_at=0:" +
		"expiry_scope=0:" + "encrypt=0" + "encrypt_scope=0:" +
		"url=21:https://example.com/a" + "elements=2:" +
		"selector=5:#main" + "content=11:hello world" + "heading=5:Intro" +
		"selector=5:#side" + "content=4:more" + "heading=0:"
	sum := sha256.Sum256([]byte(parts))
	if want := hex.EncodeToString(sum[:]); got != want {
		t.Fatalf("key %s, hand-encoded %s", got, want)
	}
}

// dedupWireTypes are the five request bodies D1 keys.
var dedupWireTypes = map[string]reflect.Type{
	"CapturePageWire":      reflect.TypeOf(CapturePageWire{}),
	"CaptureSelectionWire": reflect.TypeOf(CaptureSelectionWire{}),
	"CaptureElementWire":   reflect.TypeOf(CaptureElementWire{}),
	"CaptureItemWire":      reflect.TypeOf(CaptureItemWire{}),
	"AnalyzeRequest":       reflect.TypeOf(AnalyzeRequest{}),
}

// jsonFieldPaths walks t's JSON fields: embedded structs promote theirs,
// ItemFields, ItemList and QuoteAnchor are walked into ("list.url"),
// json:"-" is skipped.
func jsonFieldPaths(t reflect.Type, prefix string) []string {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	var out []string
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		name, _, _ := strings.Cut(tag, ",")
		if name == "-" {
			continue
		}
		if f.Anonymous && name == "" {
			out = append(out, jsonFieldPaths(f.Type, prefix)...)
			continue
		}
		if !f.IsExported() {
			continue
		}
		if name == "" {
			name = f.Name
		}
		ft := f.Type
		if ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		switch ft.Name() {
		case "ItemFields", "ItemList", "QuoteAnchor":
			out = append(out, jsonFieldPaths(ft, prefix+name+".")...)
			continue
		}
		// A list of elements is keyed element by element: each field
		// of an element is listed as name[].field.
		if ft.Kind() == reflect.Slice && ft.Elem().Name() == "CaptureElement" {
			out = append(out, jsonFieldPaths(ft.Elem(), prefix+name+"[].")...)
			continue
		}
		out = append(out, prefix+name)
	}
	return out
}

// TestDedupKeyV1CoversEveryWireField: every JSON field of the five wire
// types is in exactly one of the three lists (a key part, left out with
// a reason, or turns D1 off), so a new body field cannot silently drop
// out of the key.
func TestDedupKeyV1CoversEveryWireField(t *testing.T) {
	for name, typ := range dedupWireTypes {
		lists, ok := dedupFieldLists[name]
		if !ok {
			t.Errorf("%s: no field lists", name)
			continue
		}
		in := map[string][]string{}
		for _, f := range lists.Keyed {
			in[f] = append(in[f], "keyed")
		}
		for f, why := range lists.LeftOut {
			if why == "" {
				t.Errorf("%s.%s: left out without a reason", name, f)
			}
			in[f] = append(in[f], "left out")
		}
		for f, why := range lists.Off {
			if why == "" {
				t.Errorf("%s.%s: turns D1 off without a reason", name, f)
			}
			in[f] = append(in[f], "off")
		}
		fields := jsonFieldPaths(typ, "")
		have := map[string]bool{}
		for _, f := range fields {
			have[f] = true
			switch n := len(in[f]); {
			case n == 0:
				t.Errorf("%s.%s is in no dedup list", name, f)
			case n > 1:
				t.Errorf("%s.%s is in %d dedup lists: %v", name, f, n, in[f])
			}
		}
		var stale []string
		for f := range in {
			if !have[f] {
				stale = append(stale, f)
			}
		}
		sort.Strings(stale)
		for _, f := range stale {
			t.Errorf("%s: list names %q, which is not a field", name, f)
		}
	}
}

// dedupBases are a full body of each wire type, every field set, and the
// kind it is keyed under.
var dedupBases = map[string]struct {
	kind string
	body map[string]any
}{
	"CapturePageWire": {"page", map[string]any{
		"url": "https://example.com/p", "title": "T", "content": "body text",
	}},
	"CaptureSelectionWire": {"selection", map[string]any{
		"url": "https://example.com/p", "title": "T", "selection": "quoted text",
		"anchor": map[string]any{"exact": "quoted text", "prefix": "a", "suffix": "b"},
	}},
	"CaptureElementWire": {"element", map[string]any{
		"url": "https://example.com/p", "title": "T",
		"elements": []map[string]any{{"selector": "#main", "content": "element text", "heading": "Intro"}},
	}},
	"CaptureItemWire": {"item", map[string]any{
		"content": "item text", "source": "https://example.com/i/1",
		"fields": map[string]any{"title": "t", "link": "https://example.com/i/1", "authors": "a", "date": "d", "summary": "s"},
		"list":   map[string]any{"url": "https://example.com/list", "query": "q", "pages": []string{"1", "2"}},
	}},
	"AnalyzeRequest": {"analyze", map[string]any{
		"content": "analyze text", "type": "text", "source": "https://example.com/a", "known_hash": "h",
		"llm_timeout": "1m", "ambient_source": "a", "fingerprint": "f", "session_id": "s", "no_fanout": false,
		"source_title": "T",
	}},
}

// commonBody is the shared submission and keeping fields, every one set.
var commonBody = map[string]any{
	"profile": "p", "note": "n", "hints": []string{"h"}, "mentions": []string{"@a.b"}, "stance": "agree",
	"source_key": "sk", "pipeline": "text.short", "auth_state": "state-a", "expires_at": "2027-01-02T03:04:05Z",
	"expiry_scope": "pii", "encrypt": true, "encrypt_scope": "all",
	"idempotency_key": "idem", "no_replay": true, "sitting_id": "sit", "attach_to": "obj-1",
	"suggestions_feedback": []map[string]any{{"kind": "tag", "value": "x", "accepted": true}},
}

// changed returns a different value of the same JSON shape as v.
func changed(v any) any {
	switch x := v.(type) {
	case string:
		if x == "2027-01-02T03:04:05Z" {
			return "2027-01-02T03:14:05Z" // the next dedup window
		}
		if strings.HasPrefix(x, "https://") {
			return x + "/other"
		}
		return x + "-changed"
	case bool:
		return !x
	case []string:
		return append(append([]string{}, x...), "extra")
	case []map[string]any:
		return []map[string]any{{"kind": "tag", "value": "y", "accepted": false}}
	case map[string]any:
		return map[string]any{"k": 2.5}
	}
	panic(fmt.Sprintf("no change for %T", v))
}

func bodyFor(t *testing.T, wire string) map[string]any {
	t.Helper()
	b := map[string]any{}
	for k, v := range commonBody {
		if wire == "AnalyzeRequest" && (k == "attach_to" || k == "sitting_id" || k == "suggestions_feedback") {
			continue
		}
		b[k] = v
	}
	for k, v := range dedupBases[wire].body {
		b[k] = v
	}
	return b
}

// setPath sets path in b, copying what it changes; a "name[]" step is
// the first element of a list of objects.
func setPath(b map[string]any, path string, v any) {
	head, rest, nested := strings.Cut(path, ".")
	if !nested {
		b[head] = v
		return
	}
	if list, ok := strings.CutSuffix(head, "[]"); ok {
		elems, _ := b[list].([]map[string]any)
		cp := append([]map[string]any{}, elems...)
		first := map[string]any{}
		for k, x := range cp[0] {
			first[k] = x
		}
		setPath(first, rest, v)
		cp[0] = first
		b[list] = cp
		return
	}
	inner, _ := b[head].(map[string]any)
	cp := map[string]any{}
	for k, x := range inner {
		cp[k] = x
	}
	setPath(cp, rest, v)
	b[head] = cp
}

func getPath(b map[string]any, path string) (any, bool) {
	head, rest, nested := strings.Cut(path, ".")
	if list, ok := strings.CutSuffix(head, "[]"); ok && nested {
		elems, _ := b[list].([]map[string]any)
		if len(elems) == 0 {
			return nil, false
		}
		return getPath(elems[0], rest)
	}
	v, ok := b[head]
	if !nested || !ok {
		return v, ok
	}
	inner, _ := v.(map[string]any)
	return getPath(inner, rest)
}

func keyMap(t *testing.T, kind string, b map[string]any) (string, bool) {
	t.Helper()
	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	k, ok, err := dedupKeyOfBody(kind, raw)
	if err != nil {
		t.Fatalf("key: %v", err)
	}
	return k, ok
}

// TestDedupKeyV1ListsMatchTheKey: changing a keyed field changes the
// key, changing a left-out field keeps it, and setting an off field
// gives no key: the lists say what the encoder does.
func TestDedupKeyV1ListsMatchTheKey(t *testing.T) {
	for wire, lists := range dedupFieldLists {
		kind := dedupBases[wire].kind
		base := bodyFor(t, wire)
		baseKey, ok := keyMap(t, kind, base)
		if !ok {
			t.Fatalf("%s: full body gives no key", wire)
		}
		mutate := func(field string) (string, bool, bool) {
			v, has := getPath(base, field)
			if !has {
				return "", false, false
			}
			b := map[string]any{}
			for k, x := range base {
				b[k] = x
			}
			setPath(b, field, changed(v))
			k, ok := keyMap(t, kind, b)
			return k, ok, true
		}
		for _, f := range lists.Keyed {
			k, ok, has := mutate(f)
			if !has {
				t.Errorf("%s.%s: base body does not set it", wire, f)
				continue
			}
			if !ok || k == baseKey {
				t.Errorf("%s.%s changed: key unchanged", wire, f)
			}
		}
		for f := range lists.LeftOut {
			if _, has := getPath(base, f); !has {
				if f == "content_encoding" {
					continue // covered by the base64 fixture cases
				}
				t.Errorf("%s.%s: base body does not set it", wire, f)
				continue
			}
			k, ok, _ := mutate(f)
			if !ok || k != baseKey {
				t.Errorf("%s.%s changed: key changed", wire, f)
			}
		}
		for f := range lists.Off {
			b := map[string]any{}
			for k, x := range base {
				b[k] = x
			}
			switch f {
			case "raw", "force":
				b[f] = true
			default:
				b[f] = map[string]any{"k": 1}
			}
			if _, ok := keyMap(t, kind, b); ok {
				t.Errorf("%s.%s set: still keyed", wire, f)
			}
		}
	}
}
