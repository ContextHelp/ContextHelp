package http

import (
	"context"
	"io/fs"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/ideacrafterslabs/ctxt/internal/approval"
	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/mcp"
	"github.com/ideacrafterslabs/ctxt/internal/registry"
	"github.com/ideacrafterslabs/ctxt/internal/retrieval"
	"github.com/ideacrafterslabs/ctxt/internal/security"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/signup"
	"github.com/ideacrafterslabs/ctxt/internal/steward"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/ui"
	"github.com/ideacrafterslabs/ctxt/internal/watcher"
)

// RouterConfig bundles optional router wiring so the constructor
// signature stops growing per feature.
type RouterConfig struct {
	// DevCORS enables CORS for http://localhost:5173 (Vite dev server).
	DevCORS bool
	// Watcher is optional (nil-safe); nil disables live watch management
	// but keeps CRUD.
	Watcher *watcher.Manager
	// SSE tunes GET /api/v1/events; the zero value is the production
	// setting.
	SSE SSEConfig
	// Probes injects runtime healthcheck signals into /healthz.
	Probes HealthzProbes
	// Auth guards the /api/v1 route table (MCP mount included) behind
	// the configured method chain. nil = no inbound auth (private
	// instance). Health endpoints and static UI assets stay open for
	// probes.
	Auth *authn.Chain
	// Security receives auth-failure and ACL-denial events. nil = no
	// security event recording.
	Security *security.Emitter
	// Entitlements gates the entity-serving surface behind per-principal
	// namespace grants and metering quotas. nil = no inbound
	// entitlement enforcement (private instance).
	Entitlements *registry.InboundGate
	// RequirePeerPrincipal makes the push route accept only a principal
	// of kind peer (non-private instances): a federation push carries a
	// peer's API key, never any authenticated principal's.
	RequirePeerPrincipal bool
	// RedactHealthz hides the verbose /healthz envelope (version, queue
	// depths, upgrade progress) from unauthenticated callers — public
	// instances set it. Bare /health stays open for LB probes either way.
	RedactHealthz bool
	// Semantic reaches the default embedding model's index for
	// POST /find: the model registry and the provider resolver of the
	// host dpkms runs on. The zero value has no model, so vector and
	// hybrid finds answer full-text only and report no_default_model.
	Semantic retrieval.SemanticSource
	// Hosts, when set, rejects every request whose Host header is not
	// on the list, on every route (routes added to the returned router
	// later included). nil = no Host check.
	Hosts *HostAllowlist
	// Sessions enables web UI sign-in (login codes, session cookies)
	// on an authenticated instance; Auth must then run the session
	// method (Sessions.Method). nil = no browser sessions.
	Sessions *authn.Sessions
	// SessionRecheck is how often an open event stream re-checks its
	// session; zero means DefaultSessionRecheck.
	SessionRecheck time.Duration
	// Registry is the principal registry the principal, identity and
	// key routes read and write (ADR-079 §5), and Keys mints and
	// revokes the registry's API keys. nil = those routes answer 404.
	Registry storage.AuthStore
	Keys     *authn.Keys
	// Sharing is the sharing registry the audience, policy, grant and
	// ceiling routes manage (ADR-080 §11) and whoami reports grants
	// from. nil = those routes answer 404.
	Sharing storage.SharingStore
	// Tickets mints and redeems invite and sign-in links; SignIn lists
	// the ceremonies server.auth.sign_in allows and PublicURL is the
	// base of every link. nil Tickets = no link ceremony.
	Tickets   *authn.Tickets
	SignIn    []string
	PublicURL string
	// SignupTickets and Topics serve the owner's signup tickets, the
	// reader's subscriptions and the signup route (ADR-089); nil
	// SignupTickets = those routes answer 404.
	SignupTickets *authn.SignupTickets
	Topics        TopicConfig
	// Signup, when set, mounts the public signup route (ADR-089).
	Signup *signup.Service
	// SignupOrigins are the browser origins allowed to post to it.
	SignupOrigins []string
	// ReadLimiter limits the reads of non-owner principals (ADR-089
	// D10); nil = no limit.
	ReadLimiter *ReadLimiter
	// CeremonyLimiter rate limits the sign-in ceremonies (login-code
	// exchange, invite and link redemption) per client address; nil
	// means NewAddrLimiter's defaults.
	CeremonyLimiter *AddrLimiter
	// StrictSharing makes the visibility backstop answer 500 on a hit
	// instead of stripping it (dpkms serve --strict-sharing; every
	// test instance). A hit is a bug in the scoped reads or the render
	// layer, and a strict instance makes it loud.
	StrictSharing bool
	// Audit receives one read audit entry per non-owner request
	// (ADR-080 §9); nil logs nothing.
	Audit *sharing.AuditWriter
	// Access, when set, serves the routes an external authority calls to
	// provision access (bos.access/v1) and its profile.
	Access AccessReceiver
	// AuditLog receives one entry per set applied or refused, and one per
	// change made through the sharing routes (audiences, members,
	// policies, grants, ceilings, key bindings, invites; ADR-080 §9); nil
	// logs nothing.
	AuditLog storage.AuditStore
	// AccessPrincipal is the one principal (id) allowed to provision access
	// and AccessScope the full scope address it provisions; both must be set
	// or the routes refuse every call.
	AccessPrincipal string
	AccessScope     string
	// Approvals is the shared approval mechanism (ADR-083 §9) the
	// /approvals routes serve. nil = those routes answer 404.
	Approvals *approval.Service
	// Stewards is the grant half of steward access (ADR-083 §2): the
	// grants the /steward routes list, show and revoke, and the
	// settings that switch the routes on. The routes file their requests
	// on Approvals and elevate through Sessions. nil, no Approvals, or
	// steward.enabled off = every /steward route answers 404.
	Stewards *steward.Service
}

