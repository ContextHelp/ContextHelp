package leaktest

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/embeddingtest"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/registry"
	"github.com/ideacrafterslabs/ctxt/internal/events"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/projection"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	pb "github.com/ideacrafterslabs/ctxt/internal/server/grpc/pb"
	"github.com/ideacrafterslabs/ctxt/internal/service/servicetest"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/sharing/sharingtest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/sqlite"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// Share-policy masking of visible text (ADR-080 §2 "redact", §5.4 span
// masking, §7 search). A policy that masks email, phone and ip must
// show a viewer the masked form of every such value written in any
// text it sees (title, summary, body, sections, a highlight's quote,
// search snippets, MCP output, event payloads): "[email]", "[phone]",
// "[ip]" in the category style, "s…@acme.com" for an email in the
// partial style (a phone number and an IP address have no partial form
// and show as the category). A category the policy reveals is shown as
// written. A contact field the policy does not project stays withheld
// everywhere. A postal address has no reliable detection rule, so a
// policy may not name it.

// The values written in the visible text.
const (
	maskEmail = "sam.rivera@acme.com"
	maskPhone = "+1 415 555 0134"
	maskIP    = "203.0.113.7"
	// maskEmailPartial is maskEmail in the partial style ADR-080 §2 and
	// sharing.RedactPartial name: first letter, an ellipsis, the domain.
	maskEmailPartial = "s…@acme.com"
	// maskTerm is the word the full-text cases search for: it sits next
	// to every value, so a snippet around it carries them.
	maskTerm = "zephyrine"
)

// Category tokens.
const (
	tokEmail = "[email]"
	tokPhone = "[phone]"
	tokIP    = "[ip]"
)

