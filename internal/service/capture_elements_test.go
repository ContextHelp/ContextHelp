package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/expiry"
	"github.com/ideacrafterslabs/ctxt/internal/keys"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// elementWire is an element capture of url with elems, on the test
// pipeline.
func elementWire(elems ...CaptureElement) CaptureElementWire {
	return CaptureElementWire{URL: "https://example.com/report", Title: "Report", Elements: elems,
		CaptureKeepWire: CaptureKeepWire{Pipeline: "regr"}}
}

func el(selector, content string) CaptureElement {
	return CaptureElement{Selector: selector, Content: content}
}

// One element's content is the object's content byte for byte (so its
// hash, dedup and repeats are unchanged); several are joined in the order
// sent by exactly one blank line, and the parts keep that order.
func TestCaptureElement_Rendering(t *testing.T) {
	one := elementWire(CaptureElement{Selector: "#main", Content: "  ## Main\n\nbody  \n", Heading: "Main"})
	req, err := one.analyzeRequest()
	require.NoError(t, err)
	assert.Equal(t, "  ## Main\n\nbody  \n", req.Content, "left as sent, no trimming")
	assert.Equal(t, storage.ElementRefs{{Selector: "#main", Heading: "Main"}}, req.Elements)
	assert.Equal(t, "https://example.com/report", req.PageSource)
	assert.Equal(t, "https://example.com/report", req.Source)
	assert.Equal(t, "text", req.Type)
	assert.True(t, req.SuppliedContent)

	three := elementWire(el("#a", "A"), CaptureElement{Selector: "#b", Content: "B", Heading: "Bee"}, el("#c", "C"))
	req, err = three.analyzeRequest()
	require.NoError(t, err)
	assert.Equal(t, "A\n\nB\n\nC", req.Content)
	assert.Equal(t, storage.ElementRefs{{Selector: "#a"}, {Selector: "#b", Heading: "Bee"}, {Selector: "#c"}}, req.Elements)

	reversed := elementWire(el("#c", "C"), CaptureElement{Selector: "#b", Content: "B", Heading: "Bee"}, el("#a", "A"))
	req, err = reversed.analyzeRequest()
	require.NoError(t, err)
	assert.Equal(t, "C\n\nB\n\nA", req.Content)
	assert.Equal(t, storage.ElementRefs{{Selector: "#c"}, {Selector: "#b", Heading: "Bee"}, {Selector: "#a"}}, req.Elements)

	attached := elementWire(el("#a", "A"))
	attached.AttachTo = "obj-1"
	req, err = attached.analyzeRequest()
	require.NoError(t, err)
	assert.Empty(t, req.PageSource, "attached elsewhere: not part of the page")
}