// NewRouter creates the HTTP router with all routes and middleware.
// devCORS enables CORS for http://localhost:5173 (Vite dev server).
// mgr is optional (nil-safe); nil disables live watch management but keeps CRUD.
//
// The /healthz endpoint is registered with zero-valued HealthzProbes;
// callers (dpkms serve) that want richer signals (version, gRPC probe,
// watcher introspection) should use NewRouterWithConfig instead.
func NewRouter(svc *service.Service, devCORS bool, mgr *watcher.Manager) chi.Router {
	return NewRouterWithConfig(svc, RouterConfig{DevCORS: devCORS, Watcher: mgr})
}

// NewRouterWithProbes keeps the pre-RouterConfig constructor shape for
// callers that only inject healthcheck probes.
func NewRouterWithProbes(svc *service.Service, devCORS bool, mgr *watcher.Manager, probes HealthzProbes) chi.Router {
	return NewRouterWithConfig(svc, RouterConfig{DevCORS: devCORS, Watcher: mgr, Probes: probes})
}

// NewRouterWithConfig is the full constructor used by dpkms serve.
func NewRouterWithConfig(svc *service.Service, rc RouterConfig) chi.Router {
	probes := rc.Probes

	r := chi.NewRouter()

	r.Use(RequestID)
	r.Use(Recoverer)
	if rc.Hosts != nil {
		r.Use(rc.Hosts.Middleware)
	}
	r.Use(UISecurityHeaders)
	r.Use(CORS(rc.DevCORS))
	r.Use(CrossOriginGuard(rc.DevCORS))
	r.Use(RequireJSONBody)
	if rc.Security != nil {
		r.Use(WithSecurityEvents(rc.Security))
	}

	// The probes sit outside the authenticated table and report the
	// instance's own state (storage health, queue depth, watchers),
	// never a principal's rows, so they read as the owner, as every
	// caller did before reads were scoped; RedactHealthz still keeps
	// the envelope from anonymous callers on public instances.
	r.With(WithViewer(sharing.Unrestricted)).Get("/health", Health(svc))
	if rc.RedactHealthz {
		r.With(WithViewer(sharing.Unrestricted)).Get("/healthz", RedactedHealthz(svc, probes, rc.Auth))
	} else {
		r.With(WithViewer(sharing.Unrestricted)).Get("/healthz", Healthz(svc, probes))
	}
	r.Get("/manifest.json", ManifestJSON())

	// Web UI sign-in ceremonies, each rate limited per client address:
	// login code → session cookie (ui_session.go), invite and sign-in
	// link → session cookie (ui_ceremony.go).
	uiSessions := newUISessionRoutes(rc)
	limiter := rc.CeremonyLimiter
	if limiter == nil {
		limiter = NewAddrLimiter(0, 0, nil)
	}
	limited := r.With(LimitByAddr(limiter, rc.Security))
	limited.Post("/ui/auth/session", uiSessions.exchange)
	limited.Post(InvitePath+"/session", uiSessions.redeemInvite)
	limited.Post(SignInPath+"/session", uiSessions.redeemLink)
	if rc.Signup != nil {
		sr := &signupRoute{svc: rc.Signup, origins: rc.SignupOrigins}
		limited.Post(SignupPath, sr.post)
		limited.Options(SignupPath, sr.preflight)
	}

	// GET|HEAD /ui → redirect to /ui/
	uiRoot := func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/ui/", http.StatusMovedPermanently)
	}
	r.Get("/ui", uiRoot)
	r.Head("/ui", uiRoot)

	// GET|HEAD /ui/* → embedded SPA: files as-is, client routes get
	// the shell, missing assets 404.
	distFS, err := fs.Sub(ui.FS, "dist")
	if err != nil {
		panic("ui: failed to sub embedded FS: " + err.Error())
	}
	spa := http.StripPrefix("/ui", SPAHandler(distFS))
	r.Get("/ui/*", spa.ServeHTTP)
	r.Head("/ui/*", spa.ServeHTTP)

	// GET|HEAD /ui/searchgraph/ → embedded search-graph viewer, ahead of
	// the SPA fallback; /ui/searchgraph redirects with its query.
	mountSearchGraphViewer(r)
	mountReaderPage(r)

	r.NotFound(func(w http.ResponseWriter, req *http.Request) {
		WriteError(w, http.StatusNotFound, CodeNotFound, "resource not found")
	})

	r.Route("/api/v1", func(r chi.Router) {
		// Inbound authentication ahead of the whole route table
		// (REST, SSE, federation push, and the MCP mount all inherit
		// it). Method-agnostic by construction: the middleware
		// consumes the authn.Chain, never a scheme.
		if rc.Auth != nil {
			r.Use(RequireAuth(rc.Auth, rc.Security, rc.DevCORS, svc.Viewers(), rc.Sessions, rc.Audit))
			r.Use(SessionGuard(rc.Sessions, rc.SessionRecheck))
		} else {
			// Private instance: no principal, but every caller is the
			// owner and reads unscoped. The viewer is attached here,
			// where RequireAuth would attach it, so the route table
			// below (MCP mount included) never runs without one.
			r.Use(WithViewer(sharing.Unrestricted))
		}
		// No route here acts for the access authority: it acts through
		// the access routes only (its obligations), so the service refuses
		// the authority's source and its records to every caller of this
		// mount, the private instance's owner and the authority peer
		// included.
		r.Use(UpgradeHeader(probes.Upgrade))
		mountAPIRoutes(r, apiRoutes(svc, rc), rc, svc.Viewers())
	})

	if rc.Access != nil {
		mountAccessRoutes(r, rc, svc)
	}

	return r
}

