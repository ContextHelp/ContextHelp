package http

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/auth/authtest"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// The logging rule (ADR-093 §4) at runtime, one test per category of
// site that logs a failure above debug: the store error carries a
// user-content marker; every record above debug carries exactly class,
// code, route (the pattern) and request_id and no marker; the marker is
// in the one debug record only, and with debug off in no record.

// rawSegment is a path value the route pattern must hide.
const rawSegment = "rawid-9c1"

// failSharing is a sharing store whose reads fail with err.
type failSharing struct {
	storage.SharingStore
	err error
}

func (s failSharing) DenyClasses(context.Context, string) ([]string, error) { return nil, s.err }
func (s failSharing) Policies() storage.SharePolicyStore                    { return failPolicies{err: s.err} }
func (s failSharing) Audiences() storage.AudienceStore                      { return failAudiences{err: s.err} }

type failPolicies struct {
	storage.SharePolicyStore
	err error
}

func (p failPolicies) GetByName(context.Context, string) (*storage.SharePolicy, error) {
	return nil, p.err
}

type failAudiences struct {
	storage.AudienceStore
	err error
}

func (a failAudiences) ListMemberships(context.Context, string, time.Time) ([]*storage.AudienceMember, error) {
	return nil, a.err
}

// failAuditLog is an audit store whose appends fail with err.
type failAuditLog struct {
	storage.AuditStore
	err error
}

func (a failAuditLog) Append(context.Context, *storage.AuditEntry) error { return a.err }

// failUISessions is a session store whose elevation end fails with err.
type failUISessions struct {
	storage.UISessionStore
	err error
}

func (s failUISessions) EndElevation(context.Context, string, string) (bool, error) {
	return false, s.err
}

// siteRouter mounts h on method /api/v1+pattern behind RequestID and,
// when set, mw, as the server mounts its routes.
func siteRouter(method, pattern string, mw func(http.Handler) http.Handler, h http.HandlerFunc) http.Handler {
	r := chi.NewRouter()
	r.Use(RequestID)
	r.Route("/api/v1", func(r chi.Router) {
		if mw != nil {
			r.Use(mw)
		}
		r.Method(method, pattern, h)
	})
	return r
}

