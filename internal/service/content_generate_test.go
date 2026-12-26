package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/content"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// recordingModel is an in-process model: it cites the first source id of
// its prompt and keeps every prompt it was sent. It never leaves the
// process.
type recordingModel struct {
	prompts []string
	reply   func(prompt string) string
	err     error
}

func (m *recordingModel) Name() string { return "recording" }
func (m *recordingModel) Generate(_ context.Context, prompt string) (string, error) {
	m.prompts = append(m.prompts, prompt)
	if m.err != nil {
		return "", m.err
	}
	if m.reply != nil {
		return m.reply(prompt), nil
	}
	return "Generated text [ref:" + firstSourceID(prompt) + "].", nil
}

// firstSourceID is the id of the first SOURCE block of prompt.
func firstSourceID(prompt string) string {
	_, rest, _ := strings.Cut(prompt, "[SOURCE id=")
	id, _, _ := strings.Cut(rest, "]")
	return id
}

func (m *recordingModel) seen(s string) bool {
	return slices.ContainsFunc(m.prompts, func(p string) bool { return strings.Contains(p, s) })
}

// contentService is a service whose content model is m, local or hosted.
func contentService(t *testing.T, m *recordingModel, hosted bool, egress ...func(*providers.ContentProvider)) *Service {
	t.Helper()
	svc := newTestService(t)
	cp := providers.ContentProvider{LLM: m, Hosted: hosted, ContextChars: 20000}
	for _, f := range egress {
		f(&cp)
	}
	WithContentProvider(cp)(svc)
	return svc
}

var contentAt = time.Date(2026, 3, 10, 9, 0, 0, 0, time.UTC)

type seed struct {
	id, text, source, session string
	tags                      []string
	classes                   []string
	typ                       string
	encrypted                 bool
	day                       int
}

func seedContent(t *testing.T, svc *Service, rows ...seed) {
	t.Helper()
	for _, r := range rows {
		o := &storage.KnowledgeObject{
			ID: r.id, Type: orStr(r.typ, "note"), Status: "active", RawContent: r.text, TextContent: r.text,
			Source: r.source, SessionID: r.session, Classes: r.classes, Encrypted: r.encrypted,
			CreatedAt: contentAt.Add(time.Duration(r.day) * 24 * time.Hour),
		}
		o.UpdatedAt = o.CreatedAt
		for _, tg := range r.tags {
			o.Tags = append(o.Tags, storage.Tag{Label: tg})
		}
		require.NoError(t, svc.store.Objects().Create(ownerCtx(), o))
	}
}