// mountAccessRoutes mounts the access provisioning and obligations routes of
// the authority beside /api/v1, behind the same authentication.
func mountAccessRoutes(r chi.Router, rc RouterConfig, svc *service.Service) {
	a := accessRoutes{rc: rc, rcv: rc.Access}
	ob := newObligationRoutes(svc)
	authMiddleware := func(r chi.Router) {
		if rc.Auth != nil {
			r.Use(RequireAuth(rc.Auth, rc.Security, rc.DevCORS, svc.Viewers(), rc.Sessions, rc.Audit))
		} else {
			r.Use(WithViewer(sharing.Unrestricted))
		}
	}
	r.Route(accessPrefix, func(r chi.Router) {
		authMiddleware(r)
		r.Get("/profile", a.route(http.MethodGet, "/profile", a.profile))
		r.Put("/access/{business}", a.route(http.MethodPut, "/access/{business}", a.apply))
		r.Patch("/access/{business}", a.route(http.MethodPatch, "/access/{business}", a.apply))
		r.Get("/access/{business}/state", a.route(http.MethodGet, "/access/{business}/state", a.state))
		r.Post("/obligations", a.route(http.MethodPost, "/obligations", ob.submit))
		r.Get("/obligations/{id}", a.route(http.MethodGet, "/obligations/{id}", ob.status))
	})
	// Well-known peer profile discovery alias (bos.peer/v1).
	r.Group(func(r chi.Router) {
		authMiddleware(r)
		r.Get("/.well-known/bos-peer", a.route(http.MethodGet, "/profile", a.profile))
	})
}

