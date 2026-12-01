package dpkmsclient

import (
	"context"
	"net/url"

	"github.com/ideacrafterslabs/ctxt/internal/entitymerge"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// EntityLabels returns the labels of the entity slug, from
// GET /api/v1/entities/{slug}/labels: its own, in every language, and
// those of the entities merged into it. An unknown slug is a NOT_FOUND
// error.
func (c *Client) EntityLabels(ctx context.Context, slug string) ([]storage.EntityLabel, error) {
	var out struct {
		Data []storage.EntityLabel `json:"data"`
	}
	if err := c.Get(ctx, "/api/v1/entities/"+url.PathEscape(slug)+"/labels", nil, &out); err != nil {
		return nil, err
	}
	return out.Data, nil
}

// EntityMergeCandidates lists the merges the exact and folded label
// keys call for, from GET /api/v1/entities/merge-candidates. namespace
// "" means every namespace. Nothing is written.
func (c *Client) EntityMergeCandidates(ctx context.Context, namespace string) ([]entitymerge.Candidate, error) {
	v := url.Values{}
	if namespace != "" {
		v.Set("namespace", namespace)
	}
	var out struct {
		Data []entitymerge.Candidate `json:"data"`
	}
	if err := c.Get(ctx, "/api/v1/entities/merge-candidates", v, &out); err != nil {
		return nil, err
	}
	return out.Data, nil
}

// MergeEntity merges the entity loser into winner, from
// POST /api/v1/entities/{slug}/merge. With dryRun the server checks the
// rules and writes nothing. A merge the rules refuse is a CONFLICT error.
func (c *Client) MergeEntity(ctx context.Context, loser, winner string, dryRun bool) (*entitymerge.Result, error) {
	var out entitymerge.Result
	body := map[string]any{"into": winner, "dry_run": dryRun}
	if err := c.Post(ctx, "/api/v1/entities/"+url.PathEscape(loser)+"/merge", body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// UnmergeEntity clears the redirect of slug, from
// POST /api/v1/entities/{slug}/unmerge. With dryRun it only reports the
// entity slug would leave.
func (c *Client) UnmergeEntity(ctx context.Context, slug string, dryRun bool) (*entitymerge.Result, error) {
	var out entitymerge.Result
	if err := c.Post(ctx, "/api/v1/entities/"+url.PathEscape(slug)+"/unmerge", map[string]any{"dry_run": dryRun}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// AutoMergeEntities runs the deterministic merge over namespace ("" for
// every namespace), from POST /api/v1/entities/merge-auto. With dryRun it
// lists what would merge.
func (c *Client) AutoMergeEntities(ctx context.Context, namespace string, dryRun bool) ([]entitymerge.Outcome, error) {
	var out struct {
		Data []entitymerge.Outcome `json:"data"`
	}
	body := map[string]any{"namespace": namespace, "dry_run": dryRun}
	if err := c.Post(ctx, "/api/v1/entities/merge-auto", body, &out); err != nil {
		return nil, err
	}
	return out.Data, nil
}

// EntityMergeQueue lists the review queue of the semantic merge, from
// GET /api/v1/entities/merge-candidates?status=. status is pending,
// merged, distinct or all; namespace "" means every namespace.
func (c *Client) EntityMergeQueue(ctx context.Context, namespace, status string) ([]storage.MergeCandidate, error) {
	v := url.Values{"status": {status}}
	if namespace != "" {
		v.Set("namespace", namespace)
	}
	var out struct {
		Data []storage.MergeCandidate `json:"data"`
	}
	if err := c.Get(ctx, "/api/v1/entities/merge-candidates", v, &out); err != nil {
		return nil, err
	}
	return out.Data, nil
}

// AutoMergeEntitiesSemantic runs the deterministic merge and then the
// semantic stages over namespace ("" for every namespace), from
// POST /api/v1/entities/merge-auto with semantic set. With dryRun it
// plans both and calls no model.
func (c *Client) AutoMergeEntitiesSemantic(ctx context.Context, namespace string, dryRun bool) ([]entitymerge.Outcome, *entitymerge.Report, error) {
	var out struct {
		Data     []entitymerge.Outcome `json:"data"`
		Semantic entitymerge.Report    `json:"semantic"`
	}
	body := map[string]any{"namespace": namespace, "dry_run": dryRun, "semantic": true}
	if err := c.Post(ctx, "/api/v1/entities/merge-auto", body, &out); err != nil {
		return nil, nil, err
	}
	return out.Data, &out.Semantic, nil
}

// DistinctEntities records that a and b are different entities, from
// POST /api/v1/entities/distinct: the pair leaves the review queue and
// is not proposed again. With dryRun the server only checks that both
// entities exist.
func (c *Client) DistinctEntities(ctx context.Context, a, b string, dryRun bool) error {
	return c.Post(ctx, "/api/v1/entities/distinct", map[string]any{"a": a, "b": b, "dry_run": dryRun}, nil)
}
