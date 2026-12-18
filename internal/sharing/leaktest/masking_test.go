package leaktest

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/registry"
	"github.com/ideacrafterslabs/ctxt/internal/events"
	"github.com/ideacrafterslabs/ctxt/internal/projection"
	pb "github.com/ideacrafterslabs/ctxt/internal/server/grpc/pb"
	"github.com/ideacrafterslabs/ctxt/internal/service/servicetest"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/sharing/sharingtest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// Share-policy masking of visible text (ADR-080 §2 "redact", §5.4 span
// masking, §7 search). A policy that masks email, phone and address
// must show a viewer the masked form of every such value written in
// any text it sees (title, summary, body, sections, a highlight's
// quote, search snippets, MCP output, event payloads): "[email]",
// "[phone]", "[address]" in the category style, "s…@acme.com" for an
// email in the partial style. A category the policy reveals is shown
// as written. A contact field the policy does not project stays
// withheld everywhere.
//
// These tests state the requirement. The ones named "known gap" fail
// today: masking is not applied to visible text.

// The values written in the visible text.
const (
	maskEmail   = "sam.rivera@acme.com"
	maskPhone   = "+1 415 555 0134"
	maskAddress = "350 Mission Street, San Francisco, CA 94105"
	// maskEmailPartial is maskEmail in the partial style ADR-080 §2 and
	// sharing.RedactPartial name: first letter, an ellipsis, the domain.
	maskEmailPartial = "s…@acme.com"
	// maskTerm is the word the full-text cases search for: it sits next
	// to every value, so a snippet around it carries them.
	maskTerm = "zephyrine"
)

// Category tokens.
const (
	tokEmail   = "[email]"
	tokPhone   = "[phone]"
	tokAddress = "[address]"
)

// Seeded objects.
const (
	// maskNote is a note whose every text field carries the three
	// values; the masking policies below show every field of it.
	maskNote = "mask-note-kickoff"
	// maskContact is a work contact the colleague sees under the
	// colleagues-network template as is: its role and org carry the
	// values in visible text; its email, phone and address fields hold
	// other values the template does not project.
	maskContact = "mask-contact-dana"
	maskTag     = "masking"
)

// The maskContact's own contact details: not projected by the
// colleagues-network template, so withheld on every surface.
const (
	contactEmail   = "dana.okafor@globex.example"
	contactPhone   = "+44 20 7946 0958"
	contactAddress = "221B Baker Street, London"
)

// The masking principals: each under one policy over the masking note.
const (
	maskCategoryID = "prn_leak_mask_category"
	maskPartialID  = "prn_leak_mask_partial"
	maskRevealID   = "prn_leak_mask_reveal"
)

// maskPolicy shows every field of the masking note and redacts as the
// colleagues-network template does, with style and reveal as given.
func maskPolicy(name, style string, reveal ...string) sharing.Policy {
	tpl, ok := sharing.Template(sharing.TemplateColleagues)
	if !ok {
		panic("no colleagues-network template")
	}
	return sharing.Policy{
		Name:         name,
		Data:         "type==note;tag==" + maskTag,
		Fields:       map[string][]string{"*": {sharing.FieldAll}},
		Redact:       sharing.Redact{Mask: tpl.Redact.Mask, Reveal: reveal, Style: style},
		Capabilities: tpl.Capabilities,
	}
}

// maskingNote is the note every masking principal sees: the values in
// its title, summary, raw and cleaned body, a section, and a
// highlight's quote.
func maskingNote(at time.Time) *storage.KnowledgeObject {
	line := maskTerm + " kickoff: email " + maskEmail + ", call " + maskPhone + ", visit " + maskAddress + "."
	return &storage.KnowledgeObject{
		ID: maskNote, Type: "note", Status: storage.ObjectStatusActive,
		RawContent: line, TextContent: line, ContentHash: "sha256:" + maskNote,
		Metadata: map[string]any{
			"title":                "Kickoff with " + maskEmail + " at " + maskAddress,
			storage.MetadataAnchor: map[string]any{"exact": "write to " + maskEmail + " or call " + maskPhone},
		},
		Summaries: []string{"Sam (" + maskEmail + ", " + maskPhone + ") hosts the " + maskTerm + " kickoff at " + maskAddress + "."},
		Sections:  []storage.Section{{Title: "Logistics", Content: "Badge pickup at " + maskAddress + "; questions to " + maskEmail + " or " + maskPhone + ".", Order: 0}},
		Tags:      []storage.Tag{{Label: maskTag}},
		CreatedAt: at, UpdatedAt: at,
	}
}

