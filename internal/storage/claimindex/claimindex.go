// Package claimindex maintains claim_index, the derived table that lists
// the claims of every object by entity, language and date (ADR-087
// section 3). Both storage drivers share it: the table holds no claim
// text, only the claim and entity identifiers, the language, the date and
// the hash of the quote, and it is rebuilt from the claim nodes of the
// objects' graphs, never edited. The graph is the source of truth.
package claimindex

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/indexsig"
)

// DDLSQLite creates claim_index on SQLite.
var DDLSQLite = []string{
	`CREATE TABLE IF NOT EXISTS claim_index (
		claim_id    TEXT NOT NULL,
		object_id   TEXT NOT NULL REFERENCES objects(id) ON DELETE CASCADE,
		entity_slug TEXT NOT NULL DEFAULT '',
		lang        TEXT NOT NULL DEFAULT '',
		as_of       TEXT NOT NULL DEFAULT '',
		quote_hash  TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (claim_id, entity_slug)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_claim_index_object ON claim_index(object_id)`,
	`CREATE INDEX IF NOT EXISTS idx_claim_index_entity ON claim_index(entity_slug, as_of) WHERE entity_slug <> ''`,
}

// DDLPostgres creates claim_index on PostgreSQL.
var DDLPostgres = []string{
	`CREATE TABLE IF NOT EXISTS claim_index (
		claim_id    TEXT NOT NULL,
		object_id   TEXT NOT NULL REFERENCES objects(id) ON DELETE CASCADE,
		entity_slug TEXT NOT NULL DEFAULT '',
		lang        TEXT NOT NULL DEFAULT '',
		as_of       TEXT NOT NULL DEFAULT '',
		quote_hash  TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (claim_id, entity_slug)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_claim_index_object ON claim_index(object_id)`,
	`CREATE INDEX IF NOT EXISTS idx_claim_index_entity ON claim_index(entity_slug, as_of) WHERE entity_slug <> ''`,
}

// DDL is the statements that create claim_index on dialect d.
func DDL(d indexsig.Dialect) []string {
	if d == indexsig.DialectPostgres {
		return DDLPostgres
	}
	return DDLSQLite
}

// Replace makes claim_index hold exactly the rows of obj's graph: the
// object's earlier rows go, the current ones are written. It runs in the
// transaction that writes the object.
func Replace(ctx context.Context, tx indexsig.DBTX, d indexsig.Dialect, obj *storage.KnowledgeObject) error {
	if err := Delete(ctx, tx, d, obj.ID); err != nil {
		return err
	}
	for _, r := range storage.ClaimIndexRows(obj) {
		q := `INSERT INTO claim_index (claim_id, object_id, entity_slug, lang, as_of, quote_hash)
			VALUES (?, ?, ?, ?, ?, ?)`
		if d == indexsig.DialectPostgres {
			q = numbered(q)
		}
		if _, err := tx.ExecContext(ctx, q, r.ClaimID, r.ObjectID, r.EntitySlug, r.Lang, r.AsOf, r.QuoteHash); err != nil {
			return fmt.Errorf("insert claim_index %s: %w", r.ClaimID, err)
		}
	}
	return nil
}

// Delete removes the rows of object id.
func Delete(ctx context.Context, tx indexsig.DBTX, d indexsig.Dialect, id string) error {
	q := `DELETE FROM claim_index WHERE object_id = ?`
	if d == indexsig.DialectPostgres {
		q = numbered(q)
	}
	if _, err := tx.ExecContext(ctx, q, id); err != nil {
		return fmt.Errorf("delete claim_index: %w", err)
	}
	return nil
}