// The limits are exact: the last value in is accepted, one past it is
// refused, naming the element and the limit.
func TestCaptureElement_Boundaries(t *testing.T) {
	many := func(n int) []CaptureElement {
		out := make([]CaptureElement, n)
		for i := range out {
			out[i] = el(fmt.Sprintf("#e%d", i), "x")
		}
		return out
	}
	big := func(n int) string { return strings.Repeat("a", n) }
	heading := func(n int) string { return strings.Repeat("é", n) } // runes, not bytes
	ok := map[string]CaptureElementWire{
		"50 elements":                elementWire(many(50)...),
		"selector 4096 bytes":        elementWire(el("#"+big(4095), "x")),
		"heading 1024 characters":    elementWire(CaptureElement{Selector: "#a", Content: "x", Heading: heading(1024)}),
		"one element 524288 bytes":   elementWire(el("#a", big(524288))),
		"total 262144+262144 bytes":  elementWire(el("#a", big(262144)), el("#b", big(262144))),
		"heading non-ASCII letters":  elementWire(CaptureElement{Selector: "#a", Content: "x", Heading: "Résumé — 第三章"}),
		"selector non-ASCII letters": elementWire(el("#résumé", "x")),
	}
	for name, w := range ok {
		t.Run("ok/"+name, func(t *testing.T) {
			require.NoError(t, w.Validate())
		})
	}
	refused := map[string]struct {
		w   CaptureElementWire
		msg string
	}{
		"51 elements":               {elementWire(many(51)...), "elements: 51 items, the limit is 50"},
		"selector 4097 bytes":       {elementWire(el("#"+big(4096), "x")), "elements[0].selector is 4097 bytes, the limit is 4096"},
		"heading 1025 characters":   {elementWire(CaptureElement{Selector: "#a", Content: "x", Heading: heading(1025)}), "elements[0].heading is 1025 characters, the limit is 1024"},
		"one element 524289 bytes":  {elementWire(el("#a", big(524289))), "elements[0].content is 524289 bytes, the limit is 524288"},
		"second element 524289":     {elementWire(el("#a", "x"), el("#b", big(524289))), "elements[1].content is 524289 bytes, the limit is 524288"},
		"total 262144+262145 bytes": {elementWire(el("#a", big(262144)), el("#b", big(262145))), "elements total 524289 bytes, the limit is 524288"},
		"total 524288+1 bytes":      {elementWire(el("#a", big(524288)), el("#b", "x")), "elements total 524289 bytes, the limit is 524288"},
		"second element repeats":    {elementWire(el("#a", "x"), el("#b", "y"), el("#a", "z")), "elements[2].selector repeats elements[0]"},
		"selector invalid UTF-8":    {elementWire(el("#a\xff", "x")), "elements[0].selector is not valid UTF-8"},
		"content invalid UTF-8":     {elementWire(el("#a", "x"), el("#b", "y"), el("#c", "z"), el("#d", "\xff")), "elements[3].content is not valid UTF-8"},
		"heading invalid UTF-8":     {elementWire(CaptureElement{Selector: "#a", Content: "x", Heading: "h\xff"}), "elements[0].heading is not valid UTF-8"},
		"heading control character": {elementWire(el("#a", "x"), el("#b", "x"), CaptureElement{Selector: "#c", Content: "x", Heading: "a\nb"}), "elements[2].heading has a control character"},
	}
	for name, tc := range refused {
		t.Run("refused/"+name, func(t *testing.T) {
			err := tc.w.Validate()
			require.Error(t, err)
			assert.True(t, errors.Is(err, ErrInvalidSubmission), "%v", err)
			assert.Equal(t, tc.msg, err.Error())
		})
	}
}

// A missing element list, selector or content has its own sentinel (its
// own code at the transport), naming the element.
func TestCaptureElement_Missing(t *testing.T) {
	for name, tc := range map[string]struct {
		w   CaptureElementWire
		is  error
		msg string
	}{
		"no elements":          {elementWire(), ErrCaptureMissingElements, "elements is required"},
		"empty selector":       {elementWire(el("#a", "x"), el("", "y")), ErrCaptureMissingSelector, "elements[1].selector is required"},
		"blank selector":       {elementWire(el("#a", "x"), el(" \t", "y")), ErrCaptureMissingSelector, "elements[1].selector is required"},
		"empty content":        {elementWire(el("#a", "x"), el("#b", "")), ErrCaptureMissingContent, "elements[1].content is required"},
		"whitespace content":   {elementWire(el("#a", "x"), el("#b", "   ")), ErrCaptureMissingContent, "elements[1].content is required"},
		"newline-only content": {elementWire(el("#a", "\n\n")), ErrCaptureMissingContent, "elements[0].content is required"},
	} {
		t.Run(name, func(t *testing.T) {
			err := tc.w.Validate()
			require.Error(t, err)
			assert.True(t, errors.Is(err, tc.is), "%v", err)
			assert.Equal(t, tc.msg, err.Error())
		})
	}
}