func orStr(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func promptReq(instr string, scope content.Scope, opts ...func(*content.Options)) content.Request {
	r := content.Request{Mode: content.ModePrompt, Instruction: instr, Scope: scope}
	for _, o := range opts {
		o(&r.Options)
	}
	return r
}

// Every scope field reaches the selection and ANDs with the others.
func TestContent_ScopeFields(t *testing.T) {
	m := &recordingModel{}
	svc := contentService(t, m, false)
	seedContent(t, svc,
		seed{id: "s1", text: "alpha one", tags: []string{"ux"}, source: "/notes/research/a.md", session: "sess-1", day: 0},
		seed{id: "s2", text: "alpha two", tags: []string{"ux"}, source: "/notes/other/b.md", session: "sess-2", day: 5},
		seed{id: "s3", text: "beta three", tags: []string{"billing"}, source: "/notes/research/c.md", session: "sess-1", day: 10},
	)
	cases := []struct {
		name  string
		scope content.Scope
		want  []string
	}{
		{"tagged", content.Scope{Tagged: "ux"}, []string{"s1", "s2"}},
		{"session", content.Scope{Session: "sess-1"}, []string{"s1", "s3"}},
		{"source prefix", content.Scope{Source: "/notes/research/"}, []string{"s1", "s3"}},
		{"ids", content.Scope{IDs: []string{"s2", "s3"}}, []string{"s2", "s3"}},
		{"since", content.Scope{Tagged: "ux", Since: "2026-03-12"}, []string{"s2"}},
		{"until", content.Scope{Tagged: "ux", Until: "2026-03-12"}, []string{"s1"}},
		{"and together", content.Scope{Tagged: "ux", Session: "sess-1"}, []string{"s1"}},
		{"query narrows", content.Scope{Tagged: "ux", Query: "two"}, []string{"s2"}},
		{"query never relaxes", content.Scope{Tagged: "ux", Query: "alpha two"}, []string{"s2"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m.prompts = nil
			res, err := svc.Content(ownerCtx(), promptReq("write it", c.scope))
			require.NoError(t, err)
			got := []string{}
			for _, s := range res.Sources {
				got = append(got, s.ID)
			}
			slices.Sort(got)
			assert.Equal(t, c.want, got)
		})
	}
}

func TestContent_RefusesEmptyAndEmptySelection(t *testing.T) {
	svc := contentService(t, &recordingModel{}, false)
	_, err := svc.Content(ownerCtx(), promptReq("x", content.Scope{}))
	require.Error(t, err)
	assert.True(t, errors.Is(err, content.ErrInvalid))

	_, err = svc.Content(ownerCtx(), promptReq("x", content.Scope{Tagged: "nothing-has-this"}))
	require.Error(t, err)
	assert.True(t, errors.Is(err, content.ErrNoObjects), "a scope that selects nothing is its own error: %v", err)

	_, err = svc.Content(ownerCtx(), promptReq("x", content.Scope{Tagged: "+"}))
	assert.True(t, errors.Is(err, content.ErrInvalid), "a malformed tag list is invalid")
	_, err = svc.Content(ownerCtx(), promptReq("x", content.Scope{Since: "April 1"}))
	assert.True(t, errors.Is(err, content.ErrInvalid), "a malformed date is invalid")
}

// Generated objects never feed back as source unless asked.
func TestContent_ExcludesGeneratedByDefault(t *testing.T) {
	m := &recordingModel{}
	svc := contentService(t, m, false)
	seedContent(t, svc,
		seed{id: "src", text: "real source", tags: []string{"ux"}},
		seed{id: "gen", text: "an earlier output", tags: []string{"ux"}, typ: "generated"},
	)
	res, err := svc.Content(ownerCtx(), promptReq("x", content.Scope{Tagged: "ux"}))
	require.NoError(t, err)
	require.Len(t, res.Sources, 1)
	assert.Equal(t, "src", res.Sources[0].ID)

	res, err = svc.Content(ownerCtx(), promptReq("x", content.Scope{Tagged: "ux"}, func(o *content.Options) { o.IncludeGenerated = true }))
	require.NoError(t, err)
	assert.Len(t, res.Sources, 2)
}

// A hosted content provider is never sent personal-class or encrypted
// objects; they are counted as dropped. A local provider is sent all
// the caller can read.
func TestContent_HostedProviderNeverSeesPersonalOrEncrypted(t *testing.T) {
	rows := []seed{
		{id: "pub", text: "PUBLIC-TEXT", tags: []string{"t"}},
		{id: "per", text: "PERSONAL-TEXT", tags: []string{"t"}, classes: []string{"personal"}},
		{id: "enc", text: "ENCRYPTED-TEXT", tags: []string{"t"}, encrypted: true},
		{id: "sealed", text: "ctxt:enc:v1:unreadable-without-the-key", tags: []string{"t"}, encrypted: true},
	}
	t.Run("hosted", func(t *testing.T) {
		m := &recordingModel{}
		svc := contentService(t, m, true)
		seedContent(t, svc, rows...)
		res, err := svc.Content(ownerCtx(), promptReq("x", content.Scope{Tagged: "t"}))
		require.NoError(t, err)
		assert.True(t, m.seen("PUBLIC-TEXT"))
		assert.False(t, m.seen("PERSONAL-TEXT"), "personal text reached a hosted model")
		assert.False(t, m.seen("ENCRYPTED-TEXT"), "encrypted text reached a hosted model")
		assert.False(t, m.seen("id=per"), "personal id reached a hosted model")
		assert.Equal(t, 1, res.Used)
		assert.Equal(t, 3, res.Dropped)
	})
	t.Run("hosted with owner allowance", func(t *testing.T) {
		m := &recordingModel{}
		svc := contentService(t, m, true, func(cp *providers.ContentProvider) { cp.AllowClasses = []string{"personal"} })
		seedContent(t, svc, rows...)
		_, err := svc.Content(ownerCtx(), promptReq("x", content.Scope{Tagged: "t"}))
		require.NoError(t, err)
		assert.True(t, m.seen("PERSONAL-TEXT"))
		assert.False(t, m.seen("ENCRYPTED-TEXT"), "allow_classes does not lift the encrypted drop")
		assert.False(t, m.seen("id=sealed"))
	})
	t.Run("local", func(t *testing.T) {
		m := &recordingModel{}
		svc := contentService(t, m, false)
		seedContent(t, svc, rows...)
		res, err := svc.Content(ownerCtx(), promptReq("x", content.Scope{Tagged: "t"}))
		require.NoError(t, err)
		assert.True(t, m.seen("PERSONAL-TEXT"))
		assert.True(t, m.seen("ENCRYPTED-TEXT"), "a local model reads what the caller can read")
		// no key provider here, so a sealed object cannot be read and is left out
		assert.False(t, m.seen("id=sealed"))
		assert.Equal(t, 3, res.Used)
		assert.Equal(t, 1, res.Dropped)
	})
}

// Named types still run with no usable model (degraded, deterministic);
// prompt mode fails; --no-llm is the listing.
func TestContent_NoUsableProvider(t *testing.T) {
	svc := newTestService(t) // no content provider wired
	seedContent(t, svc, seed{id: "s1", text: "some text", tags: []string{"ux"}})
	scope := content.Scope{Tagged: "ux"}

	res, err := svc.Content(ownerCtx(), content.Request{Mode: content.ModeType, Type: "brief", Scope: scope})
	require.NoError(t, err)
	assert.True(t, res.Degraded)
	assert.Contains(t, res.Body, "## s1")

	_, err = svc.Content(ownerCtx(), promptReq("into slides", scope))
	assert.True(t, errors.Is(err, content.ErrProviderUnavailable))

	stub := contentService(t, &recordingModel{}, false)
	seedContent(t, stub, seed{id: "s1", text: "some text", tags: []string{"ux"}})
	stub.contentProvider = providers.ContentProvider{LLM: providers.NewStubLLMProvider()}
	_, err = stub.Content(ownerCtx(), promptReq("into slides", scope))
	assert.True(t, errors.Is(err, content.ErrProviderUnavailable), "the stub is not a usable provider")
}

// Generation is the owner's: a restricted viewer, or none at all, is
// refused before anything is read.
func TestContent_OwnerOnly(t *testing.T) {
	m := &recordingModel{}
	svc := contentService(t, m, false)
	seedContent(t, svc, seed{id: "s1", text: "t", tags: []string{"ux"}})
	for name, ctx := range map[string]context.Context{
		"no viewer":   context.Background(),
		"zero viewer": sharing.WithViewer(context.Background(), sharing.Viewer{}),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := svc.Content(ctx, promptReq("x", content.Scope{Tagged: "ux"}))
			require.Error(t, err)
			assert.True(t, errors.Is(err, ErrContentOwnerOnly))
		})
	}
	assert.Empty(t, m.prompts)
}

