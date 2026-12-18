package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ideacrafterslabs/ctxt/internal/contentenc"
)

// Dedup key v1: one fingerprint of a submission over every body field
// that decides what is analysed, where it goes, how long it is kept and
// how it is protected. The server keys transport-facing submissions with
// it (content dedup within a window, per principal); the browser
// extension computes the same key to catch its own repeats. Both
// implementations are pinned by testdata/dedup-key-v1.json.
//
// dedup_key = hex(sha256(encode(parts))). No JSON is hashed: each part is
// its name, "=", then its value; a string is its byte length in decimal,
// ":", the bytes; a boolean is "0" or "1"; an array is its element count,
// ":", then each element as a value; an object is its fields in declared
// order, each as a part. Those are the only value types, so Go and
// TypeScript produce the same bytes with no escaping, number-format or
// key-order question.

// Dedup kinds: which body was keyed. analyze and enqueue share a body
// but not a key: the enqueue path forwards fewer fields to its job.
const (
	dedupKindPage      = "page"
	dedupKindSelection = "selection"
	dedupKindElement   = "element"
	dedupKindItem      = "item"
	dedupKindAnalyze   = "analyze"
	dedupKindEnqueue   = "enqueue"
)

// dedupFields is how D1 treats each JSON field of one wire type: a key
// part, left out (same key whatever its value; why the earlier job is an
// acceptable answer), or D1 off when set (why no key can be defined).
// TestDedupKeyV1CoversEveryWireField holds every field to exactly one
// list.
type dedupFields struct {
	Keyed   []string
	LeftOut map[string]string
	Off     map[string]string
}

var (
	dedupCommonKeyed = []string{
		"profile", "note", "hints", "mentions", "stance", "source_key", "pipeline",
		"expires_at", "expiry_scope", "encrypt", "encrypt_scope",
	}
	dedupCaptureLeftOut = map[string]string{
		"idempotency_key":      "the other dedup path, checked first",
		"no_replay":            "how the request is sent (an automatic resend), not what it asks for",
		"sitting_id":           "which drafting sitting the capture came from; the earlier job carries its own",
		"suggestions_feedback": "drafting telemetry; not recorded again on a dedup answer, as on an idempotent replay",
		"title":                "cosmetic and often dynamic (unread counters); the earlier job's title stands",
		"auth_state":           "the client's report of the session state, not a credential: only its presence is keyed (part auth), never its value",
	}
)

var dedupItemLeftOut = func() map[string]string {
	m := with(dedupCaptureLeftOut, nil)
	delete(m, "title") // an item's title is fields.title, a key part
	return m
}()

func merged(lists ...[]string) []string {
	var out []string
	for _, l := range lists {
		out = append(out, l...)
	}
	return out
}