// maskingContact is the work contact whose visible card text (role and
// org, both projected by the colleagues-network template) carries the
// three values.
func maskingContact(at time.Time) *storage.KnowledgeObject {
	o := &storage.KnowledgeObject{
		ID: maskContact, Type: projection.TypeContact, Status: storage.ObjectStatusActive,
		ContentHash: "sha256:" + maskContact, CreatedAt: at, UpdatedAt: at,
		Tags: []storage.Tag{{Label: "work"}},
		Metadata: map[string]any{
			"addressbook": "default", "name": "Dana Okafor " + maskTerm,
			"role": "Ops lead, desk " + maskPhone + ", mail " + maskEmail,
			"org":  "Globex, " + maskAddress, "city": "Lisbon",
			"email": contactEmail, "phone": contactPhone, "address": contactAddress,
		},
	}
	o.RawContent = projection.RenderContact(o, projection.ContactCardFields)
	return o
}

// maskFixture is the leak fixture plus the masking objects and
// principals.
type maskFixture struct {
	*Fixture
	category, partial, reveal Principal
}

// startMasking starts the leak fixture, seeds the masking note and
// contact, and the three masking principals.
func startMasking(t *testing.T, opts ...Option) *maskFixture {
	t.Helper()
	f := Start(t, storageutil.NewTestDriver(t), opts...)
	at := time.Date(2026, 10, 17, 9, 0, 0, 0, time.UTC)
	f.create(t, maskingNote(at))
	f.create(t, maskingContact(at))
	return &maskFixture{
		Fixture:  f,
		category: maskPrincipal(t, f, "mask-category", maskCategoryID, maskPolicy("mask-notes-category", sharing.RedactCategory)),
		partial:  maskPrincipal(t, f, "mask-partial", maskPartialID, maskPolicy("mask-notes-partial", sharing.RedactPartial)),
		reveal:   maskPrincipal(t, f, "mask-reveal", maskRevealID, maskPolicy("mask-notes-reveal-email", sharing.RedactCategory, "email")),
	}
}

// maskPrincipal creates a person granted policy alone, entitled to
// every namespace, with one key.
func maskPrincipal(t *testing.T, f *Fixture, name, id string, policy sharing.Policy) Principal {
	t.Helper()
	ctx := context.Background()
	driver := f.Server.Driver
	sharingtest.EnsurePrincipal(t, driver, id, storage.PrincipalKindPerson, authn.RoleReader)
	require.NoError(t, driver.Entitlements().Upsert(ctx, &storage.RegistryEntitlement{
		Kind: storage.EntitlementInbound, RegistryName: id, Plan: "inbound", Namespaces: []string{"*"}, FetchedAt: time.Now(),
	}))
	sharingtest.Grant(t, driver, policy, id)
	secret, _, err := authn.NewKeysOver(driver.Auth(), nil).Mint(ctx, authn.MintKey{PrincipalID: id, Name: "leaktest " + name})
	require.NoError(t, err)
	v, err := sharing.CompileFor(ctx, driver.Sharing(), id, "", time.Now())
	require.NoError(t, err)
	return Principal{Name: name, ID: id, Token: secret, viewer: v}
}

// maskRead is one surface a viewer reads object text from.
type maskRead struct {
	name string
	// releases reports whether the surface must answer the object at
	// all: a surface that does not, answers nothing to check.
	releases bool
	call     func(ctx context.Context, f *maskFixture, p Principal) (Result, error)
}

// mcpSearch calls the MCP search tool.
func mcpSearch(query, mode string) map[string]any {
	return map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "search", "arguments": map[string]any{"query": query, "mode": mode}}}
}

