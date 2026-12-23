package leaktest

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// Placeholders in a case's path for what the fixture seeded.
const (
	seededObject = "{seeded-object}"
	seededJob    = "{seeded-job}"
	seededEntity = "{seeded-entity}"
)

// none is the path value of a resource the fixture does not hold: the
// route answers its not-found path.
const none = "none"

// rsqlNotes is the RSQL query the search routes run: the seeded
// object's type.
const rsqlNotes = "type==note"

// suggestDraft is the draft the suggest cases send: it names every
// seeded tag, and the seeded contacts' names and organizations.
const suggestDraft = "work client personal: Sarah Lee of Acme, Chris Day of Globex, Pat Kim, Alex Roe"

// suggestProfileDraft is suggestDraft naming the seeded profile's terms
// too, sent with that profile.
var suggestProfileDraft = map[string]any{
	"content": suggestDraft + " " + CanaryProfileTag + " " + CanaryProfileTopic,
	"profile": SeededProfile,
}

// RelatedDraftURL is the page the related case's draft captures, and
// relatedDraft that draft: it mentions the entity every seeded note and
// contact about Sarah mentions, hidden ones included.
const RelatedDraftURL = "https://leak.example/related-draft"

var relatedDraft = map[string]any{
	"url": RelatedDraftURL, "title": "Sarah Lee", "content": "Sarah Lee of Acme",
	"mentions": []string{"ctxt://entity/" + EntitySarah},
}

// builtinPipeline is a built-in pipeline every instance registers.
const builtinPipeline = "text.short"

// jsonRPCToolsList is the MCP request every case of the mount sends.
var jsonRPCToolsList = map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}

// expand fills path's placeholders from f.
func expand(path string, f *Fixture) string {
	r := strings.NewReplacer(seededObject, f.ObjectID, seededJob, f.JobID, seededEntity, f.EntitySlug)
	return r.Replace(path)
}

// httpCall builds a case's call: method and concrete path relative to
// /api/v1 (placeholders expanded), body JSON-encoded when non-nil.
func httpCall(method, path string, body any) CallFunc {
	return func(ctx context.Context, f *Fixture, p Principal) (Result, error) {
		return f.HTTP(ctx, p, method, expand(path, f), body)
	}
}

// get is the case of a GET route whose path is its pattern.
func get(pattern string) Case {
	return getAt(pattern, pattern)
}

// getAt is the case of a GET route called at path (parameters filled,
// query string included).
func getAt(pattern, path string) Case {
	return Case{Route: HTTPKey(http.MethodGet, pattern), Call: httpCall(http.MethodGet, path, nil)}
}

// post is the case of a POST route sending body.
func post(pattern string, body any) Case {
	return Case{Route: HTTPKey(http.MethodPost, pattern), Call: httpCall(http.MethodPost, pattern, body)}
}

// stream is the case of a GET route that streams: it holds the
// response open for StreamWindow and reports the frames received.
func stream(pattern string) Case {
	call := httpCall(http.MethodGet, pattern, nil)
	return Case{Route: HTTPKey(http.MethodGet, pattern), Call: func(ctx context.Context, f *Fixture, p Principal) (Result, error) {
		ctx, cancel := context.WithTimeout(ctx, StreamWindow)
		defer cancel()
		return call(ctx, f, p)
	}}
}

// mcp is the case of the MCP mount at pattern (mounted on every
// method; JSON-RPC rides on POST).
func mcp(pattern string) Case {
	return Case{Route: HTTPKey("", pattern), Call: httpCall(http.MethodPost, pattern, jsonRPCToolsList)}
}

