package postgres

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/lib/pq"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// SuggestFeedbackStore implements storage.SuggestFeedbackStore for Postgres.
type SuggestFeedbackStore struct {
	db *sql.DB
}

var _ storage.SuggestFeedbackStore = (*SuggestFeedbackStore)(nil)

// SuggestFeedback is the driver's suggestion feedback store.
func (d *Driver) SuggestFeedback() storage.SuggestFeedbackStore {
	return &SuggestFeedbackStore{db: d.db}
}

// Record adds d to its counters in one upsert.
func (s *SuggestFeedbackStore) Record(ctx context.Context, d storage.SuggestDecision) error {
	acc, dis := 0, 1
	if d.Accepted {
		acc, dis = 1, 0
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO suggest_feedback (owner_principal, kind, value_key, accepted, dismissed, decided_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (owner_principal, kind, value_key) DO UPDATE SET
			accepted = suggest_feedback.accepted + EXCLUDED.accepted,
			dismissed = suggest_feedback.dismissed + EXCLUDED.dismissed,
			decided_at = EXCLUDED.decided_at`,
		storage.PrincipalOrOwner(d.Principal), d.Kind, d.Key, acc, dis, d.At.UTC(),
	)
	if err != nil {
		return fmt.Errorf("suggest_feedback record: %w", err)
	}
	return nil
}

// Tallies reads the counters of keys for principal and kind.
func (s *SuggestFeedbackStore) Tallies(ctx context.Context, principal, kind string, keys []string) (map[string]storage.SuggestTally, error) {
	out := map[string]storage.SuggestTally{}
	if len(keys) == 0 {
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT value_key, accepted, dismissed FROM suggest_feedback
		WHERE owner_principal = $1 AND kind = $2 AND value_key = ANY($3)`,
		storage.PrincipalOrOwner(principal), kind, pq.Array(keys))
	if err != nil {
		return nil, fmt.Errorf("suggest_feedback tallies: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var t storage.SuggestTally
		if err := rows.Scan(&key, &t.Accepted, &t.Dismissed); err != nil {
			return nil, fmt.Errorf("suggest_feedback tallies: %w", err)
		}
		out[key] = t
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("suggest_feedback tallies: %w", err)
	}
	return out, nil
}