// The refused characters are refused in both the selector and the
// heading, one row each; the invisible ones only in the heading (a
// selector takes them, so the two classes cannot be merged by mistake).
func TestCaptureElement_RefusedCharacters(t *testing.T) {
	refusedBoth := map[string]rune{
		"NUL": 0x00, "newline": '\n', "tab": '\t', "DEL": 0x7F, "NEL": 0x85, "C1 end": 0x9F,
		"arabic letter mark": 0x061C, "LRM": 0x200E, "RLM": 0x200F, "LRE": 0x202A, "RLO": 0x202E,
		"LRI": 0x2066, "PDI": 0x2069, "line separator": 0x2028, "paragraph separator": 0x2029,
	}
	for name, r := range refusedBoth {
		t.Run("selector/"+name, func(t *testing.T) {
			err := elementWire(el("#a"+string(r)+"b", "x")).Validate()
			require.Error(t, err)
			assert.Equal(t, "elements[0].selector has a control character", err.Error())
		})
		t.Run("heading/"+name, func(t *testing.T) {
			err := elementWire(CaptureElement{Selector: "#a", Content: "x", Heading: "a" + string(r) + "b"}).Validate()
			require.Error(t, err)
			assert.Equal(t, "elements[0].heading has a control character", err.Error())
		})
	}
	headingOnly := map[string]rune{"ZWSP": 0x200B, "ZWNJ": 0x200C, "ZWJ": 0x200D, "BOM": 0xFEFF, "soft hyphen": 0x00AD}
	for name, r := range headingOnly {
		t.Run("heading/"+name, func(t *testing.T) {
			err := elementWire(CaptureElement{Selector: "#a", Content: "x", Heading: "a" + string(r) + "b"}).Validate()
			require.Error(t, err)
			assert.Equal(t, "elements[0].heading has an invisible character", err.Error())
		})
		t.Run("selector accepts/"+name, func(t *testing.T) {
			require.NoError(t, elementWire(el("#a"+string(r)+"b", "x")).Validate())
		})
	}
	// Outside the classes: the characters around each range edge pass.
	for name, r := range map[string]rune{"space": ' ', "A0": 0xA0, "61B": 0x061B, "201F": 0x201F, "202F": 0x202F, "2065": 0x2065, "206A": 0x206A, "200A": 0x200A} {
		t.Run("heading accepts/"+name, func(t *testing.T) {
			require.NoError(t, elementWire(CaptureElement{Selector: "#a", Content: "x", Heading: "a" + string(r) + "b"}).Validate())
		})
	}
}

// No refusal echoes the value it refuses: not the selector, the heading
// or the content.
func TestCaptureElement_MessagesNeverEchoValues(t *testing.T) {
	const marker = "MARKER-VALUE-7f3a"
	for name, w := range map[string]CaptureElementWire{
		"long selector":     elementWire(el(marker+strings.Repeat("a", 5000), "x")),
		"selector control":  elementWire(el(marker+"\n", "x")),
		"repeated selector": elementWire(el(marker, "x"), el(marker, "y")),
		"long content":      elementWire(el("#a", marker+strings.Repeat("a", 600000))),
		"content invalid":   elementWire(el("#a", marker+"\xff")),
		"heading control":   elementWire(CaptureElement{Selector: "#a", Content: "x", Heading: marker + "\x01"}),
		"heading invisible": elementWire(CaptureElement{Selector: "#a", Content: "x", Heading: marker + "\u200b"}),
		"heading long":      elementWire(CaptureElement{Selector: "#a", Content: "x", Heading: marker + strings.Repeat("h", 1100)}),
		"heading encrypted": func() CaptureElementWire {
			w := elementWire(CaptureElement{Selector: marker, Content: marker, Heading: marker})
			w.Encrypt = true
			return w
		}(),
	} {
		t.Run(name, func(t *testing.T) {
			err := w.Validate()
			require.Error(t, err)
			assert.NotContains(t, err.Error(), marker)
		})
	}
}

