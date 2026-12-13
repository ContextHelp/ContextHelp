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
// the minting token holds it); a test pins that route set too.
type apiRoute struct {
	// Method is the HTTP method; "" mounts the handler for every method.
	Method string
	// Pattern is the chi pattern relative to /api/v1.
	Pattern string
	// Scope is the scope a principal needs to reach the route.
	Scope   authn.Scope
	Handler http.Handler
	// Gate, when set, says per request whether the route exists: a
	// feature that is off answers 404 NOT_FOUND ahead of every other
	// check, as a path that was never mounted does.
	Gate func() bool
}

// RouteSpec is one apiRoutes entry without its handler: method, pattern
// and scope. The leak suite (internal/sharing/leaktest) enumerates the
// table through it.
type RouteSpec struct {
	// Method is the HTTP method; "" mounts the handler for every method.
	Method string
	// Pattern is the chi pattern relative to /api/v1.
	Pattern string
	// Scope is the scope a principal needs to reach the route.
	Scope authn.Scope
}

// APIRouteSpecs returns the /api/v1 route-to-scope table as specs, in
// table order. The table is static: only its handlers depend on the
// service and router config, and they are left out.
func APIRouteSpecs() []RouteSpec {
	routes := apiRoutes(nil, RouterConfig{})
	out := make([]RouteSpec, len(routes))
	for i, rt := range routes {
		out[i] = RouteSpec{Method: rt.Method, Pattern: rt.Pattern, Scope: rt.Scope}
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
		// Identity
		{Method: get, Pattern: "/whoami", Scope: authn.ScopeReadSystem, Handler: Whoami(rc.Auth != nil, rc.Sessions, rc.Registry, rc.Sharing)},

		// Objects
		{Method: get, Pattern: "/objects", Scope: authn.ScopeReadObjects, Handler: ListObjects(svc)},
		{Method: get, Pattern: "/objects/facets", Scope: authn.ScopeReadObjects, Handler: ObjectFacets(svc)},
		{Method: del, Pattern: "/objects/by-source", Scope: authn.ScopeDeleteObjects, Handler: DeleteBySource(svc)},
		// Legal and administrative holds.
		{Method: get, Pattern: "/holds", Scope: authn.ScopeDeleteObjects, Handler: ListHolds(svc)},
		{Method: post, Pattern: "/holds", Scope: authn.ScopeDeleteObjects, Handler: PlaceHold(svc)},
		{Method: del, Pattern: "/holds/{hold_id}", Scope: authn.ScopeDeleteObjects, Handler: ReleaseHold(svc)},
		{Method: get, Pattern: "/tags", Scope: authn.ScopeReadObjects, Handler: ListTags(svc)},

		// Suggestions for a capture draft: existing tags and entities
		// (and, with a model, new values). Feedback is the caller's own
		// state.
		{Method: get, Pattern: "/suggest/tags", Scope: authn.ScopeReadObjects, Handler: SuggestQuery(svc, service.SuggestKindTag, rc.Entitlements)},
		{Method: post, Pattern: "/suggest/tags", Scope: authn.ScopeReadObjects, Handler: SuggestDraft(svc, service.SuggestKindTag, rc.Entitlements)},
		{Method: get, Pattern: "/suggest/mentions", Scope: authn.ScopeReadObjects, Handler: SuggestQuery(svc, service.SuggestKindMention, rc.Entitlements)},
		{Method: post, Pattern: "/suggest/mentions", Scope: authn.ScopeReadObjects, Handler: SuggestDraft(svc, service.SuggestKindMention, rc.Entitlements)},
		{Method: get, Pattern: "/objects/{id}", Scope: authn.ScopeReadObjects, Handler: GetObject(svc)},
		{Method: get, Pattern: "/objects/{id}/related", Scope: authn.ScopeReadObjects, Handler: RelatedObjects(svc)},
		{Method: patch, Pattern: "/objects/{id}", Scope: authn.ScopeWriteObjects, Handler: UpdateObject(svc)},
		{Method: put, Pattern: "/objects/{id}/expiry", Scope: authn.ScopeWriteObjects, Handler: SetObjectExpiry(svc)},
		{Method: del, Pattern: "/objects/{id}/expiry", Scope: authn.ScopeWriteObjects, Handler: ClearObjectExpiry(svc)},
		{Method: del, Pattern: "/objects/{id}", Scope: authn.ScopeDeleteObjects, Handler: DeleteObject(svc)},
		{Method: post, Pattern: "/objects/{id}/reprocess", Scope: authn.ScopeWriteObjects, Handler: ReprocessObject(svc)},

		// Typed links between objects. A web UI session reads them
		// (read:objects) but never links or unlinks.
		{Method: post, Pattern: "/edges", Scope: authn.ScopeWriteObjects, Handler: CreateEdge(svc)},
		{Method: get, Pattern: "/objects/{id}/edges", Scope: authn.ScopeReadObjects, Handler: ObjectEdges(svc)},
		{Method: del, Pattern: "/edges", Scope: authn.ScopeDeleteEdges, Handler: DeleteEdges(svc)},

		// Content generation (ADR-090): content:generate reads a scope and
		// asks the content model; options.save also needs content:save.
		{Method: post, Pattern: "/content", Scope: authn.ScopeContentGenerate, Handler: Content(svc)},

		// Analyze
		{Method: post, Pattern: "/analyze", Scope: authn.ScopeWriteObjects, Handler: Analyze(svc)},

		// Jobs
		{Method: get, Pattern: "/jobs", Scope: authn.ScopeReadJobs, Handler: ListJobs(svc)},
		{Method: get, Pattern: "/jobs/{id}", Scope: authn.ScopeReadJobs, Handler: GetJob(svc)},
		{Method: post, Pattern: "/jobs/{id}/retry", Scope: authn.ScopeWriteJobs, Handler: RetryJob(svc)},
		{Method: post, Pattern: "/jobs/{id}/cancel", Scope: authn.ScopeCancelJobs, Handler: CancelJob(svc)},

		// Search
		{Method: get, Pattern: "/search", Scope: authn.ScopeReadObjects, Handler: Search(svc)},
		{Method: post, Pattern: "/find", Scope: authn.ScopeReadObjects, Handler: Find(svc, rc.Semantic)},
		// Related objects for a capture draft; the draft rides in the body.
		{Method: post, Pattern: "/related", Scope: authn.ScopeReadObjects, Handler: RelatedDraft(svc, rc.Semantic)},
		{Method: get, Pattern: "/search/graph", Scope: authn.ScopeReadObjects,
			Handler: SearchGraph(svc, rc.Semantic, GateEntityVisibility(rc.Entitlements))},

		// Entities. The entity-serving surface is where inbound
		// entitlements and metering bite for every principal but the owner.
		{Method: get, Pattern: "/entities", Scope: authn.ScopeReadObjects, Handler: ListEntities(svc, rc.Entitlements)},
		// Static, so it wins over /entities/{slug}; an entity whose slug
		// is "resolve" resolves through ?mention=resolve.
		{Method: get, Pattern: "/entities/resolve", Scope: authn.ScopeReadObjects, Handler: ResolveEntity(svc, rc.Entitlements)},
		{Method: get, Pattern: "/entities/{slug}", Scope: authn.ScopeReadObjects, Handler: GetEntity(svc, rc.Entitlements)},
		{Method: get, Pattern: "/entities/{slug}/backlinks", Scope: authn.ScopeReadObjects, Handler: EntityBacklinks(svc, rc.Entitlements)},
		{Method: get, Pattern: "/entities/{slug}/stance", Scope: authn.ScopeReadObjects, Handler: EntityStanceSpread(svc)},
		// Thin sync: promote a thin entity to full on demand.
		{Method: post, Pattern: "/entities/{slug}/pull", Scope: authn.ScopeWriteObjects, Handler: PullEntity(svc, rc.Entitlements)},
		// Thin sync: trigger entity index sync for a registry.
		{Method: post, Pattern: "/entities/registry-sync", Scope: authn.ScopeSyncRegistries, Handler: SyncRegistryEntities(svc)},
		// Approval queue: entities untrusted registries served. Admin
		// only, listing included: the payloads are unreviewed content
		// from registries the instance does not trust. Static, so the
		// GET wins over /entities/{slug}.
		{Method: get, Pattern: "/entities/registry-pending", Scope: authn.ScopeSyncRegistries, Handler: ListPendingEntities(svc)},
		{Method: post, Pattern: "/entities/registry-pending/approve", Scope: authn.ScopeSyncRegistries, Handler: ApprovePendingEntities(svc)},
		{Method: post, Pattern: "/entities/registry-pending/reject", Scope: authn.ScopeSyncRegistries, Handler: RejectPendingEntities(svc)},

		// Entity pages, the topic index and stats. Reads are knowledge
		// reads a browser session may make; refresh and rebuild write.
		{Method: get, Pattern: "/pages", Scope: authn.ScopeReadObjects, Handler: ListPages(svc)},
		{Method: get, Pattern: "/pages/{slug}", Scope: authn.ScopeReadObjects, Handler: GetPage(svc)},
		{Method: post, Pattern: "/pages/{slug}/refresh", Scope: authn.ScopeWriteObjects, Handler: RefreshPage(svc)},
		{Method: get, Pattern: "/topic-index", Scope: authn.ScopeReadObjects, Handler: GetTopicIndex(svc)},
		{Method: get, Pattern: "/topic-index/{topic}", Scope: authn.ScopeReadObjects, Handler: GetTopicEntries(svc)},
		{Method: post, Pattern: "/topic-index", Scope: authn.ScopeWriteObjects, Handler: RebuildTopicIndex(svc)},
		{Method: get, Pattern: "/stats", Scope: authn.ScopeReadObjects, Handler: Stats(svc, rc.Entitlements)},

		// Pipelines
		{Method: post, Pattern: "/pipelines", Scope: authn.ScopeAdminPipelines, Handler: CreatePipeline(svc)},
		{Method: get, Pattern: "/pipelines", Scope: authn.ScopeReadPipelines, Handler: ListPipelines(svc)},
		{Method: get, Pattern: "/pipelines/{name}", Scope: authn.ScopeReadPipelines, Handler: GetPipeline(svc)},
		{Method: del, Pattern: "/pipelines/{name}", Scope: authn.ScopeAdminPipelines, Handler: DeletePipeline(svc)},
		{Method: post, Pattern: "/pipelines/{name}/archive", Scope: authn.ScopeAdminPipelines, Handler: ArchivePipeline(svc)},
		{Method: post, Pattern: "/pipelines/{name}/unarchive", Scope: authn.ScopeAdminPipelines, Handler: UnarchivePipeline(svc)},
		{Method: post, Pattern: "/pipelines/enqueue", Scope: authn.ScopeWriteObjects, Handler: Enqueue(svc)},

		// Steps
		{Method: get, Pattern: "/steps", Scope: authn.ScopeReadPipelines, Handler: ListSteps(svc)},
		{Method: get, Pattern: "/steps/{name}", Scope: authn.ScopeReadPipelines, Handler: GetStep(svc)},
		{Method: post, Pattern: "/steps/install", Scope: authn.ScopeAdminSteps, Handler: InstallStep(svc)},
		{Method: del, Pattern: "/steps/{name}", Scope: authn.ScopeAdminSteps, Handler: UninstallStep(svc)},

		// Registries
		{Method: post, Pattern: "/steps/registries/fetch", Scope: authn.ScopeSyncRegistries, Handler: FetchRegistry(svc)},
		{Method: post, Pattern: "/steps/registries/{url}/update", Scope: authn.ScopeSyncRegistries, Handler: UpdateRegistry(svc)},
		{Method: get, Pattern: "/steps/registries", Scope: authn.ScopeReadRegistries, Handler: ListRegistries(svc)},

		// Feeds
		{Method: post, Pattern: "/feeds", Scope: authn.ScopeWriteFeeds, Handler: CreateFeed(svc)},
		{Method: get, Pattern: "/feeds", Scope: authn.ScopeReadFeeds, Handler: ListFeeds(svc)},
		{Method: post, Pattern: "/feeds/sync", Scope: authn.ScopeWriteFeeds, Handler: SyncAllFeeds(svc)},
		{Method: post, Pattern: "/feeds/{id}/sync", Scope: authn.ScopeWriteFeeds, Handler: SyncFeed(svc)},
		{Method: del, Pattern: "/feeds/{id}", Scope: authn.ScopeDeleteFeeds, Handler: DeleteFeed(svc)},

		// Import
		{Method: post, Pattern: "/import", Scope: authn.ScopeWriteObjects, Handler: CreateImport(svc)},
		{Method: get, Pattern: "/import/{id}", Scope: authn.ScopeReadJobs, Handler: GetImport(svc)},

		// Importers
		{Method: post, Pattern: "/importers/dropbox/run", Scope: authn.ScopeWriteObjects, Handler: RunDropboxImport(svc)},
		{Method: post, Pattern: "/importers/slack/run", Scope: authn.ScopeWriteObjects, Handler: RunSlackImport(svc)},
		{Method: post, Pattern: "/importers/discord/run", Scope: authn.ScopeWriteObjects, Handler: RunDiscordImport(svc)},
		{Method: get, Pattern: "/importers/runs/{id}", Scope: authn.ScopeReadJobs, Handler: GetImporterRun(svc)},

		// System
		{Method: get, Pattern: "/system/reminders", Scope: authn.ScopeReadSystem, Handler: ListReminders(svc)},
		{Method: post, Pattern: "/system/reminders/{id}/dismiss", Scope: authn.ScopeWriteSystem, Handler: DismissReminder(svc)},

		// Watches. Mutations are admin-only: a server-side watch reads
		// the server's filesystem.
		{Method: post, Pattern: "/watches", Scope: authn.ScopeAdminWatches, Handler: CreateWatch(svc, mgr)},
		{Method: get, Pattern: "/watches", Scope: authn.ScopeReadWatches, Handler: ListWatches(svc)},
		{Method: get, Pattern: "/watches/{id}", Scope: authn.ScopeReadWatches, Handler: GetWatch(svc)},
		{Method: patch, Pattern: "/watches/{id}", Scope: authn.ScopeAdminWatches, Handler: UpdateWatch(svc, mgr)},
		{Method: del, Pattern: "/watches/{id}", Scope: authn.ScopeAdminWatches, Handler: DeleteWatch(svc, mgr)},
		{Method: post, Pattern: "/watches/{id}/pause", Scope: authn.ScopeAdminWatches, Handler: PauseWatch(mgr)},
		{Method: post, Pattern: "/watches/{id}/resume", Scope: authn.ScopeAdminWatches, Handler: ResumeWatch(mgr)},
		{Method: get, Pattern: "/watches/{id}/files", Scope: authn.ScopeReadWatches, Handler: ListWatchFiles(svc)},

		// Inbox
		{Method: post, Pattern: "/inbox", Scope: authn.ScopeWriteInbox, Handler: CaptureInbox(svc)},
		{Method: get, Pattern: "/inbox", Scope: authn.ScopeReadInbox, Handler: ListInbox(svc)},
		{Method: get, Pattern: "/inbox/queue", Scope: authn.ScopeReadInbox, Handler: ListInboxQueue(svc)},
		{Method: post, Pattern: "/inbox/clear", Scope: authn.ScopeProcessInbox, Handler: ClearInbox(svc)},
		{Method: post, Pattern: "/inbox/{id}/triage", Scope: authn.ScopeProcessInbox, Handler: TriageInbox(svc)},
		{Method: post, Pattern: "/inbox/{id}/discard", Scope: authn.ScopeProcessInbox, Handler: DiscardInbox(svc)},

		// SSE event stream (real-time updates)
		{Method: get, Pattern: "/events", Scope: authn.ScopeReadObjects, Handler: HandleSSE(svc, rc.SSE)},

		// Aliases (core alias store)
		{Method: post, Pattern: "/aliases", Scope: authn.ScopeWriteObjects, Handler: CreateAlias(svc)},
		{Method: get, Pattern: "/aliases", Scope: authn.ScopeReadObjects, Handler: ListAliases(svc)},
		{Method: get, Pattern: "/aliases/{alias}", Scope: authn.ScopeReadObjects, Handler: ResolveAlias(svc)},
		{Method: del, Pattern: "/aliases/{alias}", Scope: authn.ScopeDeleteAliases, Handler: DeleteAlias(svc)},

		// Capture (browser extension)
		{Method: post, Pattern: "/capture/page", Scope: authn.ScopeWriteObjects, Handler: CapturePage(svc)},
		{Method: post, Pattern: "/capture/selection", Scope: authn.ScopeWriteObjects, Handler: CaptureSelection(svc)},
		{Method: post, Pattern: "/capture/element", Scope: authn.ScopeWriteObjects, Handler: CaptureElement(svc)},
		{Method: post, Pattern: "/capture/item", Scope: authn.ScopeWriteObjects, Handler: CaptureItem(svc)},
		{Method: post, Pattern: "/capture/preview", Scope: authn.ScopeWriteObjects, Handler: CapturePreview(svc)},
		{Method: get, Pattern: "/capture/recent", Scope: authn.ScopeReadJobs, Handler: ListRecentCaptures(svc)},
		{Method: get, Pattern: "/captures", Scope: authn.ScopeReadObjects, Handler: PageCaptures(svc)},
		// Items of a list object (item captures)
		{Method: get, Pattern: "/lists/{id}/items", Scope: authn.ScopeReadObjects, Handler: ListItems(svc)},

		// Focus profiles (configuration)
		{Method: get, Pattern: "/profiles", Scope: authn.ScopeReadObjects, Handler: ListProfiles(rc)},

		// Saved searches
		{Method: post, Pattern: "/saved-searches", Scope: authn.ScopeWriteObjects, Handler: CreateSavedSearch(svc)},
		{Method: get, Pattern: "/saved-searches", Scope: authn.ScopeReadObjects, Handler: ListSavedSearches(svc)},
		{Method: get, Pattern: "/saved-searches/{name}", Scope: authn.ScopeReadObjects, Handler: GetSavedSearch(svc)},
		{Method: del, Pattern: "/saved-searches/{name}", Scope: authn.ScopeDeleteSearches, Handler: DeleteSavedSearch(svc)},

		// Search history
		{Method: get, Pattern: "/search-history", Scope: authn.ScopeReadObjects, Handler: ListSearchHistory(svc)},
		{Method: del, Pattern: "/search-history", Scope: authn.ScopeDeleteSearches, Handler: ClearSearchHistory(svc)},

		// Audit log, and the read audit of shared viewers (ADR-080 §9).
		{Method: get, Pattern: "/audit-log", Scope: authn.ScopeAdminAudit, Handler: ListAuditLog(svc)},
		{Method: get, Pattern: "/share/audit", Scope: authn.ScopeAdminAudit, Handler: http.HandlerFunc(sh.ListShareAudit)},

		// Federation push needs write:objects AND, on non-private
		// instances, a peer principal: an inbound push authenticates
		// with a peer's API key (ADR-079 §1), never with any principal.
		{Method: post, Pattern: "/federation/push", Scope: authn.ScopeWriteObjects,
			Handler: FederationPush(svc, rc.RequirePeerPrincipal)},

		// MCP read surface (ADR-068): JSON-RPC 2.0 over POST, mounted
		// as a sibling of the REST routes. Tool dispatch happens inside
		// the handler; every tool is a read.
		{Pattern: "/mcp/", Scope: authn.ScopeReadMCP, Handler: mountMCP(svc, rc.Semantic)},
		{Pattern: "/mcp", Scope: authn.ScopeReadMCP, Handler: mountMCP(svc, rc.Semantic)},

		// Web UI sign-in: mint a login code (a token signs a browser in
		// as itself), sign the browser out. GET /whoami describes the
		// session.
		{Method: post, Pattern: "/ui/login-codes", Scope: authn.ScopeReadUI, Handler: http.HandlerFunc(ui.mintCode)},
		{Method: del, Pattern: "/ui/session", Scope: authn.ScopeSignoutUI, Handler: http.HandlerFunc(ui.signOut)},

		// Principal registry (ADR-079 §5). admin:principals manages
		// every principal, its identities and keys, and mints sign-in
		// links; admin:shares mints invites (ADR-080).
		{Method: get, Pattern: "/principals", Scope: authn.ScopeAdminPrincipals, Handler: http.HandlerFunc(reg.ListPrincipals)},
		{Method: post, Pattern: "/principals", Scope: authn.ScopeAdminPrincipals, Handler: http.HandlerFunc(reg.CreatePrincipal)},
		{Method: get, Pattern: "/principals/{id}", Scope: authn.ScopeAdminPrincipals, Handler: http.HandlerFunc(reg.GetPrincipal)},
		{Method: post, Pattern: "/principals/{id}/suspend", Scope: authn.ScopeAdminPrincipals, Handler: http.HandlerFunc(reg.SuspendPrincipal)},
		{Method: post, Pattern: "/principals/{id}/revoke", Scope: authn.ScopeAdminPrincipals, Handler: http.HandlerFunc(reg.RevokePrincipal)},
		{Method: post, Pattern: "/principals/{id}/links", Scope: authn.ScopeAdminPrincipals, Handler: http.HandlerFunc(ui.mintLink)},
		{Method: get, Pattern: "/principals/{id}/identities", Scope: authn.ScopeAdminPrincipals, Handler: http.HandlerFunc(reg.ListIdentities)},
		{Method: post, Pattern: "/principals/{id}/identities", Scope: authn.ScopeAdminPrincipals, Handler: http.HandlerFunc(reg.AddIdentity)},
		{Method: del, Pattern: "/principals/{id}/identities/{identity}", Scope: authn.ScopeAdminPrincipals, Handler: http.HandlerFunc(reg.RemoveIdentity)},
		{Method: get, Pattern: "/principals/{id}/keys", Scope: authn.ScopeAdminPrincipals, Handler: http.HandlerFunc(reg.ListPrincipalKeys)},
		{Method: post, Pattern: "/principals/{id}/keys", Scope: authn.ScopeAdminPrincipals, Handler: http.HandlerFunc(reg.CreatePrincipalKey)},
		{Method: del, Pattern: "/principals/{id}/keys/{key}", Scope: authn.ScopeAdminPrincipals, Handler: http.HandlerFunc(reg.RevokePrincipalKey)},
		{Method: post, Pattern: "/share/invites", Scope: authn.ScopeAdminShares, Handler: http.HandlerFunc(ui.mintInvite)},

		// Topic subscriptions (ADR-089): the owner's multi-use signup
		// tickets, and a reader's own subscriptions.
		{Method: post, Pattern: "/share/signup-tickets", Scope: authn.ScopeAdminShares, Handler: tp.on(tp.MintSignupTicket)},
		{Method: get, Pattern: "/share/signup-tickets", Scope: authn.ScopeAdminShares, Handler: tp.on(tp.ListSignupTickets)},
		{Method: del, Pattern: "/share/signup-tickets/{id}", Scope: authn.ScopeAdminShares, Handler: tp.on(tp.RevokeSignupTicket)},
		{Method: get, Pattern: "/self/subscriptions", Scope: authn.ScopeWriteSelf, Handler: tp.on(tp.ListSubscriptions)},
		{Method: del, Pattern: "/self/subscriptions/{topic}", Scope: authn.ScopeWriteSelf, Handler: tp.on(tp.Unsubscribe)},
		{Method: del, Pattern: "/self", Scope: authn.ScopeWriteSelf, Handler: tp.on(tp.DeleteSelf)},

		// Sharing registry (ADR-080 §11): audiences and members, share
		// policies, the built-in templates, grants, the per-principal
		// ceiling and the policy a key narrows to, under admin:shares.
		{Method: get, Pattern: "/share/audiences", Scope: authn.ScopeAdminShares, Handler: http.HandlerFunc(sh.ListAudiences)},
		{Method: post, Pattern: "/share/audiences", Scope: authn.ScopeAdminShares, Handler: http.HandlerFunc(sh.CreateAudience)},
		{Method: get, Pattern: "/share/audiences/{audience}", Scope: authn.ScopeAdminShares, Handler: http.HandlerFunc(sh.GetAudience)},
		{Method: put, Pattern: "/share/audiences/{audience}/members/{principal}", Scope: authn.ScopeAdminShares, Handler: http.HandlerFunc(sh.AddMember)},
		{Method: del, Pattern: "/share/audiences/{audience}/members/{principal}", Scope: authn.ScopeAdminShares, Handler: http.HandlerFunc(sh.RemoveMember)},
		{Method: get, Pattern: "/share/policies", Scope: authn.ScopeAdminShares, Handler: http.HandlerFunc(sh.ListPolicies)},
		{Method: post, Pattern: "/share/policies", Scope: authn.ScopeAdminShares, Handler: http.HandlerFunc(sh.CreatePolicy)},
		{Method: get, Pattern: "/share/policies/{policy}", Scope: authn.ScopeAdminShares, Handler: http.HandlerFunc(sh.GetPolicy)},
		{Method: put, Pattern: "/share/policies/{policy}", Scope: authn.ScopeAdminShares, Handler: http.HandlerFunc(sh.UpdatePolicy)},
		{Method: get, Pattern: "/share/templates", Scope: authn.ScopeAdminShares, Handler: http.HandlerFunc(sh.ListTemplates)},
		{Method: post, Pattern: "/share/templates/{name}", Scope: authn.ScopeAdminShares, Handler: http.HandlerFunc(sh.InstallTemplate)},
		{Method: get, Pattern: "/share/grants", Scope: authn.ScopeAdminShares, Handler: http.HandlerFunc(sh.ListGrants)},
		{Method: post, Pattern: "/share/grants", Scope: authn.ScopeAdminShares, Handler: http.HandlerFunc(sh.CreateGrant)},
		{Method: del, Pattern: "/share/grants/{grant}", Scope: authn.ScopeAdminShares, Handler: http.HandlerFunc(sh.RevokeGrant)},
		{Method: get, Pattern: "/principals/{id}/ceiling", Scope: authn.ScopeAdminShares, Handler: http.HandlerFunc(sh.GetCeiling)},
		{Method: put, Pattern: "/principals/{id}/ceiling", Scope: authn.ScopeAdminShares, Handler: http.HandlerFunc(sh.SetCeiling)},
		{Method: put, Pattern: "/share/keys/{key}/policy", Scope: authn.ScopeAdminShares, Handler: http.HandlerFunc(sh.BindKeyPolicy)},

		// A principal's own credentials and sessions (write:self): the
		// handlers check the target is the caller's.
		{Method: get, Pattern: "/self/keys", Scope: authn.ScopeWriteSelf, Handler: http.HandlerFunc(reg.ListOwnKeys)},
		{Method: post, Pattern: "/self/keys", Scope: authn.ScopeWriteSelf, Handler: http.HandlerFunc(reg.CreateOwnKey)},
		{Method: del, Pattern: "/self/keys/{key}", Scope: authn.ScopeWriteSelf, Handler: http.HandlerFunc(reg.RevokeOwnKey)},
		{Method: get, Pattern: "/self/identities", Scope: authn.ScopeWriteSelf, Handler: http.HandlerFunc(reg.ListOwnIdentities)},
		{Method: del, Pattern: "/self/identities/{identity}", Scope: authn.ScopeWriteSelf, Handler: http.HandlerFunc(reg.RemoveOwnIdentity)},
		{Method: get, Pattern: "/self/sessions", Scope: authn.ScopeWriteSelf, Handler: http.HandlerFunc(reg.ListOwnSessions)},
		{Method: del, Pattern: "/self/sessions/{session}", Scope: authn.ScopeWriteSelf, Handler: http.HandlerFunc(reg.EndOwnSession)},
		// A key narrows its principal to a share policy (ADR-080 §2);
		// the caller binds its own keys here.
		{Method: put, Pattern: "/self/keys/{key}/policy", Scope: authn.ScopeWriteSelf, Handler: http.HandlerFunc(sh.BindOwnKeyPolicy)},

		// The approval queue (ADR-083 §9) under write:self, which every
		// principal holds: the request's own rule (requester, subject,
		// the kind's eligible approvers, the owner) decides who sees and
		// decides it, checked in the decision's transaction.
		{Method: get, Pattern: "/approvals", Scope: authn.ScopeWriteSelf, Handler: http.HandlerFunc(apr.List)},
		{Method: get, Pattern: "/approvals/{id}", Scope: authn.ScopeWriteSelf, Handler: http.HandlerFunc(apr.Get)},
		{Method: post, Pattern: "/approvals/{id}/approve", Scope: authn.ScopeWriteSelf, Handler: http.HandlerFunc(apr.Approve)},
		{Method: post, Pattern: "/approvals/{id}/reject", Scope: authn.ScopeWriteSelf, Handler: http.HandlerFunc(apr.Reject)},
		{Method: del, Pattern: "/approvals/{id}", Scope: authn.ScopeWriteSelf, Handler: http.HandlerFunc(apr.Withdraw)},

		// Steward access (ADR-083 §2, §3), absent unless steward.enabled
		// is on. Filing and elevating take request:steward; reading and
		// revoking take write:self and the grant's own rule (its
		// steward, its requester, approve:steward, the owner) decides.
		// Elevation is a browser session's only.
		{Method: post, Pattern: "/steward/grants", Scope: authn.ScopeRequestSteward, Handler: http.HandlerFunc(sw.File), Gate: sw.enabled},
		{Method: get, Pattern: "/steward/grants", Scope: authn.ScopeWriteSelf, Handler: http.HandlerFunc(sw.List), Gate: sw.enabled},
		{Method: get, Pattern: "/steward/grants/{id}", Scope: authn.ScopeWriteSelf, Handler: http.HandlerFunc(sw.Get), Gate: sw.enabled},
		{Method: post, Pattern: "/steward/grants/{id}/revoke", Scope: authn.ScopeWriteSelf, Handler: http.HandlerFunc(sw.Revoke), Gate: sw.enabled},
		{Method: post, Pattern: "/steward/grants/{id}/elevate", Scope: authn.ScopeRequestSteward, Handler: http.HandlerFunc(sw.Elevate), Gate: sw.enabled},
		{Method: del, Pattern: "/steward/grants/{id}/elevate", Scope: authn.ScopeRequestSteward, Handler: http.HandlerFunc(sw.EndElevation), Gate: sw.enabled},
	}
}