// numbered turns ? placeholders into $1, $2, ...
func numbered(q string) string {
	var b strings.Builder
	n := 0
	for _, r := range q {
		if r == '?' {
			n++
			fmt.Fprintf(&b, "$%d", n)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// GraphReader reads the graph of the object id from the raw value of its
// graph_json column. A driver whose column may be sealed opens it first.
type GraphReader func(ctx context.Context, id string, raw []byte) (*storage.ObjectGraph, error)

// PlainGraph reads an unsealed graph_json value.
func PlainGraph(_ context.Context, _ string, raw []byte) (*storage.ObjectGraph, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var g storage.ObjectGraph
	if err := json.Unmarshal(raw, &g); err != nil {
		return nil, err
	}
	return &g, nil
}

// Rebuild rewrites claim_index from the claim nodes of every object's
// graph and returns the number of objects that hold claims. It reads only
// the objects whose graph mentions a claim node, unless scanAll is set: a
// graph sealed by column encryption cannot be searched for one, so every
// object is read and opened.
func Rebuild(ctx context.Context, db *sql.DB, d indexsig.Dialect, read GraphReader, scanAll bool) (int, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("rebuild claim_index: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM claim_index`); err != nil {
		return 0, fmt.Errorf("rebuild claim_index: clear: %w", err)
	}
	// graph_json is compact JSON text on SQLite and JSONB on PostgreSQL,
	// which prints a space after each colon.
	filter := `graph_json LIKE '%"node_type":"claim"%'`
	if d == indexsig.DialectPostgres {
		filter = `graph_json::text LIKE '%"node_type": "claim"%'`
	}
	if scanAll {
		filter = `TRUE`
	}
	all, err := readGraphs(ctx, tx, filter)
	if err != nil {
		return 0, err
	}
	objects := 0
	for _, p := range all {
		g, err := read(ctx, p.id, p.raw)
		if err != nil {
			return 0, fmt.Errorf("rebuild claim_index: read graph of %s: %w", p.id, err)
		}
		obj := &storage.KnowledgeObject{ID: p.id, Graph: g}
		rowsOf := storage.ClaimIndexRows(obj)
		if len(rowsOf) == 0 {
			continue
		}
		objects++
		if err := Replace(ctx, tx, d, obj); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("rebuild claim_index: commit: %w", err)
	}
	return objects, nil
}

// pendingGraph is the raw graph_json of one object.
type pendingGraph struct {
	id  string
	raw []byte
}

// readGraphs reads the id and raw graph of every object filter selects.
func readGraphs(ctx context.Context, tx *sql.Tx, filter string) ([]pendingGraph, error) {
	// #nosec G202 -- filter is one of the constant predicates Rebuild picks; no caller value reaches it.
	rows, err := tx.QueryContext(ctx, `SELECT id, graph_json FROM objects WHERE `+filter)
	if err != nil {
		return nil, fmt.Errorf("rebuild claim_index: scan: %w", err)
	}
	defer rows.Close()
	var all []pendingGraph
	for rows.Next() {
		var p pendingGraph
		if err := rows.Scan(&p.id, &p.raw); err != nil {
			return nil, fmt.Errorf("rebuild claim_index: scan row: %w", err)
		}
		all = append(all, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rebuild claim_index: scan: %w", err)
	}
	return all, nil
}

// Ensure checks the claim_index signature and rebuilds the table when it
// is absent or differs from the derivation in this build (a first boot, an
// upgrade that changed the derivation, a table restored from elsewhere),
// then stamps it. It reports whether it rebuilt.
func Ensure(ctx context.Context, db *sql.DB, d indexsig.Dialect, read GraphReader, scanAll bool) (bool, error) {
	hash, summary := indexsig.ComputeClaimIndex()
	stored, err := indexsig.Load(ctx, db, d, indexsig.ClaimIndexSignatureID)
	if err != nil {
		return false, fmt.Errorf("load claim_index signature: %w", err)
	}
	if stored != nil && stored.SignatureHash == hash {
		return false, nil
	}
	if _, err := Rebuild(ctx, db, d, read, scanAll); err != nil {
		return false, err
	}
	if err := indexsig.Upsert(ctx, db, d, indexsig.ClaimIndexSignatureID, hash, summary); err != nil {
		return false, fmt.Errorf("stamp claim_index signature: %w", err)
	}
	return true, nil
}