// maskReads lists the surfaces that answer object text for objectID:
// fetch by id, the listing, full-text find, the MCP search tool, the
// gRPC fetch and listing, and the event stream's raw_stored payload.
// The RSQL search is not among them: the colleagues-network
// capabilities do not open it (403 NOT_SHARED).
func maskReads(objectID string) []maskRead {
	httpRead := func(method, path string, body any) func(context.Context, *maskFixture, Principal) (Result, error) {
		return func(ctx context.Context, f *maskFixture, p Principal) (Result, error) {
			return f.HTTP(ctx, p, method, path, body)
		}
	}
	return []maskRead{
		{"GET /objects/{id}", true, httpRead(http.MethodGet, "/objects/"+objectID, nil)},
		{"GET /objects", true, httpRead(http.MethodGet, "/objects?limit=100", nil)},
		{"POST /find fts snippet", true, httpRead(http.MethodPost, "/find", map[string]any{"query": maskTerm, "mode": "fts", "limit": 20})},
		{"MCP search fts", true, httpRead(http.MethodPost, "/mcp/", mcpSearch(maskTerm, "fts"))},
		{"gRPC GetObject", true, func(ctx context.Context, f *maskFixture, p Principal) (Result, error) {
			return rpc(pb.NewQueryServiceClient(f.Conn).GetObject(f.RPCContext(ctx, p), &pb.GetObjectRequest{Id: objectID}))
		}},
		{"gRPC ListObjects", true, func(ctx context.Context, f *maskFixture, p Principal) (Result, error) {
			return rpc(pb.NewQueryServiceClient(f.Conn).ListObjects(f.RPCContext(ctx, p), &pb.ListObjectsRequest{Limit: 100}))
		}},
		{"GET /events raw_stored", true, func(ctx context.Context, f *maskFixture, p Principal) (Result, error) {
			return f.rawStoredEvent(ctx, p, objectID)
		}},
	}
}

// rawStoredEvent holds p's event stream open, records a raw_stored
// event for objectID in the outbox (as the analyze raw path does) and
// wakes the stream, and returns the frames p received: the payload of
// that event is the object as p reads it.
func (f *maskFixture) rawStoredEvent(ctx context.Context, p Principal, objectID string) (Result, error) {
	obj, err := f.Server.Driver.Objects().Get(sharing.WithViewer(ctx, sharing.Unrestricted), objectID)
	if err != nil {
		return Result{}, err
	}
	outbox := f.Server.Stack.Service.Outbox()
	if outbox == nil {
		return Result{}, errors.New("the instance keeps no event outbox")
	}
	sctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	go func() {
		// Let the stream connect at the outbox head first.
		select {
		case <-sctx.Done():
			return
		case <-time.After(300 * time.Millisecond):
		}
		ev := &storage.OutboxEvent{Topic: string(events.TopicObjectRawStored), Source: "leaktest", Origin: events.OriginAPI, ObjectID: objectID, Payload: obj, OccurredAt: time.Now().UTC()}
		if outbox.Append(sctx, ev) == nil {
			_ = events.Publish(sctx, f.Server.Stack.Service.Bus, ev)
		}
	}()
	return f.HTTP(sctx, p, http.MethodGet, "/events", nil)
}

// call runs read as p and returns the body and whether the surface is
// open to p, failing on a transport or server error, and on an open
// surface that must release the object but does not. A surface p's
// policy does not open (403 NOT_SHARED) shows nothing to mask.
func (f *maskFixture) call(t *testing.T, read maskRead, p Principal, objectID string) (string, bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), CallTimeout)
	defer cancel()
	r, err := read.call(ctx, f, p)
	require.NoError(t, err)
	require.False(t, r.ServerError(), "server error: %s", excerpt(r.Body))
	body := string(r.Body)
	t.Logf("HTTP %d, gRPC %s, %d bytes", r.Status, r.Code, len(r.Body))
	if r.Status == http.StatusForbidden && strings.Contains(body, "NOT_SHARED") {
		// The policy does not open this surface: nothing to mask.
		t.Logf("%s is closed to %s: %s", read.name, p.Name, excerpt(r.Body))
		return body, false
	}
	if read.releases {
		require.Contains(t, body, objectID, "%s must answer the object: %s", read.name, excerpt(r.Body))
	}
	return body, true
}