// Seeded objects.
const (
	// maskNote is a note whose every text field carries the three
	// values; the masking policies below show every field of it.
	maskNote = "mask-note-kickoff"
	// maskContact is a work contact the colleague sees under the
	// colleagues-network template as is: its role and org carry an
	// email and a phone number in visible text; its email, phone and
	// address fields hold other values the template does not project.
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

// maskPolicy shows every field of the masking note, masks email, phone
// and ip with style and reveal as given, and opens what the
// colleagues-network template opens.
func maskPolicy(name, style string, reveal ...string) sharing.Policy {
	tpl, ok := sharing.Template(sharing.TemplateColleagues)
	if !ok {
		panic("no colleagues-network template")
	}
	return sharing.Policy{
		Name:         name,
		Data:         "type==note;tag==" + maskTag,
		Fields:       map[string][]string{"*": {sharing.FieldAll}},
		Redact:       sharing.Redact{Mask: []string{"email", "phone", "ip"}, Reveal: reveal, Style: style},
		Capabilities: tpl.Capabilities,
	}
}

// maskingNote is the note every masking principal sees: the values in
// its title, summary, raw and cleaned body, a section, and a
// highlight's quote.
func maskingNote(at time.Time) *storage.KnowledgeObject {
	line := maskTerm + " kickoff: email " + maskEmail + ", call " + maskPhone + ", host " + maskIP + "."
	return &storage.KnowledgeObject{
		ID: maskNote, Type: "note", Status: storage.ObjectStatusActive,
		RawContent: line, TextContent: line, ContentHash: "sha256:" + maskNote,
		Metadata: map[string]any{
			"title":                "Kickoff with " + maskEmail + " on " + maskIP,
			storage.MetadataAnchor: map[string]any{"exact": "write to " + maskEmail + " or call " + maskPhone},
		},
		Summaries: []string{"Sam (" + maskEmail + ", " + maskPhone + ") hosts the " + maskTerm + " kickoff on " + maskIP + "."},
		Sections:  []storage.Section{{Title: "Logistics", Content: "Badge pickup at " + maskIP + "; questions to " + maskEmail + " or " + maskPhone + ".", Order: 0}},
		Tags:      []storage.Tag{{Label: maskTag}},
		CreatedAt: at, UpdatedAt: at,
	}
}

// maskingContact is the work contact whose visible card text (role and
// org, both projected by the colleagues-network template) carries an
// email and a phone number.
func maskingContact(at time.Time) *storage.KnowledgeObject {
	o := &storage.KnowledgeObject{
		ID: maskContact, Type: projection.TypeContact, Status: storage.ObjectStatusActive,
		ContentHash: "sha256:" + maskContact, CreatedAt: at, UpdatedAt: at,
		Tags: []storage.Tag{{Label: "work"}},
		Metadata: map[string]any{
			"addressbook": "default", "name": "Dana Okafor " + maskTerm,
			"role": "Ops lead, desk " + maskPhone,
			"org":  "Globex, mail " + maskEmail, "city": "Lisbon",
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

// Category style: a viewer whose policy masks email, phone and ip
// reads "[email]", "[phone]" and "[ip]" wherever the note's text shows,
// and never the values.
func TestMaskCategoryOnEveryReadPath(t *testing.T) {
	f := startMasking(t)
	for _, read := range maskReads(maskNote) {
		t.Run(read.name, func(t *testing.T) {
			body, open := f.call(t, read, f.category, maskNote)
			assertMasked(t, body, open, []string{maskEmail, maskPhone, maskIP}, []string{tokEmail, tokPhone, tokIP})
		})
	}
}

// Partial style: the email shows as "s…@acme.com"; the phone and the
// IP address have no partial form and show as the category.
func TestMaskPartialOnEveryReadPath(t *testing.T) {
	f := startMasking(t)
	for _, read := range maskReads(maskNote) {
		t.Run(read.name, func(t *testing.T) {
			body, open := f.call(t, read, f.partial, maskNote)
			assertMasked(t, body, open, []string{maskEmail, maskPhone, maskIP}, []string{maskEmailPartial, tokPhone, tokIP})
			assert.NotContains(t, body, tokEmail, "an email in the partial style keeps its domain")
		})
	}
}

// Reveal overrides Mask for its category: the email shows as written,
// the phone and the IP address stay masked.
func TestRevealOverridesMaskOnEveryReadPath(t *testing.T) {
	f := startMasking(t)
	for _, read := range maskReads(maskNote) {
		t.Run(read.name, func(t *testing.T) {
			body, open := f.call(t, read, f.reveal, maskNote)
			assertMasked(t, body, open, []string{maskPhone, maskIP}, []string{maskEmail, tokPhone, tokIP})
			assert.NotContains(t, body, tokEmail, "a revealed category is not masked")
		})
	}
}

// The colleagues-network template as installed: the colleague reads
// the contact's card, whose role and org text carry an email and a
// phone number, with those values masked.
func TestColleagueContactTextMasked(t *testing.T) {
	f := startMasking(t)
	for _, read := range maskReads(maskContact) {
		t.Run(read.name, func(t *testing.T) {
			body, open := f.call(t, read, f.Colleague(), maskContact)
			assertMasked(t, body, open, []string{maskEmail, maskPhone}, []string{tokEmail, tokPhone})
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
// full email, the phone number or the IP address finds nothing for a
// viewer whose policy masks them, and searching for the email finds
// the note for one that reveals it.
func TestMaskedValueIsNotSearchable(t *testing.T) {
	f := startMasking(t)
	// The note is reachable by full text at all: the masked index
	// carries it.
	require.Contains(t, findIDs(t, f.Fixture, f.category, maskTerm), maskNote)

	t.Run("masked email finds nothing", func(t *testing.T) {
		assert.NotContains(t, findIDs(t, f.Fixture, f.category, `"`+maskEmail+`"`), maskNote)
		assert.NotContains(t, findIDs(t, f.Fixture, f.category, "rivera"), maskNote, "a part of the masked email is no search term either")
	})
	t.Run("masked phone finds nothing", func(t *testing.T) {
		assert.NotContains(t, findIDs(t, f.Fixture, f.category, `"`+maskPhone+`"`), maskNote)
	})
	t.Run("masked ip finds nothing", func(t *testing.T) {
		assert.NotContains(t, findIDs(t, f.Fixture, f.category, `"`+maskIP+`"`), maskNote)
	})
	t.Run("revealed email finds the note", func(t *testing.T) {
		assert.Contains(t, findIDs(t, f.Fixture, f.reveal, `"`+maskEmail+`"`), maskNote)
	})
	t.Run("a revealed email does not open the masked phone", func(t *testing.T) {
		assert.NotContains(t, findIDs(t, f.Fixture, f.reveal, `"`+maskPhone+`"`), maskNote)
	})
}

// Vector and hybrid snippets: with an embedding model and the note's
// raw and masked vectors indexed, the semantic surfaces show the
// masked form too. Both vectors sit at the query, so this checks the
// text answered, not the ranking: that is
// TestMaskedVectorFromRawTextNotRankedAfterUpgrade.
func TestMaskCategoryOnVectorSnippets(t *testing.T) {
	f := startMaskingWithVectors(t)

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
		t.Run(read.name, func(t *testing.T) {
			body, open := f.call(t, read, f.category, maskNote)
			if mode := executedMode(body); mode != "" {
				t.Logf("executed_mode %s", mode)
			}
			assertMasked(t, body, open, []string{maskEmail, maskPhone, maskIP}, []string{tokEmail, tokPhone, tokIP})
		})
	}
}

// startMaskingWithVectors starts the masking fixture with a default
// embedding model, served by a fake provider that embeds every query as
// servicetest.QueryVector, and the masking note's raw and masked
// vectors indexed at that vector: every vector or hybrid search
// answers the note, whatever its query.
func startMaskingWithVectors(t *testing.T) *maskFixture {
	t.Helper()
	srv, _ := servicetest.FakeOllama(t)
	f := startMasking(t, WithEmbeddingHTTPClient(toServer(t, srv.URL)))
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	drv := f.Server.Driver
	m := registerFakeModel(t, drv, srv.URL)
	note, err := drv.Objects().Get(ctx, maskNote)
	require.NoError(t, err)
	require.NoError(t, drv.Embeddings().Put(ctx, maskNote, []storage.ObjectVector{
		{ModelID: m.ModelID, Vector: servicetest.QueryVector, Text: projection.EmbeddingText(note), Variant: storage.EmbeddingVariantRaw},
		{ModelID: m.ModelID, Vector: servicetest.QueryVector, Text: projection.MaskedEmbeddingText(note), Variant: storage.EmbeddingVariantMasked},
	}))
	return f
}

// registerFakeModel registers the fake provider at endpoint as drv's
// default embedding model and builds its index.
func registerFakeModel(t *testing.T, drv storage.StorageDriver, endpoint string) registry.Model {
	t.Helper()
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	models, err := registry.ForDriver(drv)
	require.NoError(t, err)
	m := registry.Model{
		ModelID: servicetest.ModelID, Provider: "ollama", Dimension: len(servicetest.QueryVector),
		ConfigJSON: `{"backend":"ollama","model":"fixture-embed","endpoint":"` + endpoint + `"}`,
	}
	require.NoError(t, models.Register(ctx, m, true))
	require.NoError(t, drv.Embeddings().EnsureIndex(ctx, embeddings.SpecFor(m)))
	return m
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

// A postal address has no reliable detection rule: a policy that masks
// or reveals "address" is refused with an error naming it, rather than
// accepted and left unmasked, and the colleagues-network template does
// not name it.
func TestAddressRefusedInMaskAndReveal(t *testing.T) {
	for name, r := range map[string]sharing.Redact{
		"mask":   {Mask: []string{"email", "address"}},
		"reveal": {Mask: []string{"email"}, Reveal: []string{"address"}},
	} {
		t.Run(name, func(t *testing.T) {
			p := maskPolicy("mask-address-"+name, sharing.RedactCategory)
			p.Redact = r
			err := p.Validate()
			require.Error(t, err)
			assert.Contains(t, err.Error(), "redact."+name)
			assert.Contains(t, err.Error(), `"address"`)
			assert.Contains(t, err.Error(), "postal address")
		})
	}
	t.Run("yaml", func(t *testing.T) {
		_, err := sharing.ParsePolicy([]byte("name: mask-address\ndata: type==note\nredact:\n  mask: [address]\n"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), `"address"`)
	})
	t.Run("colleagues-network template", func(t *testing.T) {
		tpl, ok := sharing.Template(sharing.TemplateColleagues)
		require.True(t, ok)
		assert.NotContains(t, tpl.Redact.Mask, "address")
		assert.NotContains(t, tpl.Redact.Reveal, "address")
		require.NoError(t, tpl.Validate())
	})
}

// A masked value is no RSQL full-text term either: a viewer whose
// policy opens RSQL search and masks email and phone finds nothing
// with similar== on a part of either, and finds the note on the text
// around them.
func TestMaskedValueIsNotAnRSQLSimilarTerm(t *testing.T) {
	f := startMasking(t)
	p := maskPolicy("mask-notes-rsql", sharing.RedactCategory)
	p.Capabilities.Search = append(p.Capabilities.Search, sharing.SearchRSQL)
	rsql := maskPrincipal(t, f.Fixture, "mask-rsql", "prn_leak_mask_rsql", p)
	search := func(q string) string {
		t.Helper()
		r, err := f.HTTP(context.Background(), rsql, http.MethodGet, "/search?q="+url.QueryEscape(q), nil)
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, r.Status, "%s", excerpt(r.Body))
		return string(r.Body)
	}
	assert.Contains(t, search(`similar==`+maskTerm), maskNote, "the text around the value is a term")
	assert.NotContains(t, search(`similar==rivera`), maskNote, "a part of the masked email is no term")
	assert.NotContains(t, search(`similar==0134`), maskNote, "a part of the masked phone is no term")
}

// Values written only in a metadata map: a section's metadata, an
// intra-object graph edge's metadata.
const (
	metaEmail = "lee.park@acme.com"
	metaPhone = "+1 415 555 0177"
	metaIP    = "198.51.100.23"
	// maskSectionMeta is a note whose one section carries the values in
	// its metadata alone; maskEdgeMeta a note whose graph edge does.
	maskSectionMeta = "mask-note-section-meta"
	maskEdgeMeta    = "mask-note-edge-meta"
)

// metadataMaskNotes are the notes whose masked values sit only in a
// section's or a graph edge's metadata.
func metadataMaskNotes(at time.Time) []*storage.KnowledgeObject {
	line := maskTerm + " offsite planning."
	section := &storage.KnowledgeObject{
		ID: maskSectionMeta, Type: "note", Status: storage.ObjectStatusActive,
		RawContent: line, TextContent: line, ContentHash: "sha256:" + maskSectionMeta,
		Sections: []storage.Section{{Title: "Venue", Content: "Room booked.", Order: 0, Metadata: map[string]any{
			"contact": "ask " + metaEmail, "nested": map[string]any{"phone": metaPhone, "hosts": []any{metaIP}},
		}}},
		Tags:      []storage.Tag{{Label: maskTag}},
		CreatedAt: at, UpdatedAt: at,
	}
	from := storage.NewNodeID(maskEdgeMeta, storage.NodeTypeSection, 0)
	to := storage.NewNodeID(maskEdgeMeta, storage.NodeTypeSection, 1)
	edge := &storage.KnowledgeObject{
		ID: maskEdgeMeta, Type: "note", Status: storage.ObjectStatusActive,
		RawContent: line, TextContent: line, ContentHash: "sha256:" + maskEdgeMeta,
		Graph: &storage.ObjectGraph{
			Nodes: []storage.GraphNode{
				{ID: from, NodeType: storage.NodeTypeSection, Content: maskTerm + " agenda", Order: 0},
				{ID: to, NodeType: storage.NodeTypeSection, Content: "travel", Order: 1},
			},
			Edges: []storage.GraphEdge{{ID: from + "->" + to, FromID: from, ToID: to, EdgeType: storage.EdgeTypeReferences, Metadata: map[string]any{
				"why": "booked by " + metaEmail, "nested": map[string]any{"phone": metaPhone, "hosts": []any{metaIP}},
			}}},
		},
		Tags:      []storage.Tag{{Label: maskTag}},
		CreatedAt: at, UpdatedAt: at,
	}
	return []*storage.KnowledgeObject{section, edge}
}

// A masked value written only in a section's metadata or in a graph
// edge's metadata is masked like one in any other visible text: the
// viewer reads the category, never the value.
func TestMaskCategoryInSectionAndEdgeMetadata(t *testing.T) {
	f := startMasking(t)
	at := time.Date(2026, 10, 17, 9, 0, 0, 0, time.UTC)
	for _, o := range metadataMaskNotes(at) {
		f.create(t, o)
	}
	for _, id := range []string{maskSectionMeta, maskEdgeMeta} {
		for _, read := range maskReads(id) {
			t.Run(id+"/"+read.name, func(t *testing.T) {
				body, _ := f.call(t, read, f.category, id)
				assertMasked(t, body, false, []string{metaEmail, metaPhone, metaIP}, nil)
			})
		}
		t.Run(id+"/GET /objects/{id} shows the category", func(t *testing.T) {
			body, open := f.call(t, maskReads(id)[0], f.category, id)
			assertMasked(t, body, open, []string{metaEmail, metaPhone, metaIP}, []string{tokEmail, tokPhone, tokIP})
		})
	}
}

// A guessed value in the query answers alike whether or not a released
// object holds it: vector and hybrid searches answer objects without
// matching any term, so a response that changed with the guess (a
// refusal, a rewritten echo) would confirm what the viewer's policy
// masks. The query is the viewer's own input and comes back as sent.
// A phone number glued to other characters is no value the detection
// rules find in the query, yet it holds the masked value whole.
func TestGuessedMaskedValueAnswersAlike(t *testing.T) {
	f := startMaskingWithVectors(t)
	guesses := []struct{ name, present, absent string }{
		{"email", maskEmail, "kim.ortiz@acme.com"},
		{"glued phone", "x" + maskPhone + "x", "x+1 415 555 0199x"},
	}
	type surface struct {
		name string
		call func(ctx context.Context, query string) (Result, error)
	}
	var surfaces []surface
	for _, mode := range []string{"vector", "hybrid"} {
		surfaces = append(surfaces,
			surface{"POST /find " + mode, func(ctx context.Context, q string) (Result, error) {
				return f.HTTP(ctx, f.category, http.MethodPost, "/find", map[string]any{"query": q, "mode": mode, "limit": 20})
			}},
			surface{"MCP search " + mode, func(ctx context.Context, q string) (Result, error) {
				return f.HTTP(ctx, f.category, http.MethodPost, "/mcp/", mcpSearch(q, mode))
			}},
		)
	}
	for _, s := range surfaces {
		for _, g := range guesses {
			t.Run(s.name+"/"+g.name, func(t *testing.T) {
				answer := func(q string) (int, string) {
					t.Helper()
					ctx, cancel := context.WithTimeout(context.Background(), CallTimeout)
					defer cancel()
					r, err := s.call(ctx, q)
					require.NoError(t, err)
					t.Logf("%q: HTTP %d, %d bytes", q, r.Status, len(r.Body))
					require.Equal(t, http.StatusOK, r.Status, "%s", excerpt(r.Body))
					assert.Contains(t, string(r.Body), maskNote, "the search answers the note either way")
					return r.Status, queryEcho(t, r.Body)
				}
				presentStatus, presentEcho := answer(g.present)
				absentStatus, absentEcho := answer(g.absent)
				assert.Equal(t, absentStatus, presentStatus, "the status tells a held value from one not held")
				assert.Equal(t, g.present, presentEcho, "the echo of a held value is rewritten")
				assert.Equal(t, g.absent, absentEcho)
			})
		}
	}
}

// queryEcho returns the query a find answer, or the MCP search tool's
// answer inside a tools/call result, echoes.
func queryEcho(t *testing.T, body []byte) string {
	t.Helper()
	var out struct {
		Query  *string `json:"query"`
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal(body, &out), "%s", excerpt(body))
	if out.Query != nil {
		return *out.Query
	}
	require.NotEmpty(t, out.Result.Content, "no query echo: %s", excerpt(body))
	var inner struct {
		Query string `json:"query"`
	}
	require.NoError(t, json.Unmarshal([]byte(out.Result.Content[0].Text), &inner), "%s", excerpt(body))
	return inner.Query
}

// The notes of the upgrade case: the same text, one with the masked
// email in it.
const (
	upgradeWithEmail = "mask-note-upgrade-email"
	upgradeNoEmail   = "mask-note-upgrade-plain"
)

// A database embedded before masked text lost its PII values holds
// masked vectors built from the raw text. After the upgrade, a
// restricted vector or hybrid query for the email does not rank the
// note holding it above an otherwise identical note without it: the
// upgrade drops the vectors embedded from the raw text, so the note
// has none until the embeddings backfill re-embeds it.
func TestMaskedVectorFromRawTextNotRankedAfterUpgrade(t *testing.T) {
	srv, _ := servicetest.FakeOllama(t)
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	path := filepath.Join(t.TempDir(), "upgrade.db")
	blobs := storageutil.NewTestBlobStore(t)

	// The database as the upgrade finds it.
	old, err := sqlite.New(path, blobs)
	require.NoError(t, err)
	require.NoError(t, old.Init(ctx))
	at := time.Date(2026, 10, 17, 9, 0, 0, 0, time.UTC)
	note := func(id, line string) *storage.KnowledgeObject {
		return &storage.KnowledgeObject{
			ID: id, Type: "note", Status: storage.ObjectStatusActive,
			RawContent: line, TextContent: line, ContentHash: "sha256:" + id,
			Tags: []storage.Tag{{Label: maskTag}}, CreatedAt: at, UpdatedAt: at,
		}
	}
	withEmail := note(upgradeWithEmail, maskTerm+" venue questions to "+maskEmail+" before friday.")
	noEmail := note(upgradeNoEmail, maskTerm+" venue questions to sam before friday.")
	require.NoError(t, old.Objects().Create(ctx, withEmail))
	require.NoError(t, old.Objects().Create(ctx, noEmail))
	m := registerFakeModel(t, old, srv.URL)
	// The masked vector was embedded from the raw text: it sits where
	// the query for the email lands.
	require.NoError(t, old.Embeddings().Put(ctx, upgradeWithEmail, []storage.ObjectVector{
		{ModelID: m.ModelID, Vector: servicetest.QueryVector, Text: projection.EmbeddingText(withEmail), Variant: storage.EmbeddingVariantRaw},
		{ModelID: m.ModelID, Vector: servicetest.QueryVector, Text: projection.EmbeddingText(withEmail), Variant: storage.EmbeddingVariantMasked},
	}))
	require.NoError(t, old.Embeddings().Put(ctx, upgradeNoEmail, []storage.ObjectVector{
		{ModelID: m.ModelID, Vector: servicetest.NearVector, Text: projection.EmbeddingText(noEmail), Variant: storage.EmbeddingVariantRaw},
	}))
	require.NoError(t, old.Close(ctx))
	unmaskStoredIndex(t, path)

	// The upgrade.
	d, err := sqlite.New(path, blobs)
	require.NoError(t, err)
	require.NoError(t, d.Init(ctx))
	t.Cleanup(func() { _ = d.Close(context.Background()) })
	require.Equal(t, maskEmail, storedPII(t, path, upgradeWithEmail),
		"the masked-index upgrade did not run again")

	f := Start(t, d, WithEmbeddingHTTPClient(toServer(t, srv.URL)))
	p := maskPrincipal(t, f, "mask-upgrade", "prn_leak_mask_upgrade", maskPolicy("mask-notes-upgrade", sharing.RedactCategory))
	assertEmailNotRankedAboveTwin(t, f, p, upgradeWithEmail, upgradeNoEmail)
}

// assertEmailNotRankedAboveTwin runs a vector and a hybrid find for
// maskEmail as p and checks that the vector leg answers plain, and does
// not rank withEmail, the same text holding the email, above it.
func assertEmailNotRankedAboveTwin(t *testing.T, f *Fixture, p Principal, withEmail, plain string) {
	t.Helper()
	for _, mode := range []string{"vector", "hybrid"} {
		t.Run(mode, func(t *testing.T) {
			r, err := f.HTTP(context.Background(), p, http.MethodPost, "/find", map[string]any{"query": maskEmail, "mode": mode, "limit": 20})
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, r.Status, "%s", excerpt(r.Body))
			var out struct {
				Objects []struct {
					ID string `json:"id"`
				} `json:"objects"`
			}
			require.NoError(t, json.Unmarshal(r.Body, &out))
			rank := map[string]int{}
			for i, o := range out.Objects {
				rank[o.ID] = i + 1
			}
			t.Logf("ranks: %v (executed_mode %s)", rank, executedMode(string(r.Body)))
			require.NotZero(t, rank[plain], "the vector leg answers the plain note: %s", excerpt(r.Body))
			if rank[withEmail] != 0 {
				assert.Greater(t, rank[withEmail], rank[plain], "the note holding the email ranks above its plain twin")
			}
		})
	}
}

// The notes of the raw-vector-only case: the same text, one with the
// masked email in it.
const (
	rawOnlyWithEmail = "mask-note-raw-only-email"
	rawOnlyNoEmail   = "mask-note-raw-only-plain"
)

// emailEmbedder embeds a text holding maskEmail at
// servicetest.QueryVector, where every query lands, and any other text
// at servicetest.NearVector. With failMasked it fails on the masked
// text, which holds the email's category token instead.
type emailEmbedder struct{ failMasked bool }

func (e emailEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	switch {
	case strings.Contains(text, maskEmail):
		return servicetest.QueryVector, nil
	case e.failMasked && strings.Contains(text, tokEmail):
		return nil, errors.New("embedding provider unavailable")
	default:
		return servicetest.NearVector, nil
	}
}
func (emailEmbedder) Dimensions() int { return len(servicetest.QueryVector) }
func (emailEmbedder) Name() string    { return "email-fixture" }

// emailEmbedderResolver hands every model an emailEmbedder.
type emailEmbedderResolver struct {
	embeddings.ProviderResolver
	p emailEmbedder
}

func (r emailEmbedderResolver) ForModel(context.Context, registry.Model) (providers.EmbeddingProvider, error) {
	return r.p, nil
}

// An object whose text holds a masked value, left with its raw vector
// only, is not ranked by that vector for a restricted viewer: a vector
// or hybrid query for the email does not rank it above an otherwise
// identical note without it. Two ways leave it so: the masked embed
// fails while the raw one works, or the object was embedded while the
// instance did not share, when no masked vector is written, and is
// shared afterwards.
func TestRawOnlyVectorOfMaskedObjectNotRanked(t *testing.T) {
	for _, c := range []struct {
		name string
		opt  steps.EmbeddingOption
		p    emailEmbedder
	}{
		{"masked embed failed", steps.WithMaskedVariant(true), emailEmbedder{failMasked: true}},
		{"embedded before sharing", steps.WithMaskedVariant(false), emailEmbedder{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv, _ := servicetest.FakeOllama(t)
			f := Start(t, storageutil.NewTestDriver(t), WithEmbeddingHTTPClient(toServer(t, srv.URL)))
			ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
			drv := f.Server.Driver
			at := time.Date(2026, 10, 17, 9, 0, 0, 0, time.UTC)
			note := func(id, line string) *storage.KnowledgeObject {
				return &storage.KnowledgeObject{
					ID: id, Type: "note", Status: storage.ObjectStatusActive,
					RawContent: line, TextContent: line, ContentHash: "sha256:" + id,
					Tags: []storage.Tag{{Label: maskTag}}, CreatedAt: at, UpdatedAt: at,
				}
			}
			m := registerFakeModel(t, drv, srv.URL)
			step := steps.NewEmbeddingGenerator(embeddingtest.Models{m}, emailEmbedderResolver{p: c.p}, c.opt)
			for _, o := range []*storage.KnowledgeObject{
				note(rawOnlyWithEmail, maskTerm+" venue questions to "+maskEmail+" before friday."),
				note(rawOnlyNoEmail, maskTerm+" venue questions to sam before friday."),
			} {
				embedded, err := step.Run(ctx, o)
				require.NoError(t, err)
				require.Len(t, embedded.Vectors, 1, "the step writes the raw vector alone")
				require.Equal(t, storage.EmbeddingVariantRaw, embedded.Vectors[0].EffectiveVariant())
				vectors := embedded.Vectors
				embedded.Vectors = nil
				f.create(t, embedded)
				require.NoError(t, drv.Embeddings().Put(ctx, o.ID, vectors))
			}
			p := maskPrincipal(t, f, "mask-raw-only", "prn_leak_mask_raw_only", maskPolicy("mask-notes-raw-only", sharing.RedactCategory))
			assertEmailNotRankedAboveTwin(t, f, p, rawOnlyWithEmail, rawOnlyNoEmail)
		})
	}
}

// unmaskStoredIndex puts the database at path back where it stood
// before the masked-index upgrade: every stored masked body equals the
// raw one, values included, the per-category columns are empty, the
// masked full-text table has no category columns, and the upgrade is
// pending. The upgrade is found by name, whatever its number; the
// runner applies what is above the recorded maximum, so the rewind
// unrecords it and every later migration, which run again with it.
func unmaskStoredIndex(t *testing.T, path string) {
	t.Helper()
	version, ok := sqlite.MigrationVersion(sqlite.MaskedPIIMigration)
	require.True(t, ok, "no migration named %q", sqlite.MaskedPIIMigration)
	db, err := sql.Open("sqlite3", "file:"+path+"?_busy_timeout=5000")
	require.NoError(t, err)
	defer db.Close()
	clear := make([]string, 0, len(storage.MaskedPIIColumns()))
	for _, c := range storage.MaskedPIIColumns() {
		clear = append(clear, c+" = ''")
	}
	for _, stmt := range []string{
		`UPDATE objects SET projected_fts_body_masked = projected_fts_body, ` + strings.Join(clear, ", "),
		`DROP TABLE objects_fts_masked`,
		`CREATE VIRTUAL TABLE objects_fts_masked USING fts5(id UNINDEXED, projected_fts_body_masked, content='objects', content_rowid='rowid')`,
		`INSERT INTO objects_fts_masked(rowid, id, projected_fts_body_masked)
		 SELECT rowid, id, projected_fts_body_masked FROM objects WHERE projected_fts_body_masked != ''`,
	} {
		_, err := db.Exec(stmt)
		require.NoError(t, err, stmt)
	}
	_, err = db.Exec(`DELETE FROM schema_version WHERE version >= ?`, version)
	require.NoError(t, err)
}

// storedPII returns the email values the masked index of the database
// at path keeps for object id.
func storedPII(t *testing.T, path, id string) string {
	t.Helper()
	db, err := sql.Open("sqlite3", "file:"+path+"?mode=ro&_busy_timeout=5000")
	require.NoError(t, err)
	defer db.Close()
	var v string
	require.NoError(t, db.QueryRow(`SELECT `+storage.MaskedPIIColumn("email")+` FROM objects WHERE id = ?`, id).Scan(&v))
	return v
}