// A heading is refused on an encrypted capture (encrypt or encrypt_scope)
// and on one from a logged-in page (auth_state set and not "unknown").
// Selectors alone are accepted on both.
func TestCaptureElement_HeadingGates(t *testing.T) {
	withHeading := func(mut func(*CaptureElementWire)) CaptureElementWire {
		w := elementWire(el("#a", "x"), CaptureElement{Selector: "#b", Content: "y", Heading: "Section"})
		mut(&w)
		return w
	}
	for name, tc := range map[string]struct {
		w   CaptureElementWire
		msg string
	}{
		"encrypt":       {withHeading(func(w *CaptureElementWire) { w.Encrypt = true }), "elements[1].heading is refused on an encrypted capture: it would quote the page in clear"},
		"encrypt_scope": {withHeading(func(w *CaptureElementWire) { w.EncryptScope = "names" }), "elements[1].heading is refused on an encrypted capture: it would quote the page in clear"},
		"signed-in":     {withHeading(func(w *CaptureElementWire) { w.AuthState = "signed-in" }), "elements[1].heading is refused on a capture with auth_state: it would quote a logged-in page"},
		"opaque state":  {withHeading(func(w *CaptureElementWire) { w.AuthState = `{"cookie":"x"}` }), "elements[1].heading is refused on a capture with auth_state: it would quote a logged-in page"},
	} {
		t.Run("refused/"+name, func(t *testing.T) {
			err := tc.w.Validate()
			require.Error(t, err)
			assert.True(t, errors.Is(err, ErrInvalidSubmission), "%v", err)
			assert.Equal(t, tc.msg, err.Error())
		})
	}
	for name, w := range map[string]CaptureElementWire{
		"no auth_state":        withHeading(func(*CaptureElementWire) {}),
		"auth_state unknown":   withHeading(func(w *CaptureElementWire) { w.AuthState = "unknown" }),
		"selectors, encrypt":   func() CaptureElementWire { w := elementWire(el("#a", "x")); w.Encrypt = true; return w }(),
		"selectors, scope":     func() CaptureElementWire { w := elementWire(el("#a", "x")); w.EncryptScope = "names"; return w }(),
		"selectors, signed-in": func() CaptureElementWire { w := elementWire(el("#a", "x")); w.AuthState = "signed-in"; return w }(),
	} {
		t.Run("ok/"+name, func(t *testing.T) {
			require.NoError(t, w.Validate())
		})
	}
	// The same rule holds for any request carrying element parts.
	err := validateSubmission(AnalyzeRequest{Elements: storage.ElementRefs{{Selector: "#a", Heading: "H"}}, Encrypt: true})
	require.ErrorIs(t, err, ErrInvalidSubmission)
	err = validateSubmission(AnalyzeRequest{Elements: storage.ElementRefs{{Selector: "#a", Heading: "H"}}, AuthState: "signed-in"})
	require.ErrorIs(t, err, ErrInvalidSubmission)
	require.NoError(t, validateSubmission(AnalyzeRequest{Elements: storage.ElementRefs{{Selector: "#a", Heading: "H"}}, AuthState: "unknown"}))
}

// The parts ride on the job to the worker, which stores them on the
// object in order; a logged-in page's capture keeps its selectors.
func TestCaptureElement_PartsReachJobAndObject(t *testing.T) {
	svc, driver := jpEnv(t)
	w := elementWire(CaptureElement{Selector: "#summary", Content: "Revenue up.", Heading: "Q3"}, el("table.results", "| a |"))
	res, err := svc.SubmitCapture(ownerCtx(), w)
	require.NoError(t, err)
	job, err := svc.Queue.Get(context.Background(), res.JobID)
	require.NoError(t, err)
	want := storage.ElementRefs{{Selector: "#summary", Heading: "Q3"}, {Selector: "table.results"}}
	assert.Equal(t, want, job.UserElements)
	assert.Equal(t, "Revenue up.\n\n| a |", job.Payload)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	got := jpDrain(ctx, cancel, t, svc, driver, res.JobID, false)
	require.Equal(t, storage.JobCompleted, got.Status, "job error: %s", got.Error)
	refs, ok := storage.ElementsOf(regrGet(t, driver, got.ResultID).Metadata)
	require.True(t, ok)
	assert.Equal(t, want, refs)

	signedIn := elementWire(el("#nav", "menu"))
	signedIn.AuthState = "signed-in"
	res, err = svc.SubmitCapture(ownerCtx(), signedIn)
	require.NoError(t, err)
	job, err = svc.Queue.Get(context.Background(), res.JobID)
	require.NoError(t, err)
	assert.Equal(t, storage.ElementRefs{{Selector: "#nav"}}, job.UserElements, "selectors are kept on a logged-in page's capture")
}