func with(m map[string]string, extra map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range m {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

// dedupFieldLists covers the five bodies D1 keys. auth_state is listed
// as left out: its presence is a key part (auth), its value never is.
var dedupFieldLists = map[string]dedupFields{
	"CapturePageWire": {
		Keyed:   merged(dedupCommonKeyed, []string{"attach_to", "url", "content"}),
		LeftOut: dedupCaptureLeftOut,
	},
	"CaptureSelectionWire": {
		Keyed:   merged(dedupCommonKeyed, []string{"attach_to", "url", "selection", "anchor.exact", "anchor.prefix", "anchor.suffix"}),
		LeftOut: dedupCaptureLeftOut,
	},
	"CaptureElementWire": {
		Keyed:   merged(dedupCommonKeyed, []string{"attach_to", "url", "elements[].selector", "elements[].content", "elements[].heading"}),
		LeftOut: dedupCaptureLeftOut,
	},
	"CaptureItemWire": {
		Keyed: merged(dedupCommonKeyed, []string{"attach_to", "source", "content",
			"fields.title", "fields.link", "fields.authors", "fields.date", "fields.summary",
			"list.url", "list.query", "list.pages"}),
		// source_key and attach_to are refused on an item; they stay key
		// parts so the item key is the capture key's shape.
		LeftOut: dedupItemLeftOut,
	},
	"AnalyzeRequest": {
		Keyed: merged(dedupCommonKeyed, []string{"source", "content", "type", "known_hash", "llm_timeout",
			"ambient_source", "fingerprint", "session_id", "no_fanout"}),
		LeftOut: map[string]string{
			"idempotency_key":  "the other dedup path, checked first",
			"no_replay":        "how the request is sent (an automatic resend), not what it asks for",
			"source_title":     "cosmetic and often dynamic (unread counters); the earlier job's title stands",
			"auth_state":       "the client's report of the session state, not a credential: only its presence is keyed (part auth), never its value",
			"content_encoding": "transport only: the key is over the decoded bytes",
		},
		Off: map[string]string{
			"raw":      "no job: the raw path stores the object at once and consults no key",
			"data":     "an arbitrary JSON object with no canonical encoding in v1",
			"metadata": "an arbitrary JSON object with no canonical encoding in v1",
			"force":    "--no-dedup: the caller asked for the run",
		},
	},
}

// dedupEncoder builds the encoded parts of one key.
type dedupEncoder struct{ b strings.Builder }

func (e *dedupEncoder) str(s string) {
	e.b.WriteString(strconv.Itoa(len(s)))
	e.b.WriteByte(':')
	e.b.WriteString(s)
}

func (e *dedupEncoder) boolean(v bool) {
	if v {
		e.b.WriteByte('1')
	} else {
		e.b.WriteByte('0')
	}
}

func (e *dedupEncoder) part(name string) {
	e.b.WriteString(name)
	e.b.WriteByte('=')
}

func (e *dedupEncoder) strPart(name, v string) { e.part(name); e.str(v) }

func (e *dedupEncoder) boolPart(name string, v bool) { e.part(name); e.boolean(v) }

func (e *dedupEncoder) strArrayPart(name string, vs []string) {
	e.part(name)
	e.b.WriteString(strconv.Itoa(len(vs)))
	e.b.WriteByte(':')
	for _, v := range vs {
		e.str(v)
	}
}

func (e *dedupEncoder) key() string {
	sum := sha256.Sum256([]byte(e.b.String()))
	return hex.EncodeToString(sum[:])
}

// dedupCommon is the part list every kind starts with.
type dedupCommon struct {
	kind         string
	profile      string
	note         string
	hints        []string
	mentions     []string
	stance       string
	sourceKey    string
	attachTo     string
	pipeline     string
	auth         bool
	expiresAt    *time.Time
	expiryScope  string
	encrypt      bool
	encryptScope string
}

func (c dedupCommon) encode(e *dedupEncoder) {
	e.strPart("v", "1")
	e.strPart("kind", c.kind)
	e.strPart("profile", c.profile)
	e.strPart("note", c.note)
	e.strArrayPart("hints", c.hints)
	e.strArrayPart("mentions", c.mentions)
	e.strPart("stance", c.stance)
	e.strPart("source_key", c.sourceKey)
	e.strPart("attach_to", c.attachTo)
	e.strPart("pipeline", c.pipeline)
	e.boolPart("auth", c.auth)
	exp := ""
	if c.expiresAt != nil {
		exp = dedupExpiry(*c.expiresAt)
	}
	e.strPart("expires_at", exp)
	e.strPart("expiry_scope", c.expiryScope)
	e.boolPart("encrypt", c.encrypt)
	e.strPart("encrypt_scope", c.encryptScope)
}

// dedupExpiry is the expiry rule: expires_at in UTC, rounded down to the
// dedup window (10 minutes, on the UTC clock's 10-minute marks). A
// relative expiry (--ttl 7d, sent as now + 7d) moves with every request;
// rounded, the requests of a loop key alike within each window, and the
// earlier job's expiry differs from the one asked for by less than the
// window.
func dedupExpiry(t time.Time) string {
	return t.UTC().Truncate(DedupWindow).Format("2006-01-02T15:04:05Z")
}

func captureCommon(kind string, k CaptureKeepWire, s CaptureSubmissionWire) dedupCommon {
	return dedupCommon{
		kind: kind, profile: s.Profile, note: s.Note, hints: s.Hints, mentions: s.Mentions,
		stance: s.Stance, sourceKey: s.SourceKey, attachTo: s.AttachTo, pipeline: k.Pipeline,
		auth: k.AuthState != "", expiresAt: k.ExpiresAt, expiryScope: k.ExpiryScope,
		encrypt: k.Encrypt, encryptScope: k.EncryptScope,
	}
}

// dedupURL is the URL rule: a value that starts with a scheme followed by
// "://" has its scheme and authority lowercased (ASCII A-Z only) and
// everything from its first "#" dropped; any other value is taken byte
// for byte.
func dedupURL(v string) string {
	i := strings.Index(v, "://")
	if i <= 0 || !isScheme(v[:i]) {
		return v
	}
	if h := strings.IndexByte(v, '#'); h >= 0 {
		v = v[:h]
	}
	end := len(v)
	if j := strings.IndexAny(v[i+3:], "/?#"); j >= 0 {
		end = i + 3 + j
	}
	return asciiLower(v[:end]) + v[end:]
}

func isScheme(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z':
		case i > 0 && (c >= '0' && c <= '9' || c == '+' || c == '.' || c == '-'):
		default:
			return false
		}
	}
	return s != ""
}