// serveSite serves one request carrying request id id.
func serveSite(h http.Handler, method, path, id string, header ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("X-Request-ID", id)
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

// logSite is one failure-logging site, driven by run with the marker
// error under request id id.
type logSiteCase struct {
	name  string
	level slog.Level
	msg   string
	code  string
	route string
	run   func(t *testing.T, id string)
}

func (c logSiteCase) check(t *testing.T) {
	t.Helper()
	records := recordLogs(t, slog.LevelDebug)
	c.run(t, "site-1")
	var above, debugWithText int
	for _, r := range records() {
		text := r.text()
		if r.level > slog.LevelDebug {
			if strings.Contains(text, userMarker) || strings.Contains(text, rawSegment) {
				t.Errorf("%s record carries user content or a raw path: %s", r.level, text)
			}
		}
		if r.msg != c.msg {
			continue
		}
		switch {
		case r.level == c.level:
			above++
			want := map[string]string{"class": "unclassified", "code": c.code, "route": c.route, "request_id": "site-1"}
			if len(r.attrs) != len(want) {
				t.Errorf("%s record keys: %s, want exactly class, code, route, request_id", r.level, text)
			}
			for k, v := range want {
				if r.attrs[k] != v {
					t.Errorf("%s record %s = %q, want %q (%s)", r.level, k, r.attrs[k], v, text)
				}
			}
		case r.level == slog.LevelDebug && strings.Contains(text, userMarker):
			debugWithText++
		}
	}
	if above != 1 {
		t.Errorf("%d %s records %q, want 1", above, c.level, c.msg)
	}
	if debugWithText != 1 {
		t.Errorf("%d debug records carry the error, want 1", debugWithText)
	}

	records = recordLogs(t, slog.LevelInfo)
	c.run(t, "site-2")
	for _, r := range records() {
		if strings.Contains(r.text(), userMarker) {
			t.Errorf("debug off: record carries user content: %s", r.text())
		}
	}
}

func TestLogSitesAuthMiddleware(t *testing.T) {
	const token = "tok-person-fixture-0123456789abcdef0123456789"
	chain := authtest.TokenChain(authtest.Token{Token: token, Principal: "prn_alice", Kind: storage.PrincipalKindPerson})
	viewers := sharing.NewResolver(failSharing{err: errUserContent})
	h := siteRouter(http.MethodGet, "/objects/{id}", RequireAuth(chain, nil, false, viewers, nil, nil),
		func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	logSiteCase{
		name: "auth", level: slog.LevelError, msg: "auth: viewer resolution failed", code: "INTERNAL_ERROR",
		route: "GET /api/v1/*",
		run: func(t *testing.T, id string) {
			rr := serveSite(h, http.MethodGet, "/api/v1/objects/"+rawSegment, id, "Authorization", "Bearer "+token)
			if rr.Code != http.StatusInternalServerError || strings.Contains(rr.Body.String(), userMarker) {
				t.Fatalf("got %d %s, want 500 without the error", rr.Code, rr.Body.String())
			}
		},
	}.check(t)
}

func TestLogSitesVisibilityMiddleware(t *testing.T) {
	cfg := VisibilityConfig{Viewers: sharing.NewResolver(failSharing{err: errUserContent})}
	r := chi.NewRouter()
	r.Use(RequestID)
	r.Route("/api/v1", func(r chi.Router) {
		r.Use(WithViewer(sharing.Unrestricted))
		r.With(Visibility(http.MethodGet, "/objects/{id}", authn.ScopeReadObjects, cfg)).
			Get("/objects/{id}", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	})
	logSiteCase{
		name: "view-as", level: slog.LevelError, msg: "view-as: resolve failed", code: "INTERNAL_ERROR",
		route: "GET /api/v1/objects/{id}",
		run: func(t *testing.T, id string) {
			rr := serveSite(r, http.MethodGet, "/api/v1/objects/"+rawSegment, id, sharing.HeaderViewAs, "policy-otters")
			if rr.Code != http.StatusInternalServerError || strings.Contains(rr.Body.String(), userMarker) {
				t.Fatalf("got %d %s, want 500 without the error", rr.Code, rr.Body.String())
			}
		},
	}.check(t)
}

// The route writers of the approvals, steward grant and sharing change
// routes answer an unclassified failure 500 and log it under the rule.
func TestLogSitesRouteWriters(t *testing.T) {
	for _, c := range []struct {
		name, msg, pattern string
		write              func(http.ResponseWriter, *http.Request, error)
	}{
		{"approvals", "approval request failed", "/approvals/{id}", writeApprovalError},
		{"steward grant", "steward grant request failed", "/steward/grants/{id}", writeStewardError},
		{"sharing change", "sharing change failed", "/sharing/audiences/{id}", writeChangeError},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := siteRouter(http.MethodPost, c.pattern, nil, func(w http.ResponseWriter, r *http.Request) {
				c.write(w, r, errUserContent)
			})
			path := "/api/v1" + strings.Replace(c.pattern, "{id}", rawSegment, 1)
			logSiteCase{
				name: c.name, level: slog.LevelError, msg: c.msg, code: "INTERNAL_ERROR", route: "POST /api/v1" + c.pattern,
				run: func(t *testing.T, id string) {
					rr := serveSite(h, http.MethodPost, path, id)
					if rr.Code != http.StatusInternalServerError || strings.Contains(rr.Body.String(), userMarker) {
						t.Fatalf("got %d %s, want 500 without the error", rr.Code, rr.Body.String())
					}
				},
			}.check(t)
		})
	}
}

func TestLogSitesStewardElevation(t *testing.T) {
	drv := storageutil.NewTestDriver(t)
	sessions, err := authn.NewSessions(failUISessions{err: errUserContent}, drv.Auth(), nil, authn.SessionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	s := &stewardRoutes{sessions: sessions}
	princ := &authn.Principal{ID: "prn_alice", Kind: storage.PrincipalKindPerson, Meta: map[string]string{
		authn.MetaVia: authn.ViaSession, authn.MetaSessionKind: authn.SessionKindUI, authn.MetaSessionID: "sess-1",
	}}
	attach := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(authn.Attach(r.Context(), princ)))
		})
	}
	h := siteRouter(http.MethodDelete, "/steward/grants/{id}/elevate", attach, s.EndElevation)
	logSiteCase{
		name: "elevation", level: slog.LevelError, msg: "steward elevation end failed", code: "INTERNAL_ERROR",
		route: "DELETE /api/v1/steward/grants/{id}/elevate",
		run: func(t *testing.T, id string) {
			rr := serveSite(h, http.MethodDelete, "/api/v1/steward/grants/"+rawSegment+"/elevate", id)
			if rr.Code != http.StatusInternalServerError || strings.Contains(rr.Body.String(), userMarker) {
				t.Fatalf("got %d %s, want 500 without the error", rr.Code, rr.Body.String())
			}
		},
	}.check(t)
}