// An encrypted capture keeps no selectors or headings: none on the job
// (encrypt or encrypt_scope), none on the object; its content is still
// captured.
func TestCaptureElement_EncryptedKeepsNoParts(t *testing.T) {
	for name, mut := range map[string]func(*CaptureElementWire){
		"encrypt":       func(w *CaptureElementWire) { w.Encrypt = true },
		"encrypt_scope": func(w *CaptureElementWire) { w.EncryptScope = "names" },
	} {
		t.Run(name, func(t *testing.T) {
			w := elementWire(el("#secret", "sealed element text"), el("#other", "more"))
			mut(&w)
			req, err := w.analyzeRequest()
			require.NoError(t, err)
			assert.Empty(t, req.Elements)
			assert.Equal(t, "sealed element text\n\nmore", req.Content)
		})
	}

	drv := storageutil.NewTestDriver(t)
	svc, run := encAnchorEnv(t, drv)
	w := CaptureElementWire{URL: encAnchorPage, Elements: []CaptureElement{el("#secret", "sealed element text"), el("#other", "more")},
		CaptureKeepWire: CaptureKeepWire{Pipeline: "regr", Encrypt: true}}
	res, err := svc.SubmitCapture(ownerCtx(), w)
	require.NoError(t, err)
	job, err := svc.Queue.Get(context.Background(), res.JobID)
	require.NoError(t, err)
	assert.Empty(t, job.UserElements)
	id := completed(t, run(res.JobID, false))
	stored, err := drv.Objects().Get(ownerCtx(), id)
	require.NoError(t, err)
	require.True(t, stored.Encrypted, "fixture: the object is encrypted")
	_, has := stored.Metadata[storage.MetadataElements]
	assert.False(t, has, "parts stored on an encrypted object: %v", stored.Metadata)
}

// Should a job asking for encryption carry parts all the same (the
// service never writes one), the worker drops them.
func TestWorker_EncryptedDraftDropsElements(t *testing.T) {
	drv := storageutil.NewTestDriver(t)
	svc, run := encAnchorEnv(t, drv)
	id := enqueueAndRun(t, svc, run, &storage.Job{ID: "j-enc-el", Payload: encAnchorText, UserEncrypt: true,
		UserElements: storage.ElementRefs{{Selector: "#secret", Heading: "Secret"}}}, false)
	stored, err := drv.Objects().Get(ownerCtx(), id)
	require.NoError(t, err)
	require.True(t, stored.Encrypted)
	_, has := stored.Metadata[storage.MetadataElements]
	assert.False(t, has, "metadata %v", stored.Metadata)
}

// A content-hash repeat whose job carries parts writes them to the
// stored object (it does not return early for want of a note or data).
func TestWorker_RepeatWritesElements(t *testing.T) {
	svc, driver := jpEnv(t)
	first := jpRun(t, svc, driver, &storage.Job{ID: "j-el-a", Payload: "the same element text", Source: "https://example.com/a",
		UserElements: storage.ElementRefs{{Selector: "#one"}}}, false)
	require.Equal(t, storage.JobCompleted, first.Status, "job error: %s", first.Error)
	moved := storage.ElementRefs{{Selector: "#two", Heading: "Moved"}}
	again := jpRun(t, svc, driver, &storage.Job{ID: "j-el-b", Payload: "the same element text", Source: "https://example.com/a",
		UserElements: moved}, false)
	require.Equal(t, storage.JobCompleted, again.Status, "job error: %s", again.Error)
	require.Equal(t, first.ResultID, again.ResultID, "the same content reinforces")
	refs, _ := storage.ElementsOf(regrGet(t, driver, first.ResultID).Metadata)
	assert.Equal(t, moved, refs)
}