func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

func isASCIISpace(c byte) bool {
	switch c {
	case '\t', '\n', '\v', '\f', '\r', ' ':
		return true
	}
	return false
}

// dedupContent is the content rule (norm v1): valid UTF-8 with no NUL has
// leading and trailing ASCII whitespace stripped, each run of it
// collapsed to one space and ASCII A-Z lowercased, every other code point
// unchanged; anything else is the raw bytes.
func dedupContent(v string) string {
	if !utf8.ValidString(v) || strings.IndexByte(v, 0) >= 0 {
		return v
	}
	var b strings.Builder
	b.Grow(len(v))
	space := false
	for i := 0; i < len(v); i++ {
		c := v[i]
		if isASCIISpace(c) {
			space = true
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b.WriteByte(c)
	}
	return b.String()
}

// dedupKeyPage keys a page capture.
func dedupKeyPage(w CapturePageWire) string {
	var e dedupEncoder
	captureCommon(dedupKindPage, w.CaptureKeepWire, w.CaptureSubmissionWire).encode(&e)
	e.strPart("url", dedupURL(w.URL))
	e.strPart("content", dedupContent(w.Content))
	return e.key()
}

// dedupKeySelection keys a selection capture; an absent anchor is the
// zero anchor, as the server treats it.
func dedupKeySelection(w CaptureSelectionWire) string {
	var e dedupEncoder
	captureCommon(dedupKindSelection, w.CaptureKeepWire, w.CaptureSubmissionWire).encode(&e)
	e.strPart("url", dedupURL(w.URL))
	e.strPart("content", dedupContent(w.Selection))
	e.part("anchor")
	var a struct{ exact, prefix, suffix string }
	if w.Anchor != nil {
		a.exact, a.prefix, a.suffix = w.Anchor.Exact, w.Anchor.Prefix, w.Anchor.Suffix
	}
	e.strPart("exact", a.exact)
	e.strPart("prefix", a.prefix)
	e.strPart("suffix", a.suffix)
	return e.key()
}

// dedupKeyElement keys an element capture by its elements in order,
// each {selector, content, heading}: the count leads, and each element's
// content is normalised on its own, so element boundaries and order
// stay in the key.
func dedupKeyElement(w CaptureElementWire) string {
	var e dedupEncoder
	captureCommon(dedupKindElement, w.CaptureKeepWire, w.CaptureSubmissionWire).encode(&e)
	e.strPart("url", dedupURL(w.URL))
	e.part("elements")
	e.b.WriteString(strconv.Itoa(len(w.Elements)))
	e.b.WriteByte(':')
	for _, el := range w.Elements {
		e.strPart("selector", el.Selector)
		e.strPart("content", dedupContent(el.Content))
		e.strPart("heading", el.Heading)
	}
	return e.key()
}

// dedupKeyItem keys an item capture: its source, content, fields and
// list, so two items of one list with the same content and different
// sources key apart.
func dedupKeyItem(w CaptureItemWire) string {
	var e dedupEncoder
	captureCommon(dedupKindItem, w.CaptureKeepWire, w.CaptureSubmissionWire).encode(&e)
	e.strPart("url", dedupURL(w.Source))
	e.strPart("content", dedupContent(w.Content))
	e.part("fields")
	e.strPart("title", w.Fields.Title)
	e.strPart("link", w.Fields.Link)
	e.strPart("authors", w.Fields.Authors)
	e.strPart("date", w.Fields.Date)
	e.strPart("summary", w.Fields.Summary)
	e.part("list")
	var list ItemList
	if w.List != nil {
		list = *w.List
	}
	e.strPart("url", dedupURL(list.URL))
	e.strPart("query", list.Query)
	e.strArrayPart("pages", list.Pages)
	return e.key()
}

// dedupKeyAnalyze keys an analyze or enqueue body (kind dedupKindAnalyze
// or dedupKindEnqueue). ok is false when D1 is off for the request: raw,
// force, or non-empty data or metadata. content is keyed after decoding
// its content_encoding; a body that does not decode has no key (it is
// refused anyway).
func dedupKeyAnalyze(kind string, req AnalyzeRequest) (key string, ok bool) {
	if req.Raw || req.Force || len(req.Data) > 0 || len(req.Metadata) > 0 {
		return "", false
	}
	content, err := contentenc.Decode(req.Content, req.ContentEncoding)
	if err != nil {
		return "", false
	}
	var e dedupEncoder
	dedupCommon{
		kind: kind, profile: req.Profile, note: req.Note, hints: req.Hints, mentions: req.Mentions,
		stance: req.Stance, sourceKey: req.SourceKey, pipeline: req.Pipeline, auth: req.AuthState != "",
		expiresAt: req.ExpiresAt, expiryScope: req.ExpiryScope, encrypt: req.Encrypt, encryptScope: req.EncryptScope,
	}.encode(&e)
	e.strPart("url", dedupURL(req.Source))
	e.strPart("content", dedupContent(content))
	e.strPart("type", req.Type)
	e.strPart("known_hash", req.KnownHash)
	e.strPart("llm_timeout", req.LLMTimeout)
	e.strPart("ambient_source", req.AmbientSource)
	e.strPart("fingerprint", req.Fingerprint)
	e.strPart("session_id", req.SessionID)
	e.boolPart("no_fanout", req.NoFanout)
	return e.key(), true
}

// dedupKeyOfBody decodes body as the wire type of kind and keys it: the
// fixture's entry point, shared with the extension's test.
func dedupKeyOfBody(kind string, body []byte) (string, bool, error) {
	switch kind {
	case dedupKindPage:
		var w CapturePageWire
		if err := json.Unmarshal(body, &w); err != nil {
			return "", false, err
		}
		return dedupKeyPage(w), true, nil
	case dedupKindSelection:
		var w CaptureSelectionWire
		if err := json.Unmarshal(body, &w); err != nil {
			return "", false, err
		}
		return dedupKeySelection(w), true, nil
	case dedupKindElement:
		var w CaptureElementWire
		if err := json.Unmarshal(body, &w); err != nil {
			return "", false, err
		}
		return dedupKeyElement(w), true, nil
	case dedupKindItem:
		var w CaptureItemWire
		if err := json.Unmarshal(body, &w); err != nil {
			return "", false, err
		}
		return dedupKeyItem(w), true, nil
	case dedupKindAnalyze, dedupKindEnqueue:
		var r AnalyzeRequest
		if err := json.Unmarshal(body, &r); err != nil {
			return "", false, err
		}
		k, ok := dedupKeyAnalyze(kind, r)
		return k, ok, nil
	}
	return "", false, fmt.Errorf("unknown dedup kind %q", kind)
}
