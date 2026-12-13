package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// SuggestFeedbackStore implements storage.SuggestFeedbackStore for SQLite.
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
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (owner_principal, kind, value_key) DO UPDATE SET
			accepted = accepted + excluded.accepted,
			dismissed = dismissed + excluded.dismissed,
			decided_at = excluded.decided_at`,
		storage.PrincipalOrOwner(d.Principal), d.Kind, d.Key, acc, dis,
		d.At.UTC().Format(time.RFC3339),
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
	args := make([]any, 0, len(keys)+2)
	args = append(args, storage.PrincipalOrOwner(principal), kind)
	for _, k := range keys {
		args = append(args, k)
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT value_key, accepted, dismissed FROM suggest_feedback
		WHERE owner_principal = ? AND kind = ? AND value_key IN (`+placeholders(len(keys))+`)`, args...)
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

func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}