// Under duplicates.policy drop, an unkeyed repeat of a stored element
// capture settles on the stored object with no job, and its parts
// replace the stored ones. An encrypted repeat is no duplicate: it is
// enqueued as its own capture and leaves the stored object's parts as
// they are.
func TestCaptureElement_DropPolicyCarriesElements(t *testing.T) {
	svc, driver := jpEnv(t)
	const body = "a table cell captured twice"
	meta := map[string]any{}
	storage.ElementRefs{{Selector: "#first"}}.SetOn(&meta)
	require.NoError(t, driver.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
		ID: "el-stored", Type: "text", RawContent: body, TextContent: body, Source: "https://example.com/report",
		Status: storage.ObjectStatusActive, CreatedAt: regrNow, UpdatedAt: regrNow, ReinforcementCount: 1,
		ContentHash: storageutil.ContentHash(body, "https://example.com/report"), Metadata: meta,
	}))
	svc.Cfg.Duplicates = config.DuplicatesConfig{Policy: "drop", CheckExact: true}

	res, err := svc.SubmitCapture(ownerCtx(), elementWire(CaptureElement{Selector: "#second", Content: body, Heading: "Second"}))
	require.NoError(t, err)
	assert.Equal(t, "el-stored", res.JobID, "the stored object's id: nothing enqueued")
	assert.Equal(t, 0, jobCount(t, driver))
	refs, _ := storage.ElementsOf(regrGet(t, driver, "el-stored").Metadata)
	assert.Equal(t, storage.ElementRefs{{Selector: "#second", Heading: "Second"}}, refs)

	kp, err := keys.NewMemory("k1")
	require.NoError(t, err)
	svc.keyProvider = kp
	enc := elementWire(el("#third", body))
	enc.Encrypt = true
	res, err = svc.SubmitCapture(ownerCtx(), enc)
	require.NoError(t, err)
	assert.NotEqual(t, "el-stored", res.JobID, "the encrypted repeat was dropped onto the plaintext object")
	assert.Equal(t, 1, jobCount(t, driver), "the encrypted repeat is enqueued")
	refs, _ = storage.ElementsOf(regrGet(t, driver, "el-stored").Metadata)
	assert.Equal(t, storage.ElementRefs{{Selector: "#second", Heading: "Second"}}, refs, "an encrypted repeat carries no parts")
}

// A keyed re-capture carries its parts to the stored object it updates.
func TestCaptureElement_KeyedUpdateCarriesElements(t *testing.T) {
	refs := storage.ElementRefs{{Selector: "#new", Heading: "New"}}
	sub := AnalyzeRequest{SourceKey: "k", Elements: refs}.submission(ownerCtx())
	assert.Equal(t, refs, sub.Elements)

	obj := &storage.KnowledgeObject{}
	storage.ElementRefs{{Selector: "#old"}}.SetOn(&obj.Metadata)
	sub.Apply(obj)
	got, _ := storage.ElementsOf(obj.Metadata)
	assert.Equal(t, refs, got)
}

// Every expiry drops the parts, whatever the scope redacted: they come
// from the page as captured.
func TestExpiryRedaction_DropsElements(t *testing.T) {
	for name, plan := range map[string]expiry.ScopePlan{
		"raw content": {RawContent: true},
		"note only":   {InboxNote: true},
		"patterns":    expiry.ClassifyScope("email"),
		"metadata":    {Metadata: true},
	} {
		t.Run(name, func(t *testing.T) {
			obj := &storage.KnowledgeObject{RawContent: "mail a@example.com", Metadata: map[string]any{"title": "T"}, InboxNote: "n"}
			storage.ElementRefs{{Selector: "#mail", Heading: "Contact"}}.SetOn(&obj.Metadata)
			_, _, err := applyExpiryRedaction(context.Background(), obj, "x", plan, nil)
			require.NoError(t, err)
			_, ok := storage.ElementsOf(obj.Metadata)
			assert.False(t, ok, "metadata %v", obj.Metadata)
			if !plan.Metadata {
				assert.Equal(t, "T", obj.Metadata["title"])
			}
		})
	}
}