func savedObject(t *testing.T, svc *Service, id string) *storage.KnowledgeObject {
	t.Helper()
	o, err := svc.store.Objects().Get(ownerCtx(), id)
	require.NoError(t, err)
	return o
}

// --save stores a private generated object: derives_from edges to the
// cited sources, the union of their classes, no sharing tag, and a repeat
// run reinforces instead of duplicating.
func TestContent_SaveIsPrivateLinkedAndIdempotent(t *testing.T) {
	m := &recordingModel{reply: func(p string) string {
		return `{"title":"A title","topics":[{"topic":"ux","justification":"it is about ux","refs":["s1"]}],"body":"Fact [ref:s1] and [ref:s2]."}`
	}}
	svc := contentService(t, m, false)
	seedContent(t, svc,
		seed{id: "s1", text: "first", tags: []string{"ux", "share:public"}, classes: []string{"personal"}},
		seed{id: "s2", text: "second", tags: []string{"ux"}, classes: []string{"financial"}},
		seed{id: "s3", text: "third, read but not cited", tags: []string{"ux"}},
	)
	req := promptReq("write it", content.Scope{Tagged: "ux"}, func(o *content.Options) { o.Save = true; o.Format = content.FormatJSON })
	res, err := svc.Content(ownerCtx(), req)
	require.NoError(t, err)
	require.NotEmpty(t, res.ObjectID)

	o := savedObject(t, svc, res.ObjectID)
	assert.Equal(t, "generated", o.Type)
	assert.Equal(t, "prompt", o.Subtype)
	assert.Equal(t, []string{"financial", "personal"}, o.Classes, "union of the cited sources' classes")
	assert.Empty(t, o.Tags, "no tag at all, sharing tags above all: the caller adds them")
	assert.Equal(t, "A title", o.Metadata["title"])
	assert.Equal(t, "prompt", o.Metadata["mode"])
	assert.Equal(t, "recording", o.Metadata["model"])
	assert.Contains(t, o.TextContent, "Fact [ref:s1]")

	edges, err := svc.store.Edges().ListFrom(ownerCtx(), "object", o.ID)
	require.NoError(t, err)
	var got []string
	for _, e := range edges {
		assert.Equal(t, storage.EdgeTypeDerivedFrom, e.EdgeType)
		got = append(got, e.ToID)
	}
	slices.Sort(got)
	assert.Equal(t, []string{"s1", "s2"}, got, "an edge per cited source, none to s3")

	// The same inputs again reinforce the one object.
	res2, err := svc.Content(ownerCtx(), req)
	require.NoError(t, err)
	assert.Equal(t, res.ObjectID, res2.ObjectID)
	again := savedObject(t, svc, res.ObjectID)
	assert.Equal(t, 1, again.ReinforcementCount)
	all, _, err := svc.store.Objects().List(ownerCtx(), storage.ObjectFilter{Type: "generated"})
	require.NoError(t, err)
	assert.Len(t, all, 1)

	// --new forces another.
	req.Options.New = true
	res3, err := svc.Content(ownerCtx(), req)
	require.NoError(t, err)
	assert.NotEqual(t, res.ObjectID, res3.ObjectID)

	// A changed source is a changed input.
	req.Options.New = false
	src := savedObject(t, svc, "s1")
	src.ContentHash = "changed"
	require.NoError(t, svc.store.Objects().Update(ownerCtx(), src))
	res4, err := svc.Content(ownerCtx(), req)
	require.NoError(t, err)
	assert.NotContains(t, []string{res.ObjectID, res3.ObjectID}, res4.ObjectID)
}

