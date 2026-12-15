package http

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/ideacrafterslabs/ctxt/internal/registry"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// ListEntities returns a paginated list of entities; q narrows it to
// entities whose slug, title or an alias contains q, ignoring ASCII case.
// With an inbound gate wired (non-private instances), the listing is
// filtered to the namespaces the authenticated principal is entitled to
// — an index browse, so no metering charge. The filter runs in the store
// ahead of limit and offset, so a page holds only entitled entities and
// is never short while more remain. The owner sees every entity.
func ListEntities(svc *service.Service, gate *registry.InboundGate) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		filter := storage.EntityFilter{
			Query:       r.URL.Query().Get("q"),
			Namespace:   r.URL.Query().Get("namespace"),
			IdentityKey: r.URL.Query().Get("identity_key"),
			Limit:       parseIntDefault(r.URL.Query().Get("limit"), 20),
			Offset:      parseIntDefault(r.URL.Query().Get("offset"), 0),
		}

		var entitled func(namespace string) bool
		if g := entityGate(r, gate); g != nil {
			principal := gatePrincipal(r)
			entitled = func(namespace string) bool {
				return g.Check(r.Context(), principal, namespace) == nil
			}
		}
		entities, err := svc.ListVisibleEntities(r.Context(), filter, entitled)
		if err != nil {
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"data": entities,
		})
	}
}

// GetEntity returns a single entity by slug. A wired inbound gate
// charges the access as a metered entity_resolve against the
// principal's namespace entitlement and quota. The owner is neither
// gated nor metered.
func GetEntity(svc *service.Service, gate *registry.InboundGate) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		slug := chi.URLParam(r, "slug")
		entity, err := svc.GetEntity(r.Context(), slug)
		if err != nil || entity == nil {
			WriteError(w, http.StatusNotFound, CodeNotFound, "entity not found")
			return
		}
		if err := entityGate(r, gate).Authorize(r.Context(), gatePrincipal(r), entity.Namespace,
			storage.MeteringEventEntityResolve); err != nil {
			if writeInboundGateError(w, r, err) {
				return
			}
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, entity)
	}
}

// ResolveEntity returns the entity a mention names: the entity with that
// exact slug, else the one carrying it as an alias. Like GetEntity, a
// wired inbound gate charges the read as a metered entity_resolve, and
// the owner is neither gated nor metered. A missing mention is a
// 400 and a mention that names nothing a 404.
func ResolveEntity(svc *service.Service, gate *registry.InboundGate) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		mention := r.URL.Query().Get("mention")
		if mention == "" {
			WriteError(w, http.StatusBadRequest, "INVALID_PARAM", "mention is required")
			return
		}
		entity, err := svc.ResolveEntity(r.Context(), mention)
		if errors.Is(err, storage.ErrNotFound) {
			WriteError(w, http.StatusNotFound, CodeNotFound, "no entity matches the mention")
			return
		}
		if err != nil {
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
			return
		}
		if err := entityGate(r, gate).Authorize(r.Context(), gatePrincipal(r), entity.Namespace,
			storage.MeteringEventEntityResolve); err != nil {
			if writeInboundGateError(w, r, err) {
				return
			}
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, entity)
	}
}

// EntityBacklinks returns objects that mention the given entity. The
// gate check is unmetered — backlinks ride on the entity's namespace
// entitlement without a quota charge. An entity the store cannot
// resolve fails CLOSED: a lookup error never skips the gate. The owner
// skips the gate.
func EntityBacklinks(svc *service.Service, gate *registry.InboundGate) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		slug := chi.URLParam(r, "slug")
		if g := entityGate(r, gate); g != nil {
			entity, err := svc.GetEntity(r.Context(), slug)
			if err != nil || entity == nil {
				WriteError(w, http.StatusNotFound, CodeNotFound, "entity not found")
				return
			}
			if cerr := g.Check(r.Context(), gatePrincipal(r), entity.Namespace); cerr != nil {
				if writeInboundGateError(w, r, cerr) {
					return
				}
				WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", cerr.Error())
				return
			}
		}
		objs, err := svc.EntityBacklinks(r.Context(), slug)
		if err != nil {
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"data": objs,
		})
	}
}

// EntityStanceSpread handles GET /api/v1/entities/{slug}/stance: how the
// active objects mentioning the entity divide by stance, narrowed to the
// profile query parameter when set (Service.EntityStanceSpread). The
// stance is owner-private, so only the owner, who skips the entity gate,
// is answered: a restricted principal gets 403 OWNER_ONLY_FIELD and no
// counts, whatever the entity. An entity the store does not hold is a
// 404. The read records no search history, so it always answers
// X-Search-History: off (the extension asks it only once confirmed);
// history, when sent, must be a boolean, as on GET /search.
func EntityStanceSpread(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Has("history") {
			if _, err := parseHistoryParam(q.Get("history")); err != nil {
				writeParamError(w, badParam("history", "history must be true or false"))
				return
			}
		}
		spread, err := svc.EntityStanceSpread(r.Context(), chi.URLParam(r, "slug"), q.Get("profile"))
		if err != nil {
			stanceSpreadErrors.write(w, r, err)
			return
		}
		w.Header().Set(HeaderSearchHistory, "off")
		WriteJSON(w, http.StatusOK, spread)
	}
}

// stanceSpreadErrors is GET /entities/{slug}/stance's error table. The
// service answers a restricted viewer with ErrOwnerOnlyField (403
// OWNER_ONLY_FIELD); a refusal that reaches the handler unrewritten is
// NOT_SHARED, as on every route.
var stanceSpreadErrors = errorTable{code: "INTERNAL_ERROR", rules: []errorRule{
	ownerOnlyFieldRule,
	{name: "ErrNotFound", is: []error{storage.ErrNotFound}, status: http.StatusNotFound, code: CodeNotFound, message: "entity not found"},
}}