// An element capture that does not ask for encryption but whose
// source_key or attach_to names an encrypted object takes that object's
// rules: a heading is refused, naming the element, and the job keeps no
// selectors; nothing is enqueued for a refusal. A selection's anchor is
// left off the job the same way (the keyed update drops it from the
// object too).
func TestCaptureElement_EncryptedTargetKeepsNoParts(t *testing.T) {
	const key = "page:sealed-elements"
	drv := storageutil.NewTestDriver(t)
	svc, run := encAnchorEnv(t, drv)
	enc := submitAndRun(t, svc, run, AnalyzeRequest{Content: encAnchorText, Encrypt: true, SourceKey: key}, false)
	stored, err := drv.Objects().Get(ownerCtx(), enc)
	require.NoError(t, err)
	require.True(t, stored.Encrypted, "fixture: the target is encrypted")

	for name, aim := range map[string]func(*CaptureSubmissionWire){
		"source_key": func(c *CaptureSubmissionWire) { c.SourceKey = key },
		"attach_to":  func(c *CaptureSubmissionWire) { c.AttachTo = enc },
	} {
		t.Run(name, func(t *testing.T) {
			before := jobCount(t, drv)
			headed := CaptureElementWire{URL: encAnchorPage, Elements: []CaptureElement{
				el("#plain", "new element text"), {Selector: "#secret", Content: "more", Heading: "Sealed heading"},
			}, CaptureKeepWire: CaptureKeepWire{Pipeline: "regr"}}
			aim(&headed.CaptureSubmissionWire)
			_, err := svc.SubmitCapture(ownerCtx(), headed)
			require.ErrorIs(t, err, ErrInvalidSubmission)
			assert.Equal(t, "elements[1].heading is refused: the capture goes to an encrypted object: it would quote the page in clear", err.Error())
			assert.Equal(t, before, jobCount(t, drv), "nothing enqueued")

			plain := CaptureElementWire{URL: encAnchorPage, Elements: []CaptureElement{el("#plain", "new element text"), el("#secret", "more")},
				CaptureKeepWire: CaptureKeepWire{Pipeline: "regr"}}
			aim(&plain.CaptureSubmissionWire)
			res, err := svc.SubmitCapture(ownerCtx(), plain)
			require.NoError(t, err)
			job, err := svc.Queue.Get(context.Background(), res.JobID)
			require.NoError(t, err)
			assert.Empty(t, job.UserElements, "selectors kept in clear for an encrypted object")

			sel := CaptureSelectionWire{URL: encAnchorPage, Selection: "a selected passage",
				Anchor: &storage.QuoteAnchor{Exact: "selected passage", Prefix: "a "}, CaptureKeepWire: CaptureKeepWire{Pipeline: "regr"}}
			aim(&sel.CaptureSubmissionWire)
			res, err = svc.SubmitCapture(ownerCtx(), sel)
			require.NoError(t, err)
			job, err = svc.Queue.Get(context.Background(), res.JobID)
			require.NoError(t, err)
			assert.True(t, job.UserAnchor.IsZero(), "anchor kept in clear for an encrypted object: %+v", job.UserAnchor)
		})
	}

	t.Run("plain target keeps its parts", func(t *testing.T) {
		plain := submitAndRun(t, svc, run, AnalyzeRequest{Content: "a plain page", SourceKey: "page:plain"}, false)
		w := CaptureElementWire{URL: encAnchorPage, Elements: []CaptureElement{{Selector: "#a", Content: "x", Heading: "Heading"}},
			CaptureKeepWire: CaptureKeepWire{Pipeline: "regr"}}
		w.AttachTo = plain
		res, err := svc.SubmitCapture(ownerCtx(), w)
		require.NoError(t, err)
		job, err := svc.Queue.Get(context.Background(), res.JobID)
		require.NoError(t, err)
		assert.Equal(t, storage.ElementRefs{{Selector: "#a", Heading: "Heading"}}, job.UserElements)
	})
}

