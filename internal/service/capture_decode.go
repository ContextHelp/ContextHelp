package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"
)

// ErrCaptureBodyMalformed is a capture body, or an elements file, that is
// not the JSON it must be: not JSON, a value of the wrong type, or data
// after the value.
var ErrCaptureBodyMalformed = errors.New("malformed capture body")

// DecodeCaptureElementWire decodes an element capture body strictly, as
// POST /api/v1/capture/element reads it: one JSON object, every key
// exactly (case included) one the body takes, in the body and in each
// element; no element null. A body without elements is
// ErrCaptureMissingElements whatever else it holds. A key refused, or a
// null element, is an ElementRefusal (ErrInvalidSubmission) naming it;
// anything else that does not decode is ErrCaptureBodyMalformed.
func DecodeCaptureElementWire(data []byte) (CaptureElementWire, error) {
	var w CaptureElementWire
	var top map[string]json.RawMessage
	if err := decodeOne(data, &top, "the body"); err != nil {
		return w, err
	}
	if top == nil {
		return w, fmt.Errorf("%w: the body is not a JSON object", ErrCaptureBodyMalformed)
	}
	var items []json.RawMessage
	if raw, ok := top["elements"]; ok {
		if err := json.Unmarshal(raw, &items); err != nil {
			return w, fmt.Errorf("%w: elements: %w", ErrCaptureBodyMalformed, err)
		}
	}
	if len(items) == 0 {
		return w, refuseElement(-1, "elements", ErrCaptureMissingElements, "elements is required")
	}
	delete(top, "elements")
	rest, err := json.Marshal(top)
	if err != nil {
		return w, fmt.Errorf("%w: %w", ErrCaptureBodyMalformed, err)
	}
	if err := decodeStrict(rest, &w, -1, "the body"); err != nil {
		return w, err
	}
	w.Elements = make([]CaptureElement, len(items))
	for i, raw := range items {
		if w.Elements[i], err = decodeCaptureElement(raw, i, fmt.Sprintf("elements[%d]", i)); err != nil {
			return w, err
		}
	}
	return w, nil
}

// DecodeCaptureElements decodes the elements of an element capture as
// ctxt reads them from a file: a JSON array of element objects, or one
// element object per line (JSONL, blank lines skipped). Each element is
// decoded as DecodeCaptureElementWire decodes it; messages name the
// element (elements[i]) or the line (line N).
func DecodeCaptureElements(data []byte) ([]CaptureElement, error) {
	if trimmed := bytes.TrimSpace(data); bytes.HasPrefix(trimmed, []byte("[")) {
		var items []json.RawMessage
		if err := decodeOne(trimmed, &items, "the elements"); err != nil {
			return nil, err
		}
		out := make([]CaptureElement, len(items))
		for i, raw := range items {
			var err error
			if out[i], err = decodeCaptureElement(raw, i, fmt.Sprintf("elements[%d]", i)); err != nil {
				return nil, err
			}
		}
		return out, nil
	}
	var out []CaptureElement
	for n, line := range bytes.Split(data, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		e, err := decodeCaptureElement(line, len(out), fmt.Sprintf("line %d", n+1))
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

// decodeCaptureElement decodes element index, called where in messages.
func decodeCaptureElement(raw json.RawMessage, index int, where string) (CaptureElement, error) {
	var e CaptureElement
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return e, refuseElement(index, "elements", ErrInvalidSubmission, "%s is null", where)
	}
	err := decodeStrict(raw, &e, index, where)
	return e, err
}

// decodeOne decodes data, one JSON value and nothing after it, into v.
func decodeOne(data []byte, v any, where string) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%w: %s: %w", ErrCaptureBodyMalformed, where, err)
	}
	if dec.More() {
		return fmt.Errorf("%w: %s: trailing data after the JSON value", ErrCaptureBodyMalformed, where)
	}
	return nil
}

