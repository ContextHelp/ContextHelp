package indexsig

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/taglabel"
)

// TagKeysSignatureID is the index_signatures row recording the rule and
// tags.joiner setting the stored objects.tag_keys were computed under.
const TagKeysSignatureID = "tag_keys"

// tagKeysRule names the key rule; change it when taglabel.MatchKey
// changes what it returns, so every stored key is recomputed.
const tagKeysRule = "matchkey-v1"

// TagKeysSignature is the signature the stored tag keys must carry under
// the active tags.joiner, and its readable summary.
func TagKeysSignature() (hash, summary string) {
	j := taglabel.Joiners()
	return tagKeysRule + " joiners=" + j, "rule=" + tagKeysRule + " tags.joiner=" + j
}

// tagKeysPage is how many objects one reconcile transaction re-keys.
const tagKeysPage = 500

// ReconcileTagKeys makes every object's tag_keys the keys of its tags
// under the active tags.joiner (storage.TagKeysJSON), then stamps the
// signature. It does nothing when the stamped signature already matches,
// so it is cheap on every open; it re-keys every row when the stamp is
// absent (a database the tag_keys migration just reached) or names
// another joiner setting. Pages commit one by one and only the stamp
// marks the end, so a run cut short is simply run again: it is
// idempotent. Rows whose keys already match are left untouched. It
// returns how many rows it changed.
func ReconcileTagKeys(ctx context.Context, db *sql.DB, d Dialect) (int, error) {
	want, summary := TagKeysSignature()
	row, err := Load(ctx, db, d, TagKeysSignatureID)
	if err != nil {
		return 0, err
	}
	if row != nil && row.SignatureHash == want {
		return 0, nil
	}
	list, update := `SELECT id, tags FROM objects WHERE id > ? ORDER BY id LIMIT ?`,
		`UPDATE objects SET tag_keys = ? WHERE id = ? AND tag_keys <> ?`
	if d == DialectPostgres {
		list = `SELECT id, tags::text FROM objects WHERE id > $1 ORDER BY id LIMIT $2`
		update = `UPDATE objects SET tag_keys = $1::jsonb WHERE id = $2 AND tag_keys <> $1::jsonb`
	}
	changed, after := 0, ""
	for {
		n, last, c, err := reconcileTagKeysPage(ctx, db, d, list, update, after)
		if err != nil {
			return changed, err
		}
		changed += c
		if n < tagKeysPage {
			break
		}
		after = last
	}
	if err := Upsert(ctx, db, d, TagKeysSignatureID, want, summary); err != nil {
		return changed, err
	}
	return changed, nil
}

type keyedRow struct{ id, keys string }

// readTagKeysPage is the next page of rows after after, each with the
// keys its stored tags have under the active tags.joiner.
func readTagKeysPage(ctx context.Context, db *sql.DB, list, after string) ([]keyedRow, error) {
	rows, err := db.QueryContext(ctx, list, after, tagKeysPage)
	if err != nil {
		return nil, fmt.Errorf("reconcile tag keys: list: %w", err)
	}
	defer rows.Close()
	var page []keyedRow
	for rows.Next() {
		var id string
		var raw sql.NullString
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, fmt.Errorf("reconcile tag keys: scan: %w", err)
		}
		var tags []storage.Tag
		// A malformed tags value holds no tag, as everywhere tags are read.
		_ = json.Unmarshal([]byte(raw.String), &tags)
		page = append(page, keyedRow{id, storage.TagKeysJSON(tags)})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reconcile tag keys: list: %w", err)
	}
	return page, nil
}

func reconcileTagKeysPage(ctx context.Context, db *sql.DB, d Dialect, list, update, after string) (n int, last string, changed int, err error) {
	page, err := readTagKeysPage(ctx, db, list, after)
	if err != nil {
		return 0, "", 0, err
	}
	if len(page) == 0 {
		return 0, after, 0, nil
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, "", 0, fmt.Errorf("reconcile tag keys: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, k := range page {
		var res sql.Result
		if d == DialectPostgres {
			res, err = tx.ExecContext(ctx, update, k.keys, k.id)
		} else {
			res, err = tx.ExecContext(ctx, update, k.keys, k.id, k.keys)
		}
		if err != nil {
			return 0, "", 0, fmt.Errorf("reconcile tag keys: update %s: %w", k.id, err)
		}
		if a, _ := res.RowsAffected(); a > 0 {
			changed++
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, "", 0, fmt.Errorf("reconcile tag keys: commit: %w", err)
	}
	return len(page), page[len(page)-1].id, changed, nil
}
