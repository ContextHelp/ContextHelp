package steps

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/ideacrafterslabs/ctxt/internal/audit"
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/registry"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/proximity"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// DedupStep is a pipeline step that checks for near-duplicate objects in
// the default embedding model's index after the embedding step has run.
// A match at or above the similarity threshold is recorded on the draft's
// Metadata (duplicate_of, duplicate_similarity, duplicate_kind) and the
// configured policy applies: warn (the default) also logs a warning, keep
// records silently, drop also sets suppress_output. Every match is also
// appended to the audit log as a dedup.similar entry, without content.
//
// builtins.InjectDedupStep inserts it after "embedding" in every pipeline
// that embeds when cfg.Duplicates.CheckSimilar == true.
type DedupStep struct {
	pipeline.BaseContract
	models embeddings.ModelSource
	store  storage.EmbeddingStore
	audit  storage.AuditStore
	cfg    config.DuplicatesConfig
}

// NewDedupStep creates a DedupStep over the default model's index that
// records each decision in audit. A nil models or store makes it a
// passthrough; a nil audit records no decisions.
func NewDedupStep(models embeddings.ModelSource, store storage.EmbeddingStore, audit storage.AuditStore, cfg config.DuplicatesConfig) *DedupStep {
	return &DedupStep{
		BaseContract: pipeline.NewBaseContract(pipeline.StepContract{
			Requires: []string{"Vectors"},
			Produces: []string{"Metadata"},
		}),
		models: models,
		store:  store,
		audit:  audit,
		cfg:    cfg,
	}
}

func (s *DedupStep) Name() string { return "dedup" }

// dedupTopK leaves room for the draft itself (reanalyze keeps the ID) in
// front of the nearest other object.
const dedupTopK = 2

func (s *DedupStep) Run(ctx context.Context, draft *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	if draft.Metadata == nil {
		draft.Metadata = make(map[string]any)
	}

	if !s.cfg.CheckSimilar || s.models == nil || s.store == nil {
		return draft, nil
	}

	def, err := s.models.Default(ctx)
	if err != nil {
		if errors.Is(err, registry.ErrNoDefaultModel) {
			slog.Debug("dedup: skipped", "reason", "no default embedding model", "object", draft.ID)
		} else {
			slog.Warn("dedup: read default embedding model (non-fatal)", "err", err)
		}
		return draft, nil
	}
	query := defaultModelVector(draft.Vectors, def.ModelID)
	if query == nil {
		slog.Debug("dedup: skipped", "reason", "no vector for the default model", "object", draft.ID, "model_id", def.ModelID)
		return draft, nil
	}

	hits, err := s.store.Search(ctx, storage.VectorQuery{ModelID: def.ModelID, Vector: query, TopK: dedupTopK})
	if err != nil {
		slog.Warn("dedup: vector search (non-fatal)", "model_id", def.ModelID, "err", err)
		return draft, nil
	}

	for _, hit := range hits {
		if hit.ObjectID == draft.ID {
			continue // skip self
		}
		score := 1 - hit.Distance
		if score < s.cfg.SimilarityThreshold {
			break // hits are closest first
		}

		// Found a near-duplicate. Apply policy.
		draft.Metadata["duplicate_of"] = hit.ObjectID
		draft.Metadata["duplicate_similarity"] = score
		draft.Metadata["duplicate_kind"] = audit.DedupSimilar

		policy := s.cfg.Policy
		if policy == "" {
			policy = "warn" // config validation reads an empty policy as warn
		}
		switch policy {
		case "drop":
			// Signal to the caller/pipeline executor that this object should not be persisted.
			draft.Metadata["suppress_output"] = true
		case "keep":
			// Recorded above; continue silently.
		default: // "warn"
			slog.Warn("dedup: near-duplicate detected",
				"object", draft.ID, "duplicate_of", hit.ObjectID, "similarity", score, "model_id", def.ModelID)
		}
		s.record(ctx, audit.DedupDecision{
			ObjectID:    draft.ID,
			DuplicateOf: hit.ObjectID,
			Similarity:  score,
			Kind:        audit.DedupSimilar,
			Policy:      policy,
			ModelID:     def.ModelID,
		})
		break // only check first match
	}

	return draft, nil
}

// RecheckVerdict is what Recheck found for a near-duplicate marker.
type RecheckVerdict int

const (
	// RecheckUnmeasured: nothing could be measured (dedup off, no default
	// model, no vector for it on the draft, none stored for the target).
	// The score is meaningless; the marker stands as it was.
	RecheckUnmeasured RecheckVerdict = iota
	// RecheckSimilar: the measured score reaches the threshold.
	RecheckSimilar
	// RecheckBelow: the measured score is below the threshold.
	RecheckBelow
)

// Recheck measures again, on a re-derived draft, the near-duplicate
// marker naming targetID: the draft's vector under the default model
// against the target's stored chunks, scored as Run scores a hit (1 -
// cosine distance to the closest raw chunk). The verdict tells a score
// at or above the threshold (RecheckSimilar) from one below it
// (RecheckBelow) and from nothing measured (RecheckUnmeasured, score 0,
// no error). Store read errors are returned.
func (s *DedupStep) Recheck(ctx context.Context, draft *storage.KnowledgeObject, targetID string) (float64, RecheckVerdict, error) {
	if !s.cfg.CheckSimilar || s.models == nil || s.store == nil {
		return 0, RecheckUnmeasured, nil
	}
	def, err := s.models.Default(ctx)
	if errors.Is(err, registry.ErrNoDefaultModel) {
		return 0, RecheckUnmeasured, nil
	}
	if err != nil {
		return 0, RecheckUnmeasured, fmt.Errorf("dedup: read default embedding model: %w", err)
	}
	query := defaultModelVector(draft.Vectors, def.ModelID)
	if query == nil {
		return 0, RecheckUnmeasured, nil
	}
	chunks, err := s.store.Get(ctx, targetID, def.ModelID)
	if err != nil {
		return 0, RecheckUnmeasured, fmt.Errorf("dedup: read vectors of %q: %w", targetID, err)
	}
	var score float64
	measured := false
	for _, c := range chunks {
		if c.EffectiveVariant() != storage.EmbeddingVariantRaw {
			continue // Run searches raw rows only
		}
		if sim := proximity.CosineSimilarity(query, c.Vector); !measured || sim > score {
			score, measured = sim, true
		}
	}
	if !measured {
		return 0, RecheckUnmeasured, nil
	}
	if score < s.cfg.SimilarityThreshold {
		return score, RecheckBelow, nil
	}
	return score, RecheckSimilar, nil
}

// record appends d to the audit log. A failed write is logged, never
// fatal: the decision itself already stands on the draft.
func (s *DedupStep) record(ctx context.Context, d audit.DedupDecision) {
	if s.audit == nil {
		return
	}
	if err := s.audit.Append(ctx, audit.DedupEntry(d)); err != nil {
		slog.Warn("dedup: audit append (non-fatal)", "object", d.ObjectID, "err", err)
	}
}

// defaultModelVector returns the draft's chunk-0 vector under modelID.
func defaultModelVector(vectors []storage.ObjectVector, modelID string) []float32 {
	for _, v := range vectors {
		if v.ModelID == modelID && v.ChunkIdx == 0 {
			return v.Vector
		}
	}
	return nil
}
