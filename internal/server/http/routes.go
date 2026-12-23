package http

import (
	"net/http"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/service"
)

// apiRoute is one /api/v1 route and the scope it requires. The table
// in apiRoutes is the only place /api/v1 routes are declared: the
// router mounts every entry through RequireScope, and a test walks the
// router so a route added any other way fails. A web UI browser session
// reaches a route only when its scope is in authn.UISessionScopes (and
// the minting token holds it) or is authn.ScopeAnyPrincipal; a test
// pins that route set too. An empty Scope is refused to everyone.
type apiRoute struct {
	// Method is the HTTP method; "" mounts the handler for every method.
	Method string
	// Pattern is the chi pattern relative to /api/v1.
	Pattern string
	// Scope is the scope a principal needs to reach the route;
	// authn.ScopeAnyPrincipal for a route any authenticated principal
	// reaches.
	Scope authn.Scope
	// NoSession refuses a browser session the route even when its scope
	// is in the session's set (authn.UISessionScopes): 403
	// INSUFFICIENT_SCOPE, as for a scope it lacks. For a route the web
	// UI and the extension never use whose scope they hold for others.
	NoSession bool
	Handler   http.Handler
	// CLI is the command path that reaches the route (ADR-093 §2): a
	// ctxt cobra path without the binary name ("capture page"), or
	// "dpkms:" and a dpkms path. Exactly one of CLI and Exempt is set.
	CLI string
	// Exempt says why the route has no command; every exempt row is
	// pinned in exemptions_pinned.go.
	Exempt ExemptReason
	// Gate, when set, says per request whether the route exists: a
	// feature that is off answers 404 NOT_FOUND ahead of every other
	// check, as a path that was never mounted does.
	Gate func() bool
}

// RouteSpec is one apiRoutes entry without its handler: method,
// pattern, scope and the command (or exemption) behind it. The leak
// suite (internal/sharing/leaktest) and the command-reachability guard
// (ADR-093 §2) enumerate the table through it.
type RouteSpec struct {
	// Method is the HTTP method; "" mounts the handler for every method.
	Method string
	// Pattern is the chi pattern relative to /api/v1.
	Pattern string
	// Scope is the scope a principal needs to reach the route;
	// authn.ScopeAnyPrincipal for a route any authenticated principal
	// reaches.
	Scope authn.Scope
	// CLI is the command that reaches the route; "" when Exempt is set.
	CLI string
	// Exempt says why the route has no command; nil when CLI is set.
	Exempt ExemptReason
}

// APIRouteSpecs returns the /api/v1 route-to-scope table as specs, in
// table order. The table is static: only its handlers depend on the
// service and router config, and they are left out.
func APIRouteSpecs() []RouteSpec {
	routes := apiRoutes(nil, RouterConfig{})
	out := make([]RouteSpec, len(routes))
	for i, rt := range routes {
		out[i] = RouteSpec{Method: rt.Method, Pattern: rt.Pattern, Scope: rt.Scope, CLI: rt.CLI, Exempt: rt.Exempt}
	}
	return out
}

