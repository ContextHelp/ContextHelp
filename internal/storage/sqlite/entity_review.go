package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/rowscan"
)

// entityReviewDDL creates the review queue of semantic merge
// candidates and the cache of label vectors (ADR-087 section 2). Both
// are derived data: a candidate is rebuilt by the next semantic pass, a
// vector by embedding its text again. Tables and indexes only; a replay
// is a no-op.
var entityReviewDDL = []string{
	`CREATE TABLE IF NOT EXISTS entity_merge_candidates (
		id             TEXT PRIMARY KEY,
		namespace      TEXT NOT NULL,
		loser          TEXT NOT NULL REFERENCES entities(slug) ON DELETE CASCADE,
		winner         TEXT NOT NULL REFERENCES entities(slug) ON DELETE CASCADE,
		loser_label    TEXT NOT NULL DEFAULT '',
		winner_label   TEXT NOT NULL DEFAULT '',
		method         TEXT NOT NULL DEFAULT '',
		cosine         REAL NOT NULL DEFAULT 0,
		similarity     REAL NOT NULL DEFAULT 0,
		signals        TEXT NOT NULL DEFAULT '[]',
		cross_language INTEGER NOT NULL DEFAULT 0,
		verdict        TEXT NOT NULL DEFAULT '',
		status         TEXT NOT NULL DEFAULT 'pending',
		reason         TEXT NOT NULL DEFAULT '',
		created_at     TEXT NOT NULL,
		updated_at     TEXT NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS idx_entity_merge_candidates_status ON entity_merge_candidates(namespace, status)`,
	`CREATE INDEX IF NOT EXISTS idx_entity_merge_candidates_loser ON entity_merge_candidates(loser)`,
	`CREATE INDEX IF NOT EXISTS idx_entity_merge_candidates_winner ON entity_merge_candidates(winner)`,
	`CREATE TABLE IF NOT EXISTS entity_label_vectors (
		key        TEXT NOT NULL,
		model_id   TEXT NOT NULL,
		vector     BLOB NOT NULL,
		created_at TEXT NOT NULL,
		PRIMARY KEY (key, model_id)
	)`,
}

// migrate072EntityReview creates the review queue and the label vector
// cache. Idempotent.
func migrate072EntityReview(ctx context.Context, d *Driver) error {
	for _, stmt := range entityReviewDDL {
		if _, err := d.db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("create entity review tables: %w", err)
		}
	}
	return nil
}

const candidateColumns = `id, namespace, loser, winner, loser_label, winner_label, method, cosine, similarity,
	signals, cross_language, verdict, status, reason, created_at, updated_at`