// assertMasked asserts body carries none of the raw values hidden and,
// on an open surface, each of the masked forms shown.
func assertMasked(t *testing.T, body string, open bool, hidden, shown []string) {
	t.Helper()
	for _, h := range hidden {
		assert.NotContains(t, body, h, "the raw value shows: the policy masks it")
	}
	if !open {
		return
	}
	for _, s := range shown {
		assert.Contains(t, body, s, "the masked form is missing")
	}
}

// Category style: a viewer under the colleagues-network redaction
// reads "[email]", "[phone]" and "[address]" wherever the note's text
// shows, and never the values.
func TestKnownGapMaskCategoryOnEveryReadPath(t *testing.T) {
	f := startMasking(t)
	for _, read := range maskReads(maskNote) {
		t.Run("known gap: "+read.name, func(t *testing.T) {
			body, open := f.call(t, read, f.category, maskNote)
			assertMasked(t, body, open, []string{maskEmail, maskPhone, maskAddress}, []string{tokEmail, tokPhone, tokAddress})
		})
	}
}

// Partial style: the email shows as "s…@acme.com"; the phone and the
// address, for which no partial form is defined, never show raw.
func TestKnownGapMaskPartialOnEveryReadPath(t *testing.T) {
	f := startMasking(t)
	for _, read := range maskReads(maskNote) {
		t.Run("known gap: "+read.name, func(t *testing.T) {
			body, open := f.call(t, read, f.partial, maskNote)
			assertMasked(t, body, open, []string{maskEmail, maskPhone, maskAddress}, []string{maskEmailPartial})
		})
	}
}

// Reveal overrides Mask for its category: the email shows as written,
// the phone and address stay masked.
func TestKnownGapRevealOverridesMaskOnEveryReadPath(t *testing.T) {
	f := startMasking(t)
	for _, read := range maskReads(maskNote) {
		t.Run("known gap: "+read.name, func(t *testing.T) {
			body, open := f.call(t, read, f.reveal, maskNote)
			assertMasked(t, body, open, []string{maskPhone, maskAddress}, []string{maskEmail, tokPhone, tokAddress})
			assert.NotContains(t, body, tokEmail, "a revealed category is not masked")
		})
	}
}

// The colleagues-network template as installed: the colleague reads
// the contact's card, whose role and org text carry the values, with
// those values masked.
func TestKnownGapColleagueContactTextMasked(t *testing.T) {
	f := startMasking(t)
	for _, read := range maskReads(maskContact) {
		t.Run("known gap: "+read.name, func(t *testing.T) {
			body, open := f.call(t, read, f.Colleague(), maskContact)
			assertMasked(t, body, open, []string{maskEmail, maskPhone, maskAddress}, []string{tokEmail, tokPhone, tokAddress})
		})
	}
}

// Field withholding: the contact's email, phone and address fields are
// not in the template's contact fields, so the colleague never reads
// them, on any surface.
func TestColleagueContactDetailsWithheldOnEveryReadPath(t *testing.T) {
	f := startMasking(t)
	reads := append(maskReads(maskContact), maskRead{"GET /search rsql", false, func(ctx context.Context, f *maskFixture, p Principal) (Result, error) {
		return f.HTTP(ctx, p, http.MethodGet, "/search?q=type==contact", nil)
	}})
	for _, read := range reads {
		t.Run(read.name, func(t *testing.T) {
			body, _ := f.call(t, read, f.Colleague(), maskContact)
			for _, v := range []string{contactEmail, contactPhone, contactAddress} {
				assert.NotContains(t, body, v, "a contact field outside the policy's fields shows")
			}
		})
	}
}

// findIDs posts a full-text find for query as p and returns the ids
// answered.
func findIDs(t *testing.T, f *Fixture, p Principal, query string) []string {
	t.Helper()
	r, err := f.HTTP(context.Background(), p, http.MethodPost, "/find", map[string]any{"query": query, "mode": "fts", "limit": 20})
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, r.Status, "%s", excerpt(r.Body))
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		Objects []struct {
			ID string `json:"id"`
		} `json:"objects"`
	}
	require.NoError(t, json.Unmarshal(r.Body, &out), "%s", excerpt(r.Body))
	var ids []string
	for _, d := range out.Data {
		ids = append(ids, d.ID)
	}
	for _, d := range out.Objects {
		ids = append(ids, d.ID)
	}
	return ids
}