// A sharing change whose audit entry is not recorded is answered as
// made; the gap is logged with a fixed code.
func TestLogSitesSharingAudit(t *testing.T) {
	log := changeLog{store: failAuditLog{err: errUserContent}}
	h := siteRouter(http.MethodPost, "/sharing/audiences/{id}", nil, func(w http.ResponseWriter, r *http.Request) {
		log.recordAs(r.Context(), "prn_owner", "share.audience.created", map[string]any{"name": userMarker})
		w.WriteHeader(http.StatusCreated)
	})
	logSiteCase{
		name: "sharing audit", level: slog.LevelError, msg: "audit: sharing change not recorded", code: codeAuditNotRecorded,
		route: "POST /api/v1/sharing/audiences/{id}",
		run: func(t *testing.T, id string) {
			if rr := serveSite(h, http.MethodPost, "/api/v1/sharing/audiences/"+rawSegment, id); rr.Code != http.StatusCreated {
				t.Fatalf("got %d, want 201", rr.Code)
			}
		},
	}.check(t)
}

// A redeemed invite whose membership entry cannot be recorded is still
// redeemed; the gap is logged with a fixed code.
func TestLogSitesUIInvite(t *testing.T) {
	u := &uiSessionRoutes{sharing: failSharing{err: errUserContent}}
	h := siteRouter(http.MethodPost, "/ui/invites/{id}/redeem", nil, func(w http.ResponseWriter, r *http.Request) {
		u.recordInviteMembership(r.Context(), "prn_bob")
		w.WriteHeader(http.StatusOK)
	})
	logSiteCase{
		name: "ui invite", level: slog.LevelError, msg: "audit: invite membership not recorded", code: codeAuditNotRecorded,
		route: "POST /api/v1/ui/invites/{id}/redeem",
		run: func(t *testing.T, id string) {
			if rr := serveSite(h, http.MethodPost, "/api/v1/ui/invites/"+rawSegment+"/redeem", id); rr.Code != http.StatusOK {
				t.Fatalf("got %d, want 200", rr.Code)
			}
		},
	}.check(t)
}

// A refused elevation whose end fails leaves the session as it was;
// the failure is logged at warn with a fixed code.
func TestLogSitesRefusedElevationEnd(t *testing.T) {
	drv := storageutil.NewTestDriver(t)
	sessions, err := authn.NewSessions(failUISessions{err: errUserContent}, drv.Auth(), nil, authn.SessionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	princ := &authn.Principal{ID: "prn_alice", Kind: storage.PrincipalKindPerson, Meta: map[string]string{
		authn.MetaVia: authn.ViaSession, authn.MetaSessionKind: authn.SessionKindUI, authn.MetaSessionID: "sess-1",
	}}
	h := siteRouter(http.MethodGet, "/objects/{id}", nil, func(w http.ResponseWriter, r *http.Request) {
		endRefusedElevation(r.Context(), princ, "grant-1", sessions)
		w.WriteHeader(http.StatusForbidden)
	})
	logSiteCase{
		name: "refused elevation end", level: slog.LevelWarn, msg: "auth: ending a refused steward elevation failed",
		code: codeElevationNotEnded, route: "GET /api/v1/objects/{id}",
		run: func(t *testing.T, id string) {
			serveSite(h, http.MethodGet, "/api/v1/objects/"+rawSegment, id)
		},
	}.check(t)
}

// errClass names an error by a fixed label, never its text.
func TestErrClass(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{errUserContent, "unclassified"},
		{context.Canceled, "canceled"},
		{fmt.Errorf("read %q: %w", userMarker, context.DeadlineExceeded), "deadline_exceeded"},
		{fmt.Errorf("get %q: %w", userMarker, storage.ErrNotFound), "not_found"},
		{fmt.Errorf("x: %w", storage.ErrAlreadyExists), "already_exists"},
		{errGoldenNoViewer, "no_viewer"},
		{errGoldenRestricted, "restricted_viewer"},
		{fmt.Errorf("x: %w", storage.ErrNotImplemented), "not_implemented"},
	} {
		if got := errClass(c.err); got != c.want {
			t.Errorf("errClass(%v) = %q, want %q", c.err, got, c.want)
		}
	}
}