func scanCandidate(rows *sql.Rows) (storage.MergeCandidate, error) {
	var c storage.MergeCandidate
	var signals, status, created, updated string
	var cross int
	if err := rows.Scan(&c.ID, &c.Namespace, &c.Loser, &c.Winner, &c.LoserLabel, &c.WinnerLabel, &c.Method,
		&c.Cosine, &c.Similarity, &signals, &cross, &c.Verdict, &status, &c.Reason, &created, &updated); err != nil {
		return c, fmt.Errorf("scan merge candidate: %w", err)
	}
	_ = json.Unmarshal([]byte(signals), &c.Signals)
	c.CrossLanguage = cross != 0
	c.Status = storage.CandidateStatus(status)
	c.CreatedAt, _ = time.Parse(time.RFC3339, created)
	c.UpdatedAt, _ = time.Parse(time.RFC3339, updated)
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
	at := time.Now().UTC().Format(time.RFC3339)
	for _, c := range cands {
		if !c.Status.Valid() {
			c.Status = storage.CandidatePending
		}
		signals, _ := json.Marshal(nonNil(c.Signals))
		cross := 0
		if c.CrossLanguage {
			cross = 1
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO entity_merge_candidates (`+candidateColumns+`)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET
				loser = excluded.loser, winner = excluded.winner,
				loser_label = excluded.loser_label, winner_label = excluded.winner_label,
				method = excluded.method, cosine = excluded.cosine, similarity = excluded.similarity,
				signals = excluded.signals, cross_language = excluded.cross_language,
				verdict = excluded.verdict, status = excluded.status, reason = excluded.reason,
				updated_at = excluded.updated_at
			WHERE entity_merge_candidates.status = 'pending'`,
			storage.PairID(c.Loser, c.Winner), c.Namespace, c.Loser, c.Winner, c.LoserLabel, c.WinnerLabel, c.Method,
			c.Cosine, c.Similarity, string(signals), cross, c.Verdict, string(c.Status), c.Reason, at, at); err != nil {
			return fmt.Errorf("upsert merge candidate %s/%s: %w", c.Loser, c.Winner, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("upsert merge candidates: commit: %w", err)
	}
	return nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// ListMergeCandidates implements storage.EntityStore.
func (s *EntityStore) ListMergeCandidates(ctx context.Context, f storage.MergeCandidateFilter) ([]storage.MergeCandidate, error) {
	q := `SELECT ` + candidateColumns + ` FROM entity_merge_candidates WHERE 1=1`
	var args []any
	if f.Namespace != "" {
		q += " AND namespace = ?"
		args = append(args, f.Namespace)
	}
	if f.Status != "" {
		q += " AND status = ?"
		args = append(args, string(f.Status))
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY namespace, winner, loser`, args...)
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
	return m.exec(ctx, `UPDATE entity_merge_candidates SET status = ?, updated_at = ? WHERE id = ?`,
		string(status), now(), storage.PairID(a, b))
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
	at := time.Now().UTC().Format(time.RFC3339)
	for _, v := range vecs {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO entity_label_vectors (key, model_id, vector, created_at)
			VALUES (?, ?, ?, ?)`, v.Key, v.Model, storage.EncodeVector(v.Vector), at); err != nil {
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
	const chunk = 400
	for i := 0; i < len(keys); i += chunk {
		part := keys[i:min(i+chunk, len(keys))]
		args := []any{model}
		for _, k := range part {
			args = append(args, k)
		}
		got, err := s.labelVectorChunk(ctx, model, args, len(part))
		if err != nil {
			return nil, err
		}
		for _, v := range got {
			out[v.Key] = v
		}
	}
	return out, nil
}

// labelVectorChunk reads the vectors of one chunk of keys: args holds the
// model, then the n keys.
func (s *EntityStore) labelVectorChunk(ctx context.Context, model string, args []any, n int) ([]storage.LabelVector, error) {
	// #nosec G202 -- the placeholders are fixed; values are bound.
	rows, err := s.db.QueryContext(ctx, `SELECT key, vector, created_at FROM entity_label_vectors
		WHERE model_id = ? AND key IN (`+strings.TrimSuffix(strings.Repeat("?,", n), ",")+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("label vectors: %w", err)
	}
	defer rows.Close()
	got, err := rowscan.All(rows, func(r *sql.Rows) (storage.LabelVector, error) {
		var v storage.LabelVector
		var blob []byte
		var created string
		if err := r.Scan(&v.Key, &blob, &created); err != nil {
			return v, err
		}
		vec, ok := storage.DecodeVector(blob)
		if !ok {
			return v, fmt.Errorf("label vector %s: malformed", v.Key)
		}
		v.Vector, v.Model = vec, model
		v.CreatedAt, _ = time.Parse(time.RFC3339, created)
		return v, nil
	})
	if err != nil {
		return nil, fmt.Errorf("label vectors: %w", err)
	}
	return got, nil
}

// DeleteLabelVectors implements storage.EntityStore.
func (s *EntityStore) DeleteLabelVectors(ctx context.Context, model string) (int, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM entity_label_vectors WHERE model_id = ?`, model)
	if err != nil {
		return 0, fmt.Errorf("delete label vectors: %w", err)
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}