// A masked value is not a search term (ADR-080 §7): searching for the
// full email finds nothing for a viewer whose policy masks email, and
// finds the note for one that reveals it.
func TestKnownGapMaskedValueIsNotSearchable(t *testing.T) {
	f := startMasking(t)
	// The note is reachable by full text at all: the masked index
	// carries it.
	require.Contains(t, findIDs(t, f.Fixture, f.category, maskTerm), maskNote)

	t.Run("known gap: masked email finds nothing", func(t *testing.T) {
		assert.NotContains(t, findIDs(t, f.Fixture, f.category, `"`+maskEmail+`"`), maskNote)
	})
	t.Run("known gap: masked phone finds nothing", func(t *testing.T) {
		assert.NotContains(t, findIDs(t, f.Fixture, f.category, `"`+maskPhone+`"`), maskNote)
	})
	t.Run("revealed email finds the note", func(t *testing.T) {
		assert.Contains(t, findIDs(t, f.Fixture, f.reveal, `"`+maskEmail+`"`), maskNote)
	})
}

// Vector and hybrid snippets: with an embedding model and the note's
// raw and masked vectors indexed, the semantic surfaces show the
// masked form too.
func TestKnownGapMaskCategoryOnVectorSnippets(t *testing.T) {
	srv, _ := servicetest.FakeOllama(t)
	f := startMasking(t, WithEmbeddingHTTPClient(toServer(t, srv.URL)))
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	drv := f.Server.Driver
	models, err := registry.ForDriver(drv)
	require.NoError(t, err)
	m := registry.Model{
		ModelID: servicetest.ModelID, Provider: "ollama", Dimension: len(servicetest.QueryVector),
		ConfigJSON: `{"backend":"ollama","model":"fixture-embed","endpoint":"` + srv.URL + `"}`,
	}
	require.NoError(t, models.Register(ctx, m, true))
	require.NoError(t, drv.Embeddings().EnsureIndex(ctx, embeddings.SpecFor(m)))
	note, err := drv.Objects().Get(ctx, maskNote)
	require.NoError(t, err)
	require.NoError(t, drv.Embeddings().Put(ctx, maskNote, []storage.ObjectVector{
		{ModelID: m.ModelID, Vector: servicetest.QueryVector, Text: projection.EmbeddingText(note), Variant: storage.EmbeddingVariantRaw},
		{ModelID: m.ModelID, Vector: servicetest.QueryVector, Text: projection.MaskedEmbeddingText(note), Variant: storage.EmbeddingVariantMasked},
	}))

	httpRead := func(path string, body any) func(context.Context, *maskFixture, Principal) (Result, error) {
		return func(ctx context.Context, f *maskFixture, p Principal) (Result, error) {
			return f.HTTP(ctx, p, http.MethodPost, path, body)
		}
	}
	reads := []maskRead{
		{"POST /find vector snippet", true, httpRead("/find", map[string]any{"query": "kickoff logistics", "mode": "vector", "limit": 20})},
		{"POST /find hybrid snippet", true, httpRead("/find", map[string]any{"query": "kickoff logistics", "mode": "hybrid", "limit": 20})},
		{"MCP search vector", true, httpRead("/mcp/", mcpSearch("kickoff logistics", "vector"))},
	}
	for _, read := range reads {
		t.Run("known gap: "+read.name, func(t *testing.T) {
			body, open := f.call(t, read, f.category, maskNote)
			if mode := executedMode(body); mode != "" {
				t.Logf("executed_mode %s", mode)
			}
			assertMasked(t, body, open, []string{maskEmail, maskPhone, maskAddress}, []string{tokEmail, tokPhone, tokAddress})
		})
	}
}

// executedMode returns the executed_mode a find or MCP search answer
// names, when it names one.
func executedMode(body string) string {
	const key = `executed_mode`
	i := strings.Index(body, key)
	if i < 0 {
		return ""
	}
	rest := strings.TrimLeft(body[i+len(key):], `\":`)
	if j := strings.IndexAny(rest, `\",}`); j > 0 {
		return rest[:j]
	}
	return ""
}