// Explicit tags are the caller's; the engine adds none.
func TestContent_SaveKeepsCallerTags(t *testing.T) {
	m := &recordingModel{}
	svc := contentService(t, m, false)
	seedContent(t, svc, seed{id: "s1", text: "first", tags: []string{"ux"}})
	req := promptReq("x", content.Scope{Tagged: "ux"}, func(o *content.Options) { o.Save = true; o.Tags = []string{"draft-review"} })
	res, err := svc.Content(ownerCtx(), req)
	require.NoError(t, err)
	o := savedObject(t, svc, res.ObjectID)
	require.Len(t, o.Tags, 1)
	assert.Equal(t, "draft-review", o.Tags[0].Label)
}

// A degraded listing is not a generation: it is not stored.
func TestContent_SaveRefusesDegraded(t *testing.T) {
	svc := newTestService(t)
	seedContent(t, svc, seed{id: "s1", text: "t", tags: []string{"ux"}})
	_, err := svc.Content(ownerCtx(), content.Request{
		Mode: content.ModeType, Type: "brief", Scope: content.Scope{Tagged: "ux"},
		Options: content.Options{Save: true},
	})
	assert.True(t, errors.Is(err, content.ErrProviderUnavailable))
}

func TestContent_ModelErrorIsNotInvalid(t *testing.T) {
	m := &recordingModel{err: fmt.Errorf("model exploded")}
	svc := contentService(t, m, false)
	seedContent(t, svc, seed{id: "s1", text: "t", tags: []string{"ux"}})
	_, err := svc.Content(ownerCtx(), promptReq("x", content.Scope{Tagged: "ux"}))
	require.Error(t, err)
	assert.False(t, errors.Is(err, content.ErrInvalid))

	// A named type that finds its model down still lists, and is not saved.
	req := content.Request{Mode: content.ModeType, Type: "brief", Scope: content.Scope{Tagged: "ux"}}
	res, err := svc.Content(ownerCtx(), req)
	require.NoError(t, err)
	assert.True(t, res.Degraded)
	req.Options.Save = true
	_, err = svc.Content(ownerCtx(), req)
	assert.True(t, errors.Is(err, content.ErrProviderUnavailable))
	all, _, _ := svc.store.Objects().List(ownerCtx(), storage.ObjectFilter{Type: "generated"})
	assert.Empty(t, all)
}