// httpCases lists the HTTP read routes in route-table order.
func httpCases() []Case {
	obj := "/objects/" + seededObject
	return []Case{
		WhoamiCase(),

		get("/objects"),
		get("/objects/facets"),
		get("/tags"),
		getAt("/suggest/tags", "/suggest/tags?q=p"),
		getAt("/suggest/tags", "/suggest/tags?q=p&profile="+SeededProfile),
		post("/suggest/tags", map[string]any{"content": suggestDraft}),
		post("/suggest/tags", suggestProfileDraft),
		getAt("/suggest/mentions", "/suggest/mentions?q=a"),
		getAt("/suggest/mentions", "/suggest/mentions?q=a&profile="+SeededProfile),
		post("/suggest/mentions", map[string]any{"content": suggestDraft}),
		post("/suggest/mentions", suggestProfileDraft),
		getAt("/objects/{id}", obj),
		getAt("/objects/{id}/related", obj+"/related"),
		getAt("/objects/{id}/edges", obj+"/edges"),

		get("/jobs"),
		get("/jobs/stats"),
		getAt("/jobs/{id}", "/jobs/"+seededJob),

		getAt("/search", "/search?q="+rsqlNotes),
		post("/find", map[string]any{"query": "note", "mode": "fts"}),
		post("/related", relatedDraft),
		getAt("/search/graph", "/search/graph?q=note"),

		get("/entities"),
		getAt("/entities/resolve", "/entities/resolve?mention="+none),
		getAt("/entities/{slug}", "/entities/"+seededEntity),
		getAt("/entities/{slug}/backlinks", "/entities/"+seededEntity+"/backlinks"),
		getAt("/entities/{slug}/stance", "/entities/"+seededEntity+"/stance"),
		get("/entities/registry-pending"),

		get("/pages"),
		getAt("/pages/{slug}", "/pages/"+none),
		get("/topic-index"),
		getAt("/topic-index/{topic}", "/topic-index/"+none),
		get("/stats"),
		// Owner only, like the other operational stores: closed to every
		// share principal.
		get("/lateral/candidates"),

		get("/pipelines"),
		getAt("/pipelines/{name}", "/pipelines/"+builtinPipeline),
		get("/steps"),
		getAt("/steps/{name}", "/steps/"+none),
		get("/steps/registries"),

		get("/feeds"),
		getAt("/import/{id}", "/import/"+none),
		getAt("/importers/runs/{id}", "/importers/runs/"+none),
		get("/system/reminders"),

		get("/watches"),
		getAt("/watches/{id}", "/watches/"+none),
		getAt("/watches/{id}/files", "/watches/"+none+"/files"),

		get("/inbox"),
		get("/inbox/queue"),
		stream("/events"),

		get("/aliases"),
		getAt("/aliases/{alias}", "/aliases/"+none),
		get("/capture/recent"),
		getAt("/captures", "/captures?source="+none),
		getAt("/lists/{id}/items", "/lists/"+none+"/items"),
		get("/profiles"),

		get("/saved-searches"),
		getAt("/saved-searches/{name}", "/saved-searches/"+none),
		get("/search-history"),
		get("/audit-log"),
		get("/holds"),
		getAt("/objects/by-source/check", "/objects/by-source/check?source_key="+none),

		mcp("/mcp/"),
		mcp("/mcp"),
		post("/ui/login-codes", nil),

		// The principal registry: the owner's own rows, and the
		// owner as the principal every admin route names.
		get("/principals"),
		getAt("/principals/{id}", "/principals/"+storage.OwnerPrincipal),
		getAt("/principals/{id}/identities", "/principals/"+storage.OwnerPrincipal+"/identities"),
		getAt("/principals/{id}/keys", "/principals/"+storage.OwnerPrincipal+"/keys"),
		get("/self/keys"),
		get("/self/identities"),
		get("/self/sessions"),
		get("/self/subscriptions"),

		// The approval queue (ADR-083 §9): no kind is registered, so the
		// fixture holds no request; the listing is empty and a keyed
		// request answers its not-found path.
		get("/approvals"),
		getAt("/approvals/{id}", "/approvals/"+none),

		// Steward access (ADR-083 §2): off on the fixture, as on every
		// instance by default, so both routes are absent and answer 404.
		get("/steward/grants"),
		getAt("/steward/grants/{id}", "/steward/grants/"+none),
	}
}

// whoamiFields are the fields a whoami body may carry: the caller's
// principal, display name, provider, roles, scopes and how it signed
// in, a browser session's own session, and a shared viewer's banner.
// The banner names the owner and policies: only a key that may read
// carries it.
var whoamiFields = []string{"principal", "name", "provider", "roles", "scopes", "via", "session", "shared"}

// WhoamiCase is the case of GET /whoami, which every authenticated
// principal reaches whatever its key's scopes: on top of the default
// checks, an answer names the caller and nothing but whoamiFields, and
// carries the shared banner only for a key holding a read scope.
func WhoamiCase() Case {
	c := get("/whoami")
	c.Check = func(t testing.TB, f *Fixture, p Principal, r Result) {
		t.Helper()
		DefaultCheck(t, f, p, r)
		if r.Status != http.StatusOK {
			return
		}
		var body map[string]json.RawMessage
		if err := json.Unmarshal(r.Body, &body); err != nil {
			t.Errorf("%s as %s: %v: %s", r.route, p.Name, err, excerpt(r.Body))
			return
		}
		for k := range body {
			if !slices.Contains(whoamiFields, k) {
				t.Errorf("%s as %s carries %q: %s", r.route, p.Name, k, excerpt(r.Body))
			}
		}
		var who struct {
			Principal string        `json:"principal"`
			Scopes    []authn.Scope `json:"scopes"`
		}
		if err := json.Unmarshal(r.Body, &who); err != nil {
			t.Errorf("%s as %s: %v: %s", r.route, p.Name, err, excerpt(r.Body))
			return
		}
		if _, ok := body["shared"]; ok && !slices.ContainsFunc(who.Scopes, isReadScope) {
			t.Errorf("%s as %s: a key without a read scope carries the shared banner: %s", r.route, p.Name, excerpt(r.Body))
		}
		if p.Header.Get(sharing.HeaderViewAs) == "" && who.Principal != p.ID {
			t.Errorf("%s as %s names principal %q, want %q", r.route, p.Name, who.Principal, p.ID)
		}
	}
	return c
}
