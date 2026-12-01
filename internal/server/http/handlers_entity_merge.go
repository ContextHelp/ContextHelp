package http

import (
	"errors"
	"net/http"

	"github.com/ideacrafterslabs/ctxt/internal/registry"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// writeMergeError maps what a label read, a merge or an unmerge returns
// onto the answer: an unknown entity is a 404, a merge the rules refuse
// (another namespace, an entity already merged, merging into itself) a
// 409, anything else a 500.
func writeMergeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, storage.ErrNotFound):
		WriteError(w, http.StatusNotFound, CodeNotFound, "entity not found")
	case errors.Is(err, storage.ErrMergeRefused):
		WriteError(w, http.StatusConflict, "MERGE_REFUSED", err.Error())
	case errors.Is(err, storage.ErrNotMerged):
		WriteError(w, http.StatusConflict, "NOT_MERGED", err.Error())
	default:
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
	}
}

// EntityLabels returns the labels of one entity: its own and those of the
// entities merged into it, in every language. A restricted viewer sees
// the labels whose source object it sees. Gated like GetEntity.
// GET /api/v1/entities/{slug}/labels
func EntityLabels(svc *service.Service, gate *registry.InboundGate) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		slug, ok := pageSlug(w, r)
		if !ok {
			return
		}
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
		labels, err := svc.EntityLabels(r.Context(), entity.Slug)
		if err != nil {
			writeMergeError(w, err)
			return
		}
		if labels == nil {
			labels = []storage.EntityLabel{}
		}
		WriteJSON(w, http.StatusOK, map[string]any{"data": labels})
	}
}

// EntityMergeCandidates lists the merges the exact and folded label keys
// call for, optionally in one namespace. Nothing is written.
// GET /api/v1/entities/merge-candidates?namespace=
func EntityMergeCandidates(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cands, err := svc.EntityMergeCandidates(r.Context(), r.URL.Query().Get("namespace"))
		if err != nil {
			writeMergeError(w, err)
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"data": cands})
	}
}

// mergeRequest is the body of a merge: the entity to merge into.
type mergeRequest struct {
	Into   string `json:"into"`
	DryRun bool   `json:"dry_run"`
}

// MergeEntity merges the entity {slug} into another: a redirect, never a
// rewrite. With dry_run it only checks the rules and reports.
// POST /api/v1/entities/{slug}/merge  {"into": "<slug>", "dry_run": false}
func MergeEntity(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req mergeRequest
		if err := decodeOptionalBody(r, &req); err != nil {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON body")
			return
		}
		if req.Into == "" {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "into is required")
			return
		}
		slug, ok := pageSlug(w, r)
		if !ok {
			return
		}
		res, err := svc.MergeEntities(r.Context(), slug, req.Into, req.DryRun)
		if err != nil {
			writeMergeError(w, err)
			return
		}
		WriteJSON(w, http.StatusOK, res)
	}
}

// dryRunRequest is the body of an unmerge and of the automatic merge.
type dryRunRequest struct {
	Namespace string `json:"namespace"`
	DryRun    bool   `json:"dry_run"`
}

// UnmergeEntity clears the redirect of the entity {slug}.
// POST /api/v1/entities/{slug}/unmerge  {"dry_run": false}
func UnmergeEntity(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req dryRunRequest
		if err := decodeOptionalBody(r, &req); err != nil {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON body")
			return
		}
		slug, ok := pageSlug(w, r)
		if !ok {
			return
		}
		res, err := svc.UnmergeEntity(r.Context(), slug, req.DryRun)
		if err != nil {
			writeMergeError(w, err)
			return
		}
		WriteJSON(w, http.StatusOK, res)
	}
}

// AutoMergeEntities runs the deterministic merge over a namespace (all
// when empty). With dry_run it lists what would merge.
// POST /api/v1/entities/merge-auto  {"namespace": "", "dry_run": false}
func AutoMergeEntities(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req dryRunRequest
		if err := decodeOptionalBody(r, &req); err != nil {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON body")
			return
		}
		out, err := svc.AutoMergeEntities(r.Context(), req.Namespace, req.DryRun)
		if err != nil {
			writeMergeError(w, err)
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"data": out, "dry_run": req.DryRun})
	}
}
