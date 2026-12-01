package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/lib/pq"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/rowscan"
)

// entityReviewStatements create the review queue of semantic merge
// candidates and the cache of label vectors, mirroring SQLite 072. Both
// are derived data. Tables and indexes only; a replay is a no-op.
var entityReviewStatements = []string{
	`CREATE TABLE IF NOT EXISTS entity_merge_candidates (
		id             TEXT PRIMARY KEY,
		namespace      TEXT NOT NULL,
		loser          TEXT NOT NULL REFERENCES entities(slug) ON DELETE CASCADE,
		winner         TEXT NOT NULL REFERENCES entities(slug) ON DELETE CASCADE,
		loser_label    TEXT NOT NULL DEFAULT '',
		winner_label   TEXT NOT NULL DEFAULT '',
		method         TEXT NOT NULL DEFAULT '',
		cosine         DOUBLE PRECISION NOT NULL DEFAULT 0,
		similarity     DOUBLE PRECISION NOT NULL DEFAULT 0,
		signals        TEXT NOT NULL DEFAULT '[]',
		cross_language BOOLEAN NOT NULL DEFAULT FALSE,
		verdict        TEXT NOT NULL DEFAULT '',
		status         TEXT NOT NULL DEFAULT 'pending',
		reason         TEXT NOT NULL DEFAULT '',
		created_at     TIMESTAMPTZ NOT NULL,
		updated_at     TIMESTAMPTZ NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS idx_entity_merge_candidates_status ON entity_merge_candidates(namespace, status)`,
	`CREATE INDEX IF NOT EXISTS idx_entity_merge_candidates_loser ON entity_merge_candidates(loser)`,
	`CREATE INDEX IF NOT EXISTS idx_entity_merge_candidates_winner ON entity_merge_candidates(winner)`,
	`CREATE TABLE IF NOT EXISTS entity_label_vectors (
		key        TEXT NOT NULL,
		model_id   TEXT NOT NULL,
		vector     BYTEA NOT NULL,
		created_at TIMESTAMPTZ NOT NULL,
		PRIMARY KEY (key, model_id)
	)`,
}

// migrateEntityReview applies entityReviewStatements.
func migrateEntityReview(ctx context.Context, d *Driver) error {
	for _, stmt := range entityReviewStatements {
		if _, err := d.db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("entity review tables: %w", err)
		}
	}
	return nil
}

const candidateColumns = `id, namespace, loser, winner, loser_label, winner_label, method, cosine, similarity,
	signals, cross_language, verdict, status, reason, created_at, updated_at`

func scanCandidate(rows *sql.Rows) (storage.MergeCandidate, error) {
	var c storage.MergeCandidate
	var signals, status string
	if err := rows.Scan(&c.ID, &c.Namespace, &c.Loser, &c.Winner, &c.LoserLabel, &c.WinnerLabel, &c.Method,
		&c.Cosine, &c.Similarity, &signals, &c.CrossLanguage, &c.Verdict, &status, &c.Reason, &c.CreatedAt, &c.UpdatedAt); err != nil {
		return c, fmt.Errorf("scan merge candidate: %w", err)
	}
	_ = json.Unmarshal([]byte(signals), &c.Signals)
	c.Status = storage.CandidateStatus(status)
	c.CreatedAt, c.UpdatedAt = c.CreatedAt.UTC(), c.UpdatedAt.UTC()
	return c, nil
}