// apiRoutes is the /api/v1 route-to-scope table.
func apiRoutes(svc *service.Service, rc RouterConfig) []apiRoute {
	mgr := rc.Watcher
	ui := newUISessionRoutes(rc)
	reg := newRegistryRoutes(rc)
	sh := newShareRoutes(rc)
	apr := newApprovalRoutes(rc)
	tp := newTopicRoutes(rc, sh)
	sw := newStewardRoutes(svc, rc)
	get, post, put, patch, del := http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete
	return []apiRoute{
		// Identity: any authenticated key may ask who it is, whatever
		// scopes it holds; the body names only the caller itself.
		{Method: get, Pattern: "/whoami", Scope: authn.ScopeAnyPrincipal, CLI: "auth whoami", Handler: Whoami(rc.Auth != nil, rc.Sessions, rc.Registry, rc.Sharing)},

		// Objects
		{Method: get, Pattern: "/objects", Scope: authn.ScopeReadObjects, CLI: "list", Handler: ListObjects(svc)},
		{Method: get, Pattern: "/objects/facets", Scope: authn.ScopeReadObjects, CLI: "list", Handler: ObjectFacets(svc)},
		{Method: del, Pattern: "/objects/by-source", Scope: authn.ScopeDeleteObjects, CLI: "delete", Handler: DeleteBySource(svc)},
		// The erasure's check is a read on its own path, in the erasure's
		// scope: a server without it never erases on it.
		{Method: get, Pattern: "/objects/by-source/check", Scope: authn.ScopeDeleteObjects, CLI: "delete", Handler: CheckEraseBySource(svc)},
		// Legal and administrative holds.
		{Method: get, Pattern: "/holds", Scope: authn.ScopeDeleteObjects, CLI: "hold list", Handler: ListHolds(svc)},
		{Method: post, Pattern: "/holds", Scope: authn.ScopeDeleteObjects, CLI: "hold place", Handler: PlaceHold(svc)},
		{Method: del, Pattern: "/holds/{hold_id}", Scope: authn.ScopeDeleteObjects, CLI: "hold release", Handler: ReleaseHold(svc)},
		// Obligations (erase, hold, release) applied by the owner: the
		// access protocol's receiver run as the operator, in the owner's
		// own id space, distinct from the authority's mount. Never a
		// browser session's.
		{Method: post, Pattern: "/obligations", Scope: authn.ScopeDeleteObjects, NoSession: true, CLI: "obligation apply", Handler: http.HandlerFunc(newOwnerObligationRoutes(svc).submit)},
		{Method: get, Pattern: "/tags", Scope: authn.ScopeReadObjects, CLI: "tags", Handler: ListTags(svc)},

		// Suggestions for a capture draft: existing tags and entities
		// (and, with a model, new values). Feedback is the caller's own
		// state.
		{Method: get, Pattern: "/suggest/tags", Scope: authn.ScopeReadObjects, CLI: "suggest tags", Handler: SuggestQuery(svc, service.SuggestKindTag, rc.Entitlements)},
		{Method: post, Pattern: "/suggest/tags", Scope: authn.ScopeReadObjects, CLI: "suggest tags", Handler: SuggestDraft(svc, service.SuggestKindTag, rc.Entitlements)},
		{Method: get, Pattern: "/suggest/mentions", Scope: authn.ScopeReadObjects, CLI: "suggest mentions", Handler: SuggestQuery(svc, service.SuggestKindMention, rc.Entitlements)},
		{Method: post, Pattern: "/suggest/mentions", Scope: authn.ScopeReadObjects, CLI: "suggest mentions", Handler: SuggestDraft(svc, service.SuggestKindMention, rc.Entitlements)},
		{Method: get, Pattern: "/objects/{id}", Scope: authn.ScopeReadObjects, CLI: "show", Handler: GetObject(svc)},
		{Method: get, Pattern: "/objects/{id}/related", Scope: authn.ScopeReadObjects, CLI: "related", Handler: RelatedObjects(svc)},
		{Method: patch, Pattern: "/objects/{id}", Scope: authn.ScopeWriteObjects, CLI: "edit", Handler: UpdateObject(svc)},
		{Method: put, Pattern: "/objects/{id}/expiry", Scope: authn.ScopeWriteObjects, CLI: "expire set", Handler: SetObjectExpiry(svc)},
		{Method: del, Pattern: "/objects/{id}/expiry", Scope: authn.ScopeWriteObjects, CLI: "expire clear", Handler: ClearObjectExpiry(svc)},
		{Method: del, Pattern: "/objects/{id}", Scope: authn.ScopeDeleteObjects, CLI: "delete", Handler: DeleteObject(svc)},
		{Method: post, Pattern: "/objects/{id}/reprocess", Scope: authn.ScopeWriteObjects, CLI: "reprocess", Handler: ReprocessObject(svc)},

		// Lateral discovery: record a candidate (owner only).
		{Method: post, Pattern: "/lateral/candidates", Scope: authn.ScopeWriteObjects, CLI: "lateral candidate add", Handler: AddLateralCandidate(svc)},
		{Method: get, Pattern: "/lateral/candidates", Scope: authn.ScopeReadObjects, CLI: "lateral candidate list", Handler: ListLateralCandidates(svc)},

		{Method: post, Pattern: "/lateral/candidates/{id}/promote", Scope: authn.ScopeWriteObjects, CLI: "lateral candidate promote", Handler: PromoteLateralCandidate(svc)},

		// Typed links between objects. A web UI session reads them
		// (read:objects) but never links or unlinks.
		{Method: post, Pattern: "/edges", Scope: authn.ScopeWriteObjects, CLI: "link create", Handler: CreateEdge(svc)},
		{Method: get, Pattern: "/objects/{id}/edges", Scope: authn.ScopeReadObjects, CLI: "link list", Handler: ObjectEdges(svc)},
		{Method: del, Pattern: "/edges", Scope: authn.ScopeDeleteEdges, CLI: "link delete", Handler: DeleteEdges(svc)},

		// Content generation (ADR-090): content:generate reads a scope and
		// asks the content model; options.save also needs content:save.
		{Method: post, Pattern: "/content", Scope: authn.ScopeContentGenerate, CLI: "content", Handler: Content(svc)},

		// Analyze
		{Method: post, Pattern: "/analyze", Scope: authn.ScopeWriteObjects, CLI: "analyze", Handler: Analyze(svc)},

		// Jobs
		{Method: get, Pattern: "/jobs", Scope: authn.ScopeReadJobs, CLI: "job list", Handler: ListJobs(svc)},
		// Stats describe every tenant's activity: the service refuses any
		// caller but the owner.
		{Method: get, Pattern: "/jobs/stats", Scope: authn.ScopeReadJobs, CLI: "job stats", Handler: GetJobStats(svc)},
		{Method: get, Pattern: "/jobs/{id}", Scope: authn.ScopeReadJobs, CLI: "job status", Handler: GetJob(svc)},
		{Method: post, Pattern: "/jobs/{id}/retry", Scope: authn.ScopeWriteJobs, CLI: "job retry", Handler: RetryJob(svc)},
		{Method: post, Pattern: "/jobs/{id}/cancel", Scope: authn.ScopeCancelJobs, CLI: "job cancel", Handler: CancelJob(svc)},

		// Search
		{Method: get, Pattern: "/search", Scope: authn.ScopeReadObjects, CLI: "list", Handler: Search(svc)},
		{Method: post, Pattern: "/find", Scope: authn.ScopeReadObjects, CLI: "find", Handler: Find(svc, rc.Semantic)},
		// Related objects for a capture draft; the draft rides in the body.
		{Method: post, Pattern: "/related", Scope: authn.ScopeReadObjects, CLI: "related", Handler: RelatedDraft(svc, rc.Semantic)},
		{Method: get, Pattern: "/search/graph", Scope: authn.ScopeReadObjects, Exempt: waiverEntities,
			Handler: SearchGraph(svc, rc.Semantic, GateEntityVisibility(rc.Entitlements))},

		// Entities. The entity-serving surface is where inbound
		// entitlements and metering bite for every principal but the owner.
		{Method: get, Pattern: "/entities", Scope: authn.ScopeReadObjects, CLI: "entity list", Handler: ListEntities(svc, rc.Entitlements)},
		// Static, so it wins over /entities/{slug}; an entity whose slug
		// is "resolve" resolves through ?mention=resolve.
		{Method: get, Pattern: "/entities/resolve", Scope: authn.ScopeReadObjects, CLI: "resolve", Handler: ResolveEntity(svc, rc.Entitlements)},
		{Method: get, Pattern: "/entities/{slug}", Scope: authn.ScopeReadObjects, CLI: "entity show", Handler: GetEntity(svc, rc.Entitlements)},
		{Method: get, Pattern: "/entities/{slug}/backlinks", Scope: authn.ScopeReadObjects, CLI: "entity backlinks", Handler: EntityBacklinks(svc, rc.Entitlements)},
		{Method: get, Pattern: "/entities/{slug}/stance", Scope: authn.ScopeReadObjects, CLI: "entity stance", Handler: EntityStanceSpread(svc)},
		// Thin sync: promote a thin entity to full on demand.
		{Method: post, Pattern: "/entities/{slug}/pull", Scope: authn.ScopeWriteObjects, Exempt: waiverEntities, Handler: PullEntity(svc, rc.Entitlements)},
		// Thin sync: trigger entity index sync for a registry.
		{Method: post, Pattern: "/entities/registry-sync", Scope: authn.ScopeSyncRegistries, Exempt: waiverEntities, Handler: SyncRegistryEntities(svc)},
		// Approval queue: entities untrusted registries served. Admin
		// only, listing included: the payloads are unreviewed content
		// from registries the instance does not trust. Static, so the
		// GET wins over /entities/{slug}.
		{Method: get, Pattern: "/entities/registry-pending", Scope: authn.ScopeSyncRegistries, Exempt: waiverEntities, Handler: ListPendingEntities(svc)},
		{Method: post, Pattern: "/entities/registry-pending/approve", Scope: authn.ScopeSyncRegistries, Exempt: waiverEntities, Handler: ApprovePendingEntities(svc)},
		{Method: post, Pattern: "/entities/registry-pending/reject", Scope: authn.ScopeSyncRegistries, Exempt: waiverEntities, Handler: RejectPendingEntities(svc)},

		// Entity pages, the topic index and stats. Reads are knowledge
		// reads a browser session may make; refresh and rebuild write.
		{Method: get, Pattern: "/pages", Scope: authn.ScopeReadObjects, CLI: "page list", Handler: ListPages(svc)},
		{Method: get, Pattern: "/pages/{slug}", Scope: authn.ScopeReadObjects, CLI: "page show", Handler: GetPage(svc)},
		{Method: post, Pattern: "/pages/{slug}/refresh", Scope: authn.ScopeWriteObjects, CLI: "page refresh", Handler: RefreshPage(svc)},
		{Method: get, Pattern: "/topic-index", Scope: authn.ScopeReadObjects, CLI: "index", Handler: GetTopicIndex(svc)},
		{Method: get, Pattern: "/topic-index/{topic}", Scope: authn.ScopeReadObjects, CLI: "index", Handler: GetTopicEntries(svc)},
		{Method: post, Pattern: "/topic-index", Scope: authn.ScopeWriteObjects, CLI: "index", Handler: RebuildTopicIndex(svc)},
		{Method: get, Pattern: "/stats", Scope: authn.ScopeReadObjects, CLI: "stats", Handler: Stats(svc, rc.Entitlements)},

		// Pipelines
		{Method: post, Pattern: "/pipelines", Scope: authn.ScopeAdminPipelines, CLI: "dpkms:pipeline create", Handler: CreatePipeline(svc)},
		{Method: get, Pattern: "/pipelines", Scope: authn.ScopeReadPipelines, CLI: "dpkms:pipeline list", Handler: ListPipelines(svc)},
		{Method: get, Pattern: "/pipelines/{name}", Scope: authn.ScopeReadPipelines, CLI: "dpkms:pipeline show", Handler: GetPipeline(svc)},
		{Method: del, Pattern: "/pipelines/{name}", Scope: authn.ScopeAdminPipelines, CLI: "dpkms:pipeline remove", Handler: DeletePipeline(svc)},
		{Method: post, Pattern: "/pipelines/{name}/archive", Scope: authn.ScopeAdminPipelines, CLI: "dpkms:pipeline archive", Handler: ArchivePipeline(svc)},
		{Method: post, Pattern: "/pipelines/{name}/unarchive", Scope: authn.ScopeAdminPipelines, CLI: "dpkms:pipeline unarchive", Handler: UnarchivePipeline(svc)},
		{Method: post, Pattern: "/pipelines/enqueue", Scope: authn.ScopeWriteObjects, CLI: "dpkms:pipeline enqueue", Handler: Enqueue(svc)},

		// Steps
		{Method: get, Pattern: "/steps", Scope: authn.ScopeReadPipelines, CLI: "dpkms:pipeline step list", Handler: ListSteps(svc)},
		{Method: get, Pattern: "/steps/{name}", Scope: authn.ScopeReadPipelines, CLI: "dpkms:pipeline step show", Handler: GetStep(svc)},
		{Method: post, Pattern: "/steps/install", Scope: authn.ScopeAdminSteps, CLI: "dpkms:pipeline step install", Handler: InstallStep(svc)},
		{Method: del, Pattern: "/steps/{name}", Scope: authn.ScopeAdminSteps, CLI: "dpkms:pipeline step uninstall", Handler: UninstallStep(svc)},

		// Registries
		{Method: post, Pattern: "/steps/registries/fetch", Scope: authn.ScopeSyncRegistries, CLI: "dpkms:pipeline step registry add", Handler: FetchRegistry(svc)},
		{Method: post, Pattern: "/steps/registries/{url}/update", Scope: authn.ScopeSyncRegistries, CLI: "dpkms:pipeline step registry update", Handler: UpdateRegistry(svc)},
		{Method: get, Pattern: "/steps/registries", Scope: authn.ScopeReadRegistries, CLI: "dpkms:pipeline step registry list", Handler: ListRegistries(svc)},

		// Feeds
		{Method: post, Pattern: "/feeds", Scope: authn.ScopeWriteFeeds, CLI: "feed add", Handler: CreateFeed(svc)},
		{Method: get, Pattern: "/feeds", Scope: authn.ScopeReadFeeds, CLI: "feed list", Handler: ListFeeds(svc)},
		{Method: post, Pattern: "/feeds/sync", Scope: authn.ScopeWriteFeeds, CLI: "feed sync", Handler: SyncAllFeeds(svc)},
		{Method: post, Pattern: "/feeds/{id}/sync", Scope: authn.ScopeWriteFeeds, CLI: "feed sync", Handler: SyncFeed(svc)},
		{Method: del, Pattern: "/feeds/{id}", Scope: authn.ScopeDeleteFeeds, CLI: "feed delete", Handler: DeleteFeed(svc)},

		// Import
		{Method: post, Pattern: "/import", Scope: authn.ScopeWriteObjects, CLI: "import batch", Handler: CreateImport(svc)},
		{Method: get, Pattern: "/import/{id}", Scope: authn.ScopeReadJobs, CLI: "import batch status", Handler: GetImport(svc)},

		// Importers
		{Method: post, Pattern: "/importers/dropbox/run", Scope: authn.ScopeWriteObjects, Exempt: waiverImporters, Handler: RunDropboxImport(svc)},
		{Method: post, Pattern: "/importers/slack/run", Scope: authn.ScopeWriteObjects, CLI: "import slack", Handler: RunSlackImport(svc)},
		{Method: post, Pattern: "/importers/discord/run", Scope: authn.ScopeWriteObjects, CLI: "import discord", Handler: RunDiscordImport(svc)},
		{Method: get, Pattern: "/importers/runs/{id}", Scope: authn.ScopeReadJobs, Exempt: waiverImporters, Handler: GetImporterRun(svc)},

		// System
		{Method: get, Pattern: "/system/reminders", Scope: authn.ScopeReadSystem, Exempt: waiverReminders, Handler: ListReminders(svc)},
		{Method: post, Pattern: "/system/reminders/{id}/dismiss", Scope: authn.ScopeWriteSystem, Exempt: waiverReminders, Handler: DismissReminder(svc)},

		// Watches. Mutations are admin-only: a server-side watch reads
		// the server's filesystem.
		{Method: post, Pattern: "/watches", Scope: authn.ScopeAdminWatches, Exempt: waiverWatches, Handler: CreateWatch(svc, mgr)},
		{Method: get, Pattern: "/watches", Scope: authn.ScopeReadWatches, Exempt: waiverWatches, Handler: ListWatches(svc)},
		{Method: get, Pattern: "/watches/{id}", Scope: authn.ScopeReadWatches, Exempt: waiverWatches, Handler: GetWatch(svc)},
		{Method: patch, Pattern: "/watches/{id}", Scope: authn.ScopeAdminWatches, Exempt: waiverWatches, Handler: UpdateWatch(svc, mgr)},
		{Method: del, Pattern: "/watches/{id}", Scope: authn.ScopeAdminWatches, Exempt: waiverWatches, Handler: DeleteWatch(svc, mgr)},
		{Method: post, Pattern: "/watches/{id}/pause", Scope: authn.ScopeAdminWatches, Exempt: waiverWatches, Handler: PauseWatch(mgr)},
		{Method: post, Pattern: "/watches/{id}/resume", Scope: authn.ScopeAdminWatches, Exempt: waiverWatches, Handler: ResumeWatch(mgr)},
		{Method: get, Pattern: "/watches/{id}/files", Scope: authn.ScopeReadWatches, Exempt: waiverWatches, Handler: ListWatchFiles(svc)},

		// Inbox
		{Method: post, Pattern: "/inbox", Scope: authn.ScopeWriteInbox, CLI: "capture", Handler: CaptureInbox(svc)},
		{Method: get, Pattern: "/inbox", Scope: authn.ScopeReadInbox, CLI: "inbox list", Handler: ListInbox(svc)},
		{Method: get, Pattern: "/inbox/queue", Scope: authn.ScopeReadInbox, CLI: "inbox list", Handler: ListInboxQueue(svc)},
		{Method: post, Pattern: "/inbox/clear", Scope: authn.ScopeProcessInbox, CLI: "inbox clear", Handler: ClearInbox(svc)},
		{Method: post, Pattern: "/inbox/{id}/triage", Scope: authn.ScopeProcessInbox, CLI: "inbox triage", Handler: TriageInbox(svc)},
		{Method: post, Pattern: "/inbox/{id}/discard", Scope: authn.ScopeProcessInbox, CLI: "inbox discard", Handler: DiscardInbox(svc)},

		// SSE event stream (real-time updates)
		{Method: get, Pattern: "/events", Scope: authn.ScopeReadObjects, CLI: "events", Handler: HandleSSE(svc, rc.SSE)},

		// Aliases (core alias store)
		{Method: post, Pattern: "/aliases", Scope: authn.ScopeWriteObjects, Exempt: waiverAliases, Handler: CreateAlias(svc)},
		{Method: get, Pattern: "/aliases", Scope: authn.ScopeReadObjects, Exempt: waiverAliases, Handler: ListAliases(svc)},
		{Method: get, Pattern: "/aliases/{alias}", Scope: authn.ScopeReadObjects, Exempt: waiverAliases, Handler: ResolveAlias(svc)},
		{Method: del, Pattern: "/aliases/{alias}", Scope: authn.ScopeDeleteAliases, Exempt: waiverAliases, Handler: DeleteAlias(svc)},

		// Capture (browser extension)
		{Method: post, Pattern: "/capture/page", Scope: authn.ScopeWriteObjects, CLI: "capture page", Handler: CapturePage(svc)},
		{Method: post, Pattern: "/capture/selection", Scope: authn.ScopeWriteObjects, CLI: "capture selection", Handler: CaptureSelection(svc)},
		{Method: post, Pattern: "/capture/element", Scope: authn.ScopeWriteObjects, CLI: "capture element", Handler: CaptureElement(svc)},
		{Method: post, Pattern: "/capture/item", Scope: authn.ScopeWriteObjects, CLI: "capture item", Handler: CaptureItem(svc)},
		{Method: post, Pattern: "/capture/preview", Scope: authn.ScopeWriteObjects, CLI: "capture preview", Handler: CapturePreview(svc)},
		{Method: get, Pattern: "/capture/recent", Scope: authn.ScopeReadJobs, CLI: "capture recent", Handler: ListRecentCaptures(svc)},
		{Method: get, Pattern: "/captures", Scope: authn.ScopeReadObjects, CLI: "capture highlights", Handler: PageCaptures(svc)},
		{Method: patch, Pattern: "/captures/note", Scope: authn.ScopeWriteObjects, CLI: "edit", Handler: SetPageNote(svc)},
		// Items of a list object (item captures)
		{Method: get, Pattern: "/lists/{id}/items", Scope: authn.ScopeReadObjects, CLI: "items", Handler: ListItems(svc)},

		// Focus profiles: the instance holds the definitions (owner-only).
		// Writes edit the instance's config file under their own scope,
		// which no capture key or browser session holds by default.
		{Method: get, Pattern: "/profiles", Scope: authn.ScopeReadObjects, CLI: "profile list", Handler: ListProfiles(svc)},
		{Method: post, Pattern: "/profiles", Scope: authn.ScopeAdminProfiles, CLI: "profile create", Handler: CreateProfile(svc)},
		{Method: patch, Pattern: "/profiles/{slug}", Scope: authn.ScopeAdminProfiles, CLI: "profile edit", Handler: PatchProfile(svc)},
		{Method: del, Pattern: "/profiles/{slug}", Scope: authn.ScopeAdminProfiles, CLI: "profile rm", Handler: DeleteProfile(svc)},

		// Saved searches
		{Method: post, Pattern: "/saved-searches", Scope: authn.ScopeWriteObjects, Exempt: waiverSavedSearches, Handler: CreateSavedSearch(svc)},
		{Method: get, Pattern: "/saved-searches", Scope: authn.ScopeReadObjects, Exempt: waiverSavedSearches, Handler: ListSavedSearches(svc)},
		{Method: get, Pattern: "/saved-searches/{name}", Scope: authn.ScopeReadObjects, Exempt: waiverSavedSearches, Handler: GetSavedSearch(svc)},
		{Method: del, Pattern: "/saved-searches/{name}", Scope: authn.ScopeDeleteSearches, Exempt: waiverSavedSearches, Handler: DeleteSavedSearch(svc)},

		// Search history
		{Method: get, Pattern: "/search-history", Scope: authn.ScopeReadObjects, CLI: "history list", Handler: ListSearchHistory(svc)},
		{Method: del, Pattern: "/search-history", Scope: authn.ScopeDeleteSearches, CLI: "history clear", Handler: ClearSearchHistory(svc)},

		// Audit log, and the read audit of shared viewers (ADR-080 §9).
		{Method: get, Pattern: "/audit-log", Scope: authn.ScopeAdminAudit, CLI: "log", Handler: ListAuditLog(svc)},
		{Method: get, Pattern: "/share/audit", Scope: authn.ScopeAdminAudit, CLI: "share audit", Handler: http.HandlerFunc(sh.ListShareAudit)},

		// Federation push needs write:objects AND, on non-private
		// instances, a peer principal: an inbound push authenticates
		// with a peer's API key (ADR-079 §1), never with any principal.
		{Method: post, Pattern: "/federation/push", Scope: authn.ScopeWriteObjects, Exempt: permanentFederationPush,
			Handler: FederationPush(svc, rc.RequirePeerPrincipal)},

		// MCP read surface (ADR-068): JSON-RPC 2.0 over POST, mounted
		// as a sibling of the REST routes. Tool dispatch happens inside
		// the handler; every tool is a read.
		{Pattern: "/mcp/", Scope: authn.ScopeReadMCP, Exempt: permanentMCP, Handler: mountMCP(svc, rc.Semantic)},
		{Pattern: "/mcp", Scope: authn.ScopeReadMCP, Exempt: permanentMCP, Handler: mountMCP(svc, rc.Semantic)},

		// Web UI sign-in: mint a login code (a token signs a browser in
		// as itself), sign the browser out. GET /whoami describes the
		// session.
		{Method: post, Pattern: "/ui/login-codes", Scope: authn.ScopeReadUI, CLI: "ui open", Handler: http.HandlerFunc(ui.mintCode)},
		{Method: del, Pattern: "/ui/session", Scope: authn.ScopeSignoutUI, Exempt: permanentUISession, Handler: http.HandlerFunc(ui.signOut)},

		// Principal registry (ADR-079 §5). admin:principals manages
		// every principal, its identities and keys, and mints sign-in
		// links; admin:shares mints invites (ADR-080).
		{Method: get, Pattern: "/principals", Scope: authn.ScopeAdminPrincipals, CLI: "principal list", Handler: http.HandlerFunc(reg.ListPrincipals)},
		{Method: post, Pattern: "/principals", Scope: authn.ScopeAdminPrincipals, CLI: "principal create", Handler: http.HandlerFunc(reg.CreatePrincipal)},
		{Method: get, Pattern: "/principals/{id}", Scope: authn.ScopeAdminPrincipals, CLI: "principal show", Handler: http.HandlerFunc(reg.GetPrincipal)},
		{Method: post, Pattern: "/principals/{id}/suspend", Scope: authn.ScopeAdminPrincipals, CLI: "principal suspend", Handler: http.HandlerFunc(reg.SuspendPrincipal)},
		{Method: post, Pattern: "/principals/{id}/revoke", Scope: authn.ScopeAdminPrincipals, CLI: "principal revoke", Handler: http.HandlerFunc(reg.RevokePrincipal)},
		{Method: post, Pattern: "/principals/{id}/links", Scope: authn.ScopeAdminPrincipals, CLI: "principal link", Handler: http.HandlerFunc(ui.mintLink)},
		{Method: get, Pattern: "/principals/{id}/identities", Scope: authn.ScopeAdminPrincipals, CLI: "principal show", Handler: http.HandlerFunc(reg.ListIdentities)},
		{Method: post, Pattern: "/principals/{id}/identities", Scope: authn.ScopeAdminPrincipals, CLI: "principal identity add", Handler: http.HandlerFunc(reg.AddIdentity)},
		{Method: del, Pattern: "/principals/{id}/identities/{identity}", Scope: authn.ScopeAdminPrincipals, CLI: "principal identity remove", Handler: http.HandlerFunc(reg.RemoveIdentity)},
		{Method: get, Pattern: "/principals/{id}/keys", Scope: authn.ScopeAdminPrincipals, CLI: "auth key list", Handler: http.HandlerFunc(reg.ListPrincipalKeys)},
		{Method: post, Pattern: "/principals/{id}/keys", Scope: authn.ScopeAdminPrincipals, CLI: "auth key create", Handler: http.HandlerFunc(reg.CreatePrincipalKey)},
		{Method: del, Pattern: "/principals/{id}/keys/{key}", Scope: authn.ScopeAdminPrincipals, CLI: "auth key revoke", Handler: http.HandlerFunc(reg.RevokePrincipalKey)},
		{Method: post, Pattern: "/share/invites", Scope: authn.ScopeAdminShares, CLI: "share invite", Handler: http.HandlerFunc(ui.mintInvite)},

		// Topic subscriptions (ADR-089): the owner's multi-use signup
		// tickets, and a reader's own subscriptions.
		{Method: post, Pattern: "/share/signup-tickets", Scope: authn.ScopeAdminShares, Exempt: waiverSharing, Handler: tp.on(tp.MintSignupTicket)},
		{Method: get, Pattern: "/share/signup-tickets", Scope: authn.ScopeAdminShares, Exempt: waiverSharing, Handler: tp.on(tp.ListSignupTickets)},
		{Method: del, Pattern: "/share/signup-tickets/{id}", Scope: authn.ScopeAdminShares, Exempt: waiverSharing, Handler: tp.on(tp.RevokeSignupTicket)},
		{Method: get, Pattern: "/self/subscriptions", Scope: authn.ScopeWriteSelf, Exempt: waiverDataSubject, Handler: tp.on(tp.ListSubscriptions)},
		{Method: del, Pattern: "/self/subscriptions/{topic}", Scope: authn.ScopeWriteSelf, Exempt: waiverDataSubject, Handler: tp.on(tp.Unsubscribe)},
		{Method: del, Pattern: "/self", Scope: authn.ScopeWriteSelf, Exempt: waiverDataSubject, Handler: tp.on(tp.DeleteSelf)},

		// Sharing registry (ADR-080 §11): audiences and members, share
		// policies, the built-in templates, grants, the per-principal
		// ceiling and the policy a key narrows to, under admin:shares.
		{Method: get, Pattern: "/share/audiences", Scope: authn.ScopeAdminShares, CLI: "share audience list", Handler: http.HandlerFunc(sh.ListAudiences)},
		{Method: post, Pattern: "/share/audiences", Scope: authn.ScopeAdminShares, CLI: "share audience create", Handler: http.HandlerFunc(sh.CreateAudience)},
		{Method: get, Pattern: "/share/audiences/{audience}", Scope: authn.ScopeAdminShares, Exempt: waiverSharing, Handler: http.HandlerFunc(sh.GetAudience)},
		{Method: put, Pattern: "/share/audiences/{audience}/members/{principal}", Scope: authn.ScopeAdminShares, CLI: "share audience add", Handler: http.HandlerFunc(sh.AddMember)},
		{Method: del, Pattern: "/share/audiences/{audience}/members/{principal}", Scope: authn.ScopeAdminShares, CLI: "share audience remove", Handler: http.HandlerFunc(sh.RemoveMember)},
		{Method: get, Pattern: "/share/policies", Scope: authn.ScopeAdminShares, CLI: "share policy list", Handler: http.HandlerFunc(sh.ListPolicies)},
		{Method: post, Pattern: "/share/policies", Scope: authn.ScopeAdminShares, CLI: "share policy create", Handler: http.HandlerFunc(sh.CreatePolicy)},
		{Method: get, Pattern: "/share/policies/{policy}", Scope: authn.ScopeAdminShares, CLI: "share policy show", Handler: http.HandlerFunc(sh.GetPolicy)},
		{Method: put, Pattern: "/share/policies/{policy}", Scope: authn.ScopeAdminShares, CLI: "share policy edit", Handler: http.HandlerFunc(sh.UpdatePolicy)},
		{Method: get, Pattern: "/share/templates", Scope: authn.ScopeAdminShares, CLI: "share template list", Handler: http.HandlerFunc(sh.ListTemplates)},
		{Method: post, Pattern: "/share/templates/{name}", Scope: authn.ScopeAdminShares, CLI: "share template install", Handler: http.HandlerFunc(sh.InstallTemplate)},
		{Method: get, Pattern: "/share/grants", Scope: authn.ScopeAdminShares, Exempt: waiverSharing, Handler: http.HandlerFunc(sh.ListGrants)},
		{Method: post, Pattern: "/share/grants", Scope: authn.ScopeAdminShares, CLI: "share grant", Handler: http.HandlerFunc(sh.CreateGrant)},
		{Method: del, Pattern: "/share/grants/{grant}", Scope: authn.ScopeAdminShares, CLI: "share revoke", Handler: http.HandlerFunc(sh.RevokeGrant)},
		{Method: get, Pattern: "/principals/{id}/ceiling", Scope: authn.ScopeAdminShares, Exempt: waiverSharing, Handler: http.HandlerFunc(sh.GetCeiling)},
		{Method: put, Pattern: "/principals/{id}/ceiling", Scope: authn.ScopeAdminShares, CLI: "share ceiling", Handler: http.HandlerFunc(sh.SetCeiling)},
		{Method: put, Pattern: "/share/keys/{key}/policy", Scope: authn.ScopeAdminShares, Exempt: waiverSharing, Handler: http.HandlerFunc(sh.BindKeyPolicy)},

		// A principal's own credentials and sessions (write:self): the
		// handlers check the target is the caller's.
		{Method: get, Pattern: "/self/keys", Scope: authn.ScopeWriteSelf, CLI: "auth key list", Handler: http.HandlerFunc(reg.ListOwnKeys)},
		{Method: post, Pattern: "/self/keys", Scope: authn.ScopeWriteSelf, CLI: "auth key create", Handler: http.HandlerFunc(reg.CreateOwnKey)},
		{Method: del, Pattern: "/self/keys/{key}", Scope: authn.ScopeWriteSelf, CLI: "auth key revoke", Handler: http.HandlerFunc(reg.RevokeOwnKey)},
		{Method: get, Pattern: "/self/identities", Scope: authn.ScopeWriteSelf, CLI: "auth identity list", Handler: http.HandlerFunc(reg.ListOwnIdentities)},
		{Method: del, Pattern: "/self/identities/{identity}", Scope: authn.ScopeWriteSelf, CLI: "auth identity remove", Handler: http.HandlerFunc(reg.RemoveOwnIdentity)},
		{Method: get, Pattern: "/self/sessions", Scope: authn.ScopeWriteSelf, CLI: "auth session list", Handler: http.HandlerFunc(reg.ListOwnSessions)},
		{Method: del, Pattern: "/self/sessions/{session}", Scope: authn.ScopeWriteSelf, CLI: "auth session end", Handler: http.HandlerFunc(reg.EndOwnSession)},
		// A key narrows its principal to a share policy (ADR-080 §2);
		// the caller binds its own keys here.
		{Method: put, Pattern: "/self/keys/{key}/policy", Scope: authn.ScopeWriteSelf, Exempt: waiverSharing, Handler: http.HandlerFunc(sh.BindOwnKeyPolicy)},

		// The approval queue (ADR-083 §9) under write:self, which every
		// principal holds: the request's own rule (requester, subject,
		// the kind's eligible approvers, the owner) decides who sees and
		// decides it, checked in the decision's transaction.
		{Method: get, Pattern: "/approvals", Scope: authn.ScopeWriteSelf, CLI: "approval list", Handler: http.HandlerFunc(apr.List)},
		{Method: get, Pattern: "/approvals/{id}", Scope: authn.ScopeWriteSelf, CLI: "approval show", Handler: http.HandlerFunc(apr.Get)},
		{Method: post, Pattern: "/approvals/{id}/approve", Scope: authn.ScopeWriteSelf, CLI: "approval approve", Handler: http.HandlerFunc(apr.Approve)},
		{Method: post, Pattern: "/approvals/{id}/reject", Scope: authn.ScopeWriteSelf, CLI: "approval reject", Handler: http.HandlerFunc(apr.Reject)},
		{Method: del, Pattern: "/approvals/{id}", Scope: authn.ScopeWriteSelf, CLI: "approval withdraw", Handler: http.HandlerFunc(apr.Withdraw)},

		// Steward access (ADR-083 §2, §3), absent unless steward.enabled
		// is on. Filing and elevating take request:steward; reading and
		// revoking take write:self and the grant's own rule (its
		// steward, its requester, approve:steward, the owner) decides.
		// Elevation is a browser session's only.
		{Method: post, Pattern: "/steward/grants", Scope: authn.ScopeRequestSteward, CLI: "steward request", Handler: http.HandlerFunc(sw.File), Gate: sw.enabled},
		{Method: get, Pattern: "/steward/grants", Scope: authn.ScopeWriteSelf, CLI: "steward list", Handler: http.HandlerFunc(sw.List), Gate: sw.enabled},
		{Method: get, Pattern: "/steward/grants/{id}", Scope: authn.ScopeWriteSelf, CLI: "steward show", Handler: http.HandlerFunc(sw.Get), Gate: sw.enabled},
		{Method: post, Pattern: "/steward/grants/{id}/revoke", Scope: authn.ScopeWriteSelf, CLI: "steward revoke", Handler: http.HandlerFunc(sw.Revoke), Gate: sw.enabled},
		{Method: post, Pattern: "/steward/grants/{id}/elevate", Scope: authn.ScopeRequestSteward, Exempt: permanentStewardElevation, Handler: http.HandlerFunc(sw.Elevate), Gate: sw.enabled},
		{Method: del, Pattern: "/steward/grants/{id}/elevate", Scope: authn.ScopeRequestSteward, Exempt: permanentStewardElevation, Handler: http.HandlerFunc(sw.EndElevation), Gate: sw.enabled},
	}
}