// Every refused element body names the element's index and field in its
// error (ElementRefusal), beside the message; a refusal of the list as a
// whole names the field "elements" and no index (-1).
func TestCaptureElement_RefusalNamesIndexAndField(t *testing.T) {
	headed := func(h string) CaptureElement { return CaptureElement{Selector: "#h", Content: "x", Heading: h} }
	enc := elementWire(el("#a", "x"), headed("H"))
	enc.Encrypt = true
	for name, tc := range map[string]struct {
		w     CaptureElementWire
		index int
		field string
		is    error
	}{
		"none":           {elementWire(), -1, "elements", ErrCaptureMissingElements},
		"too many":       {elementWire(make([]CaptureElement, MaxCaptureElements+1)...), -1, "elements", ErrInvalidSubmission},
		"total":          {elementWire(el("#a", strings.Repeat("a", MaxCaptureElementBytes)), el("#b", "b")), -1, "elements", ErrInvalidSubmission},
		"no selector":    {elementWire(el("#a", "x"), el(" ", "x")), 1, "selector", ErrCaptureMissingSelector},
		"selector size":  {elementWire(el("#"+strings.Repeat("a", MaxCaptureSelectorBytes), "x")), 0, "selector", ErrInvalidSubmission},
		"selector char":  {elementWire(el("#a\x00", "x")), 0, "selector", ErrInvalidSubmission},
		"repeated":       {elementWire(el("#a", "x"), el("#b", "x"), el("#a", "y")), 2, "selector", ErrInvalidSubmission},
		"blank content":  {elementWire(el("#a", " ")), 0, "content", ErrCaptureMissingContent},
		"content size":   {elementWire(el("#a", strings.Repeat("a", MaxCaptureElementBytes+1))), 0, "content", ErrInvalidSubmission},
		"heading size":   {elementWire(headed(strings.Repeat("h", MaxCaptureHeadingRunes+1))), 0, "heading", ErrInvalidSubmission},
		"heading char":   {elementWire(headed("a\u202eb")), 0, "heading", ErrInvalidSubmission},
		"heading hidden": {elementWire(headed("a\u200bb")), 0, "heading", ErrInvalidSubmission},
		"heading gate":   {enc, 1, "heading", ErrInvalidSubmission},
	} {
		t.Run(name, func(t *testing.T) {
			err := tc.w.Validate()
			require.ErrorIs(t, err, tc.is)
			var ref ElementRefusal
			require.ErrorAs(t, err, &ref, "%v", err)
			assert.Equal(t, tc.index, ref.Index)
			assert.Equal(t, tc.field, ref.Field)
		})
	}
}

// A selector is kept without the spaces around it, and two selectors
// equal once trimmed are a repeat; a heading of spaces only is refused
// as blank, naming the element.
func TestCaptureElement_SelectorTrimmedHeadingNotBlank(t *testing.T) {
	req, err := elementWire(el("  #a ", "x"), CaptureElement{Selector: "\u00a0main > p", Content: "y", Heading: "H"}).analyzeRequest()
	require.NoError(t, err)
	assert.Equal(t, storage.ElementRefs{{Selector: "#a"}, {Selector: "main > p", Heading: "H"}}, req.Elements)

	err = elementWire(el("#a", "x"), el(" #a ", "y")).Validate()
	require.ErrorIs(t, err, ErrInvalidSubmission)
	assert.Equal(t, "elements[1].selector repeats elements[0]", err.Error())

	err = elementWire(CaptureElement{Selector: "#a", Content: "x", Heading: " \u3000 "}).Validate()
	require.ErrorIs(t, err, ErrInvalidSubmission)
	assert.Equal(t, "elements[0].heading is blank", err.Error())
	var ref ElementRefusal
	require.ErrorAs(t, err, &ref)
	assert.Equal(t, "heading", ref.Field)
}

// A value of the wrong type is refused naming the element, the field and
// the JSON type it must have; the same through the file decoder.
func TestDecodeCaptureElement_WrongType(t *testing.T) {
	for _, tc := range []struct {
		body, msg, field string
		index            int
	}{
		{`{"url":"https://example.com","elements":[{"selector":5,"content":"x"}]}`,
			`elements[0] field "selector" must be a string, not a number`, "selector", 0},
		{`{"url":"https://example.com","elements":[{"selector":"#a","content":"x"}],"hints":"a"}`,
			`the body field "hints" must be an array, not a string`, "hints", -1},
		{`{"url":true,"elements":[{"selector":"#a","content":"x"}]}`,
			`the body field "url" must be a string, not a boolean`, "url", -1},
	} {
		_, err := DecodeCaptureElementWire([]byte(tc.body))
		var ref ElementRefusal
		require.ErrorAs(t, err, &ref, tc.body)
		assert.ErrorIs(t, err, ErrInvalidSubmission)
		assert.Equal(t, tc.field, ref.Field)
		assert.Equal(t, tc.index, ref.Index)
		assert.Equal(t, tc.msg, err.Error())
	}
	_, err := DecodeCaptureElements([]byte("{\"selector\":\"#a\",\"content\":\"x\"}\n{\"selector\":\"#b\",\"content\":[1]}\n"))
	var ref ElementRefusal
	require.ErrorAs(t, err, &ref)
	assert.Equal(t, "content", ref.Field)
	assert.Equal(t, 1, ref.Index)
	assert.Equal(t, `line 2 field "content" must be a string, not an array`, err.Error())
}