// UpsertMergeCandidates implements storage.EntityStore.
func (s *EntityStore) UpsertMergeCandidates(ctx context.Context, cands []storage.MergeCandidate) error {
	if len(cands) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("upsert merge candidates: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	at := time.Now().UTC()
	for _, c := range cands {
		if !c.Status.Valid() {
			c.Status = storage.CandidatePending
		}
		signals := c.Signals
		if signals == nil {
			signals = []string{}
		}
		sig, _ := json.Marshal(signals)
		if _, err := tx.ExecContext(ctx, `INSERT INTO entity_merge_candidates (`+candidateColumns+`)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
			ON CONFLICT(id) DO UPDATE SET
				loser = excluded.loser, winner = excluded.winner,
				loser_label = excluded.loser_label, winner_label = excluded.winner_label,
				method = excluded.method, cosine = excluded.cosine, similarity = excluded.similarity,
				signals = excluded.signals, cross_language = excluded.cross_language,
				verdict = excluded.verdict, status = excluded.status, reason = excluded.reason,
				updated_at = excluded.updated_at
			WHERE entity_merge_candidates.status = 'pending'`,
			storage.PairID(c.Loser, c.Winner), c.Namespace, c.Loser, c.Winner, c.LoserLabel, c.WinnerLabel, c.Method,
			c.Cosine, c.Similarity, string(sig), c.CrossLanguage, c.Verdict, string(c.Status), c.Reason, at, at); err != nil {
			return fmt.Errorf("upsert merge candidate %s/%s: %w", c.Loser, c.Winner, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("upsert merge candidates: commit: %w", err)
	}
	return nil
}

// ListMergeCandidates implements storage.EntityStore.
func (s *EntityStore) ListMergeCandidates(ctx context.Context, f storage.MergeCandidateFilter) ([]storage.MergeCandidate, error) {
	q := `SELECT ` + candidateColumns + ` FROM entity_merge_candidates WHERE 1=1`
	var args []any
	if f.Namespace != "" {
		args = append(args, f.Namespace)
		q += fmt.Sprintf(" AND namespace = $%d", len(args))
	}
	if f.Status != "" {
		args = append(args, string(f.Status))
		q += fmt.Sprintf(" AND status = $%d", len(args))
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY namespace COLLATE "C", winner COLLATE "C", loser COLLATE "C"`, args...)
	if err != nil {
		return nil, fmt.Errorf("list merge candidates: %w", err)
	}
	defer rows.Close()
	return rowscan.All(rows, scanCandidate)
}

// Distinct implements storage.EntityStore.
func (s *EntityStore) Distinct(ctx context.Context, a, b string) error {
	return s.inMergeTx(ctx, func(tx storage.MergeTx) error {
		return storage.SplitEntities(ctx, tx, a, b)
	})
}

// SetCandidateStatus implements storage.MergeTx.
func (m *mergeTx) SetCandidateStatus(ctx context.Context, a, b string, status storage.CandidateStatus) error {
	return m.exec(ctx, `UPDATE entity_merge_candidates SET status = $1, updated_at = $2 WHERE id = $3`,
		string(status), time.Now().UTC(), storage.PairID(a, b))
}

// PutLabelVectors implements storage.EntityStore.
func (s *EntityStore) PutLabelVectors(ctx context.Context, vecs []storage.LabelVector) error {
	if len(vecs) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("put label vectors: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	at := time.Now().UTC()
	for _, v := range vecs {
		if _, err := tx.ExecContext(ctx, `INSERT INTO entity_label_vectors (key, model_id, vector, created_at)
			VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`, v.Key, v.Model, storage.EncodeVector(v.Vector), at); err != nil {
			return fmt.Errorf("put label vector: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("put label vectors: commit: %w", err)
	}
	return nil
}

// LabelVectors implements storage.EntityStore.
func (s *EntityStore) LabelVectors(ctx context.Context, model string, keys []string) (map[string]storage.LabelVector, error) {
	out := map[string]storage.LabelVector{}
	if len(keys) == 0 {
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT key, vector, created_at FROM entity_label_vectors
		WHERE model_id = $1 AND key = ANY($2)`, model, pq.Array(keys))
	if err != nil {
		return nil, fmt.Errorf("label vectors: %w", err)
	}
	defer rows.Close()
	got, err := rowscan.All(rows, func(r *sql.Rows) (storage.LabelVector, error) {
		var v storage.LabelVector
		var blob []byte
		if err := r.Scan(&v.Key, &blob, &v.CreatedAt); err != nil {
			return v, err
		}
		vec, ok := storage.DecodeVector(blob)
		if !ok {
			return v, fmt.Errorf("label vector %s: malformed", v.Key)
		}
		v.Vector, v.Model, v.CreatedAt = vec, model, v.CreatedAt.UTC()
		return v, nil
	})
	if err != nil {
		return nil, fmt.Errorf("label vectors: %w", err)
	}
	for _, v := range got {
		out[v.Key] = v
	}
	return out, nil
}

// DeleteLabelVectors implements storage.EntityStore.
func (s *EntityStore) DeleteLabelVectors(ctx context.Context, model string) (int, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM entity_label_vectors WHERE model_id = $1`, model)
	if err != nil {
		return 0, fmt.Errorf("delete label vectors: %w", err)
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}