// decodeStrict decodes data into v, a pointer to a struct: every key of
// every object in data must be exactly the JSON name of a field of the
// struct it decodes into (encoding/json alone takes any case). A refused
// key, or a value of the wrong type, is an ElementRefusal of element
// index (-1: none) naming the key.
func decodeStrict(data []byte, v any, index int, where string) error {
	var tree any
	if err := decodeOne(data, &tree, where); err != nil {
		return err
	}
	if at, key, found := unknownKey(tree, reflect.TypeOf(v).Elem(), where); found {
		return refuseElement(index, key, ErrInvalidSubmission, "%s has an unknown field %q", at, clipKey(key))
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		if typeErr := (*json.UnmarshalTypeError)(nil); errors.As(err, &typeErr) && typeErr.Field != "" {
			return refuseElement(index, typeErr.Field, ErrInvalidSubmission, "%s field %q must be %s, not %s",
				where, clipKey(typeErr.Field), withArticle(jsonKind(typeErr.Type)), withArticle(jsonValueKind(typeErr.Value)))
		}
		return fmt.Errorf("%w: %s: %w", ErrCaptureBodyMalformed, where, err)
	}
	return nil
}

// jsonKind names the JSON type a value decoding into t must have.
func jsonKind(t reflect.Type) string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.String:
		return "string"
	case reflect.Bool:
		return "boolean"
	case reflect.Slice, reflect.Array:
		return "array"
	case reflect.Struct, reflect.Map:
		return "object"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return "number"
	}
	return t.Kind().String()
}

// jsonValueKind names the JSON type of a value encoding/json found
// (its UnmarshalTypeError.Value).
func jsonValueKind(v string) string {
	if v == "bool" {
		return "boolean"
	}
	return v
}

// withArticle prefixes a JSON type name with "a" or "an".
func withArticle(kind string) string {
	if kind != "" && strings.ContainsRune("aeiou", rune(kind[0])) {
		return "an " + kind
	}
	return "a " + kind
}

// clipKey shortens a refused key for a message: at most 64 bytes.
func clipKey(key string) string {
	const max = 64
	if len(key) <= max {
		return key
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(key[cut]) {
		cut--
	}
	return key[:cut] + "…"
}

var jsonUnmarshaler = reflect.TypeFor[json.Unmarshaler]()

// unknownKey returns the first key (in sorted order) of the decoded JSON
// v that is not exactly a field name of t, and the path of the object
// holding it. Values whose type decodes itself, maps and interfaces are
// not looked into.
func unknownKey(v any, t reflect.Type, path string) (at, key string, found bool) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if reflect.PointerTo(t).Implements(jsonUnmarshaler) {
		return "", "", false
	}
	switch t.Kind() {
	case reflect.Struct:
		m, ok := v.(map[string]any)
		if !ok {
			return "", "", false
		}
		fields := jsonFields(t)
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			ft, ok := fields[k]
			if !ok {
				return path, k, true
			}
			if at, key, found := unknownKey(m[k], ft, path+"."+k); found {
				return at, key, true
			}
		}
	case reflect.Slice, reflect.Array:
		items, ok := v.([]any)
		if !ok {
			return "", "", false
		}
		for i, item := range items {
			if at, key, found := unknownKey(item, t.Elem(), fmt.Sprintf("%s[%d]", path, i)); found {
				return at, key, true
			}
		}
	}
	return "", "", false
}

// jsonFields maps the JSON names of t's fields, embedded structs'
// included, to their types.
func jsonFields(t reflect.Type) map[string]reflect.Type {
	out := map[string]reflect.Type{}
	for f := range t.Fields() {
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if f.Anonymous && name == "" {
			et := f.Type
			for et.Kind() == reflect.Pointer {
				et = et.Elem()
			}
			if et.Kind() == reflect.Struct {
				for k, v := range jsonFields(et) {
					out[k] = v
				}
				continue
			}
		}
		if !f.IsExported() {
			continue
		}
		if name == "" {
			name = f.Name
		}
		out[name] = f.Type
	}
	return out
}