// mountAPIRoutes mounts the route-to-scope table. With an auth
// provider, every route except the federation push (its own credential
// rule) sits behind RequireScope. A private instance (no provider)
// grants every scope, so its routes are mounted bare. Every route sits
// behind RequireCapability: a restricted viewer reaches only the routes
// the capability table opens to it (ADR-080 §4), and an unrestricted
// viewer passes at no cost. Outermost, Visibility wraps a restricted
// viewer's request with its ledger and checks the response before it
// leaves (§8); the owner passes it untouched.
func mountAPIRoutes(r chi.Router, routes []apiRoute, rc RouterConfig, viewers *sharing.Resolver) {
	vis := VisibilityConfig{Strict: rc.StrictSharing, Security: rc.Security, Audit: rc.Audit, Viewers: viewers}
	for _, rt := range routes {
		h := RequireCapability(rt.Method, rt.Pattern)(rt.Handler)
		if rc.Auth != nil {
			if rt.NoSession {
				h = refuseSession(rt.Scope, rc.Security)(h)
			}
			h = RequireScope(rt.Scope, rc.Security)(h)
		}
		if rc.ReadLimiter != nil && rc.Auth != nil {
			switch {
			case rt.Pattern == "/events":
				h = rc.ReadLimiter.Middleware(true)(h)
			case rt.Scope.Verb() == "read" && (rt.Scope == authn.ScopeReadObjects || rt.Scope == authn.ScopeReadMCP):
				h = rc.ReadLimiter.Middleware(false)(h)
			}
		}
		h = Visibility(rt.Method, rt.Pattern, rt.Scope, vis)(h)
		if rt.Gate != nil {
			h = gated(rt.Gate, h)
		}
		if rt.Method == "" {
			r.Handle(rt.Pattern, h)
			continue
		}
		r.Method(rt.Method, rt.Pattern, h)
	}
}

// gated answers 404 NOT_FOUND, as for a path never mounted, while on
// reports the route's feature off, ahead of every other check of the
// route (scope, capability, visibility); next serves it otherwise.
func gated(on func() bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !on() {
			WriteError(w, http.StatusNotFound, CodeNotFound, "resource not found")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// mountMCP constructs the MCP server with handlers wired to the supplied
// service.Service; sem is the semantic leg the search tool hands to
// service.Find, as POST /find does. Per ADR-068 §Implementation Notes, the MCP package
// owns the JSON-RPC dispatch + tool registry; this function is the
// dpkms-side wiring (the single place service.Service connects to MCP).
func mountMCP(svc *service.Service, sem retrieval.SemanticSource) http.Handler {
	server := mcp.New(mcp.ToolContext{
		SearchHandler:  mcpSearchHandler(svc, sem),
		ContentHandler: mcpContentHandler(svc),
		SchemaHandler: func(_ context.Context) (map[string]any, error) {
			return map[string]any{
				"object_kinds": []string{"text", "url", "image", "audio", "video", "file", "meeting"},
				"edge_types":   []string{"mentions", "supersedes", "references"},
				"pipelines":    []string{"text.short", "text.long", "url.generic", "url.repo", "image.ocr", "audio.transcribe", "video.full"},
			}, nil
		},
	})
	return server.Handler()
}

// Health returns the health check handler.
func Health(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := svc.Store(r.Context()).Health(r.Context()); err != nil {
			WriteError(w, http.StatusServiceUnavailable, "UNHEALTHY", err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}
