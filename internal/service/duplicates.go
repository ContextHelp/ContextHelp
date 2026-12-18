package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/ideacrafterslabs/ctxt/internal/audit"
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// DuplicateKind classifies the type of duplicate match.
type DuplicateKind string

const (
	// DuplicateExact means the content_hash matched an existing object exactly.
	DuplicateExact DuplicateKind = audit.DedupExact
	// DuplicateSimilar means cosine similarity exceeded the configured threshold.
	DuplicateSimilar DuplicateKind = audit.DedupSimilar
	// DuplicateSourceKey means the source_key matched an existing object.
	DuplicateSourceKey DuplicateKind = audit.DedupSourceKey
)

// DuplicateResult describes a duplicate match.
type DuplicateResult struct {
	Kind       DuplicateKind
	Existing   *storage.KnowledgeObject
	Similarity float64 // 1.0 for exact matches
}

// checkDuplicates inspects the store for an exact, source-key, or
// near-duplicate of the given content, applying the caller's DuplicatesConfig.
// The exact match is looked up in profileID: the same content under
// another profile is its own object (ADR-080 §4). The near-duplicate
// check searches q.ModelID's index with q.Vector; an empty q skips it.
// Returns nil, nil when no duplicate is found.
func (s *Service) checkDuplicates(ctx context.Context, hash, sourceKey, profileID string, q storage.VectorQuery, cfg config.DuplicatesConfig) (*DuplicateResult, error) {
	// 1. Exact match via content_hash.
	// It follows the held-hash chain (heldHashChain), as the worker's
	// reinforce does: an object hidden from the caller is never the
	// answer, nor does it change it.
	if cfg.CheckExact && hash != "" {
		_, existing, err := s.heldHashChain(ctx, hash, profileID)
		if err != nil {
			return nil, err
		}
		if existing != nil {
			return &DuplicateResult{
				Kind:       DuplicateExact,
				Existing:   existing,
				Similarity: 1.0,
			}, nil
		}
	}

	// 2. Source-key match.
	if sourceKey != "" {
		existing, err := s.Store(ctx).Objects().GetBySourceKey(ctx, sourceKey, profileID)
		if err != nil {
			return nil, err
		}
		if existing != nil {
			return &DuplicateResult{
				Kind:       DuplicateSourceKey,
				Existing:   existing,
				Similarity: 1.0,
			}, nil
		}
	}

	// 3. Near-duplicate via vector similarity (score = 1 - cosine distance).
	// Like the hash and source-key checks it compares against every
	// object whatever its status: an inbox or discarded twin is still a
	// duplicate.
	if cfg.CheckSimilar && len(q.Vector) > 0 {
		candidates, err := s.Store(ctx).Objects().VectorSearch(ctx, q,
			storage.ObjectFilter{Limit: 1, Status: storage.ObjectStatusAll})
		if err != nil {
			return nil, err
		}
		for _, candidate := range candidates {
			score, _ := candidate.Metadata["score"].(float64)
			if score >= cfg.SimilarityThreshold {
				return &DuplicateResult{
					Kind:       DuplicateSimilar,
					Existing:   candidate,
					Similarity: score,
				}, nil
			}
		}
	}

	return nil, nil
}

// logDedupDecision writes an audit entry recording the dedup outcome. The
// incoming content has no object yet, so the entry names the existing one.
func (s *Service) logDedupDecision(ctx context.Context, dup *DuplicateResult, policy string) {
	if s.Store(ctx).AuditLog() == nil {
		return
	}
	entry := audit.DedupEntry(audit.DedupDecision{
		ObjectID:    dup.Existing.ID,
		DuplicateOf: dup.Existing.ID,
		Similarity:  dup.Similarity,
		Kind:        string(dup.Kind),
		Policy:      policy,
	})
	if err := s.Store(ctx).AuditLog().Append(ctx, entry); err != nil {
		slog.Warn("dedup: audit append (non-fatal)", "duplicate_of", dup.Existing.ID, "err", err)
	}
}

// heldHashChain follows hash along its held chain (hash, then
// storageutil.HeldContentHash of it, and so on) in profile, past every
// object holding it that the caller of ctx cannot see, as the worker's
// reinforce does. It returns the first hash on the chain no hidden object
// holds, with the caller's copy of the object holding it (nil when none
// does): a capture by the caller takes that hash, and meets that object,
// exactly as a capture of content no one else holds would, so the outcome
// tells nothing of a hidden holder. Past storageutil.HeldHashHops hidden
// holders the hash is "". The holders are looked up unscoped (the unique
// index sees every object); only the caller's copy is released.
func (s *Service) heldHashChain(ctx context.Context, hash, profile string) (string, *storage.KnowledgeObject, error) {
	for range storageutil.HeldHashHops {
		holder, err := s.store.Objects().GetByContentHash(ctx, hash, profile)
		if err != nil {
			return "", nil, fmt.Errorf("content hash holder: %w", err)
		}
		if holder == nil {
			return hash, nil, nil
		}
		seen, err := s.Store(ctx).Objects().Get(ctx, holder.ID)
		switch {
		case errors.Is(err, storage.ErrNotFound):
			hash = storageutil.HeldContentHash(hash)
			continue
		case err != nil:
			return "", nil, fmt.Errorf("content hash holder: %w", err)
		}
		return hash, seen, nil
	}
	return "", nil, nil
}
