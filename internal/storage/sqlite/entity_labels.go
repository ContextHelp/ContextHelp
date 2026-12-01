package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/entitylabel"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/rowscan"
)

// entityLabelsDDL creates the label table and the merge columns of
// entities (ADR-087 section 2). A label is owned by the entity row whose
// text carried it and is never moved: a merge only redirects the row, so
// an unmerge has no label to restore. Columns, an index and a new table
// only; a replay is a no-op.
var entityLabelsDDL = []string{
	`CREATE TABLE IF NOT EXISTS entity_labels (
		id               TEXT PRIMARY KEY,
		entity_slug      TEXT NOT NULL REFERENCES entities(slug) ON DELETE CASCADE,
		lang             TEXT NOT NULL,
		label            TEXT NOT NULL,
		norm             TEXT NOT NULL,
		kind             TEXT NOT NULL DEFAULT 'alt',
		source_object_id TEXT NOT NULL DEFAULT '',
		created_at       TEXT NOT NULL,
		UNIQUE (entity_slug, lang, norm, source_object_id)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_entity_labels_norm ON entity_labels(norm)`,
	`CREATE INDEX IF NOT EXISTS idx_entity_labels_entity ON entity_labels(entity_slug)`,
	`CREATE INDEX IF NOT EXISTS idx_entity_labels_source ON entity_labels(source_object_id) WHERE source_object_id <> ''`,
}

// migrate071EntityLabels creates entity_labels, adds the merge columns
// to entities and labels the entities already stored (reindex_auto: no
// model, derived from stored data). Idempotent.
func migrate071EntityLabels(ctx context.Context, d *Driver) error {
	for _, col := range [][2]string{
		{"merged_into", "TEXT NOT NULL DEFAULT ''"},
		{"merged_via", "TEXT NOT NULL DEFAULT ''"},
		{"merge_method", "TEXT NOT NULL DEFAULT ''"},
		{"merged_at", "TEXT NOT NULL DEFAULT ''"},
	} {
		if err := addTableColumnIfMissing(ctx, d, "entities", col[0], col[1]); err != nil {
			return fmt.Errorf("add entities.%s: %w", col[0], err)
		}
	}
	for _, stmt := range entityLabelsDDL {
		if _, err := d.db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("create entity labels: %w", err)
		}
	}
	if _, err := d.db.ExecContext(ctx,
		`CREATE INDEX IF NOT EXISTS idx_entities_merged_into ON entities(merged_into) WHERE merged_into <> ''`); err != nil {
		return fmt.Errorf("index entities.merged_into: %w", err)
	}
	if _, err := backfillEntityLabels(ctx, d.db); err != nil {
		return fmt.Errorf("backfill entity labels: %w", err)
	}
	return nil
}

// labelScope is the clause keeping the labels a scoped viewer may see:
// those of the entity record itself (no source object) and those whose
// source object the scope selects; empty with no scope. The labels are
// the query's entity_labels l.
func labelScope(sc *storage.Scope) (string, []any) {
	if sc == nil {
		return "", nil
	}
	vis, args := visibleObjects(*sc)
	return " AND (l.source_object_id = '' OR l.source_object_id IN " + vis + ")", args
}

const labelColumns = `l.id, l.entity_slug, COALESCE(NULLIF(entities.merged_into, ''), entities.slug),
	entities.namespace, l.lang, l.label, l.norm, l.kind, l.source_object_id, l.created_at`

func scanLabel(rows *sql.Rows) (storage.EntityLabel, error) {
	var l storage.EntityLabel
	var created string
	if err := rows.Scan(&l.ID, &l.EntitySlug, &l.Canonical, &l.Namespace, &l.Lang, &l.Label,
		&l.Norm, &l.Kind, &l.SourceObjectID, &created); err != nil {
		return l, fmt.Errorf("scan entity label: %w", err)
	}
	l.CreatedAt, _ = time.Parse(time.RFC3339, created)
	return l, nil
}

// AddLabels implements storage.EntityStore.
func (s *EntityStore) AddLabels(ctx context.Context, labels []storage.EntityLabel) (int, error) {
	if len(labels) == 0 {
		return 0, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("add labels: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	stored := 0
	byOwner := map[string][]string{}
	for _, l := range labels {
		var one int
		switch err := tx.QueryRowContext(ctx, `SELECT 1 FROM entities WHERE slug = ?`, l.EntitySlug).Scan(&one); {
		case errors.Is(err, sql.ErrNoRows):
			return 0, fmt.Errorf("add label %q: entity %q: %w", l.Label, l.EntitySlug, storage.ErrNotFound)
		case err != nil:
			return 0, fmt.Errorf("add label: %w", err)
		}
		if l.ID == "" || l.Norm == "" {
			nl, ok := storage.NewEntityLabel(l.EntitySlug, l.Lang, l.Label, l.Kind, l.SourceObjectID, l.CreatedAt)
			if !ok {
				continue
			}
			l = nl
		}
		if l.CreatedAt.IsZero() {
			l.CreatedAt = time.Now().UTC()
		}
		skip, kind, err := refineUnd(ctx, tx, l)
		if err != nil {
			return 0, err
		}
		if skip {
			continue
		}
		l.Kind = kind
		res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO entity_labels
			(id, entity_slug, lang, label, norm, kind, source_object_id, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			l.ID, l.EntitySlug, l.Lang, l.Label, l.Norm, l.Kind, l.SourceObjectID, l.CreatedAt.UTC().Format(time.RFC3339))
		if err != nil {
			return 0, fmt.Errorf("add label %q: %w", l.Label, err)
		}
		if n, _ := res.RowsAffected(); n > 0 {
			stored++
			if l.Kind != storage.LabelKindFormer {
				byOwner[l.EntitySlug] = append(byOwner[l.EntitySlug], l.Label)
			}
		}
	}
	// Aliases follow the labels: the owner and, when it is merged, the
	// entity it redirects to carry each new name.
	for owner, names := range byOwner {
		if err := syncAliases(ctx, tx, owner, names); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("add labels: commit: %w", err)
	}
	return stored, nil
}

// refineUnd settles a label against the und label of the same owner
// and key: a record label (no source object) in a known language
// replaces it, inheriting its pref kind, and an und record label yields
// to a label in any language. skip says
// the label is not stored; kind is the kind to store it with.
func refineUnd(ctx context.Context, tx *sql.Tx, l storage.EntityLabel) (skip bool, kind string, err error) {
	kind = l.Kind
	if l.Lang == storage.LabelLangUndetermined {
		var n int
		err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM entity_labels WHERE entity_slug = ? AND norm = ?`, l.EntitySlug, l.Norm).Scan(&n)
		if err != nil {
			return false, kind, fmt.Errorf("add label: %w", err)
		}
		return n > 0 && l.SourceObjectID == "", kind, nil
	}
	if l.SourceObjectID != "" {
		// A label of an object is visible with that object only; the
		// record's own und label stays visible with the record.
		return false, kind, nil
	}
	var old string
	switch err = tx.QueryRowContext(ctx, `SELECT kind FROM entity_labels
		WHERE entity_slug = ? AND norm = ? AND lang = 'und' AND source_object_id = ''`, l.EntitySlug, l.Norm).Scan(&old); {
	case errors.Is(err, sql.ErrNoRows):
		return false, kind, nil
	case err != nil:
		return false, kind, fmt.Errorf("add label: %w", err)
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM entity_labels
		WHERE entity_slug = ? AND norm = ? AND lang = 'und' AND source_object_id = ''`, l.EntitySlug, l.Norm); err != nil {
		return false, kind, fmt.Errorf("add label: %w", err)
	}
	if old == storage.LabelKindPref {
		kind = storage.LabelKindPref
	}
	return false, kind, nil
}

// syncAliases adds names to the aliases of owner and of the entity it
// is merged into, by match key.
func syncAliases(ctx context.Context, tx *sql.Tx, owner string, names []string) error {
	tt := &mergeTx{ctx: ctx, tx: tx}
	e, err := tt.Entity(ctx, owner)
	if err != nil {
		return err
	}
	targets := []*storage.Entity{e}
	if e.MergedInto != "" {
		if w, err := tt.Entity(ctx, e.MergedInto); err == nil {
			targets = append(targets, w)
		}
	}
	for _, t := range targets {
		aliases := storage.AliasesAfterMerge(t, names...)
		if slices.Equal(aliases, t.Aliases) {
			continue
		}
		if err := tt.SetAliases(ctx, t.Slug, aliases); err != nil {
			return err
		}
	}
	return nil
}

// Labels implements storage.EntityStore.
func (s *EntityStore) Labels(ctx context.Context, slug string) ([]storage.EntityLabel, error) {
	if _, err := s.Get(ctx, slug); err != nil {
		return nil, err
	}
	clause, args := entityScope(s.scope)
	lclause, largs := labelScope(s.scope)
	// #nosec G202 -- clauses are fixed SQL over compiled predicates; values are bound.
	rows, err := s.db.QueryContext(ctx, `SELECT `+labelColumns+`
		FROM entity_labels l JOIN entities ON entities.slug = l.entity_slug
		WHERE (l.entity_slug = ? OR entities.merged_into = ?)`+clause+lclause+`
		ORDER BY l.kind, l.lang, l.norm, l.entity_slug, l.source_object_id`,
		slices.Concat([]any{slug, slug}, args, largs)...)
	if err != nil {
		return nil, fmt.Errorf("list entity labels: %w", err)
	}
	defer rows.Close()
	return rowscan.All(rows, scanLabel)
}

// ListLabels implements storage.EntityStore.
func (s *EntityStore) ListLabels(ctx context.Context, filter storage.LabelFilter) ([]storage.EntityLabel, error) {
	if s.noEntities() {
		return []storage.EntityLabel{}, nil
	}
	q := `SELECT ` + labelColumns + ` FROM entity_labels l JOIN entities ON entities.slug = l.entity_slug WHERE 1=1`
	var args []any
	if filter.Namespace != "" {
		q += " AND entities.namespace = ?"
		args = append(args, filter.Namespace)
	}
	if filter.Norm != "" {
		q += " AND l.norm = ?"
		args = append(args, filter.Norm)
	}
	clause, sargs := entityScope(s.scope)
	lclause, largs := labelScope(s.scope)
	// #nosec G202 -- clauses are fixed SQL over compiled predicates; values are bound.
	rows, err := s.db.QueryContext(ctx, q+clause+lclause+` ORDER BY entities.namespace, l.norm, l.entity_slug, l.lang, l.source_object_id`,
		slices.Concat(args, sargs, largs)...)
	if err != nil {
		return nil, fmt.Errorf("list entity labels: %w", err)
	}
	defer rows.Close()
	return rowscan.All(rows, scanLabel)
}

// resolveLabel is the third step of Resolve: the entity whose labels
// carry the match key of mention, or not found when none or more than
// one canonical entity does.
func (s *EntityStore) resolveLabel(ctx context.Context, mention string) (*storage.Entity, error) {
	norm := entitylabel.Norm(mention)
	if norm == "" {
		return nil, errEntityNotFound
	}
	lclause, largs := labelScope(s.scope)
	// #nosec G202 -- clause is fixed SQL over compiled predicates; values are bound.
	slugs, err := queryStrings(ctx, s.db, `SELECT DISTINCT COALESCE(NULLIF(entities.merged_into, ''), entities.slug)
		FROM entity_labels l JOIN entities ON entities.slug = l.entity_slug
		WHERE l.norm = ? AND l.kind <> 'former'`+lclause, slices.Concat([]any{norm}, largs)...)
	if err != nil {
		return nil, fmt.Errorf("resolve label: %w", err)
	}
	var found *storage.Entity
	for _, slug := range slugs {
		e, err := s.Get(ctx, slug)
		if errors.Is(err, storage.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if found != nil {
			return nil, errEntityNotFound // ambiguous
		}
		found = e
	}
	if found == nil {
		return nil, errEntityNotFound
	}
	return found, nil
}

// canonical answers with the entity e is merged into, when the scope
// shows it; e itself otherwise.
func (s *EntityStore) canonical(ctx context.Context, e *storage.Entity) *storage.Entity {
	if e == nil || e.MergedInto == "" {
		return e
	}
	if w, err := s.Get(ctx, e.MergedInto); err == nil && w != nil {
		return w
	}
	return e
}

// hideAliases drops from e the aliases a scoped viewer must not learn:
// those that only labels of objects it cannot see carry.
func (s *EntityStore) hideAliases(ctx context.Context, e *storage.Entity) {
	if s.scope == nil || e == nil || len(e.Aliases) == 0 {
		return
	}
	const groupNorms = `SELECT DISTINCT l.norm FROM entity_labels l
		JOIN entities ON entities.slug = l.entity_slug
		WHERE (l.entity_slug = ? OR entities.merged_into = ?)`
	lclause, largs := labelScope(s.scope)
	all, err := queryStrings(ctx, s.db, groupNorms, e.Slug, e.Slug)
	if err != nil {
		return
	}
	// #nosec G202 -- clause is fixed SQL over compiled predicates; values are bound.
	seen, err := queryStrings(ctx, s.db, groupNorms+lclause, slices.Concat([]any{e.Slug, e.Slug}, largs)...)
	if err != nil {
		return
	}
	e.Aliases = visibleAliases(e, all, seen)
}

// BackfillLabels implements storage.EntityStore.
func (s *EntityStore) BackfillLabels(ctx context.Context) (int, error) {
	return backfillEntityLabels(ctx, s.db)
}

// backfillEntityLabels labels every entity record (labelEntityRecord).
// Deterministic and repeatable.
func backfillEntityLabels(ctx context.Context, db *sql.DB) (int, error) {
	type ent struct {
		slug, title string
		aliases     []string
	}
	rows, err := db.QueryContext(ctx, `SELECT slug, title, aliases FROM entities ORDER BY slug`)
	if err != nil {
		return 0, fmt.Errorf("backfill labels: %w", err)
	}
	defer rows.Close()
	ents, err := rowscan.All(rows, func(r *sql.Rows) (ent, error) {
		var e ent
		var aliases, title sql.NullString
		err := r.Scan(&e.slug, &title, &aliases)
		e.title = title.String
		if aliases.Valid && aliases.String != "" {
			_ = json.Unmarshal([]byte(aliases.String), &e.aliases)
		}
		return e, err
	})
	if err != nil {
		return 0, fmt.Errorf("backfill labels: %w", err)
	}
	total := 0
	for _, e := range ents {
		n, err := insertRecordLabels(ctx, db, e.slug, e.title, e.aliases)
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

// dbExec is the part of *sql.DB and *sql.Tx the label writers use.
type dbExec interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// queryStrings runs a query whose one column is text and returns it.
func queryStrings(ctx context.Context, db dbExec, q string, args ...any) ([]string, error) {
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return rowscan.All(rows, func(r *sql.Rows) (string, error) {
		var v string
		err := r.Scan(&v)
		return v, err
	})
}

// labelEntityRecord keeps the labels of an entity record in step with
// its title and aliases after a write.
func labelEntityRecord(ctx context.Context, db dbExec, slug, title string, aliases []string) error {
	_, err := insertRecordLabels(ctx, db, slug, title, aliases)
	return err
}

// insertRecordLabels labels one entity from its title, its aliases and
// its slug, in the language und, skipping a name the entity already
// carries a label for. Returns how many labels it stored.
func insertRecordLabels(ctx context.Context, db dbExec, slug, title string, aliases []string) (int, error) {
	norms, err := queryStrings(ctx, db, `SELECT norm FROM entity_labels WHERE entity_slug = ?
		OR entity_slug IN (SELECT slug FROM entities WHERE merged_into = ?)`, slug, slug)
	if err != nil {
		return 0, fmt.Errorf("label entity %s: %w", slug, err)
	}
	have := map[string]bool{}
	for _, n := range norms {
		have[n] = true
	}
	type cand struct{ label, kind string }
	cands := []cand{{title, storage.LabelKindPref}}
	for _, a := range aliases {
		cands = append(cands, cand{a, storage.LabelKindAlt})
	}
	cands = append(cands, cand{storage.MentionTitle(slug), storage.LabelKindAlt})
	now := time.Now().UTC()
	stored := 0
	for _, c := range cands {
		l, ok := storage.NewEntityLabel(slug, storage.LabelLangUndetermined, c.label, c.kind, "", now)
		if !ok || have[l.Norm] {
			continue
		}
		have[l.Norm] = true
		if _, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO entity_labels
			(id, entity_slug, lang, label, norm, kind, source_object_id, created_at)
			VALUES (?, ?, ?, ?, ?, ?, '', ?)`,
			l.ID, l.EntitySlug, l.Lang, l.Label, l.Norm, l.Kind, now.Format(time.RFC3339)); err != nil {
			return stored, fmt.Errorf("label entity %s: %q: %w", slug, c.label, err)
		}
		stored++
	}
	return stored, nil
}

// Merge implements storage.EntityStore.
func (s *EntityStore) Merge(ctx context.Context, loser, winner string, method storage.MergeMethod) error {
	return s.inMergeTx(ctx, func(tx storage.MergeTx) error {
		return storage.MergeEntities(ctx, tx, loser, winner, method)
	})
}

// Unmerge implements storage.EntityStore.
func (s *EntityStore) Unmerge(ctx context.Context, slug string) error {
	return s.inMergeTx(ctx, func(tx storage.MergeTx) error {
		return storage.UnmergeEntity(ctx, tx, slug)
	})
}

func (s *EntityStore) inMergeTx(ctx context.Context, fn func(storage.MergeTx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("merge: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(&mergeTx{ctx: ctx, tx: tx}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("merge: commit: %w", err)
	}
	return nil
}

// mergeTx is storage.MergeTx over one SQLite transaction.
type mergeTx struct {
	ctx context.Context
	tx  *sql.Tx
}

var _ storage.MergeTx = (*mergeTx)(nil)

func (m *mergeTx) Entity(ctx context.Context, slug string) (*storage.Entity, error) {
	return scanEntity(m.tx.QueryRowContext(ctx, `SELECT `+entityColumns+` FROM entities WHERE slug = ?`, slug))
}

func (m *mergeTx) exec(ctx context.Context, q string, args ...any) error {
	if _, err := m.tx.ExecContext(ctx, q, args...); err != nil {
		return fmt.Errorf("merge: %w", err)
	}
	return nil
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

func (m *mergeTx) Repoint(ctx context.Context, from, to string) error {
	return m.exec(ctx, `UPDATE entities SET merged_into = ?, merged_via = ?, updated_at = ? WHERE merged_into = ?`, to, from, now(), from)
}

func (m *mergeTx) SetMerged(ctx context.Context, slug, into string, method storage.MergeMethod) error {
	return m.exec(ctx, `UPDATE entities SET merged_into = ?, merged_via = '', merge_method = ?, merged_at = ?, updated_at = ? WHERE slug = ?`,
		into, string(method), now(), now(), slug)
}

func (m *mergeTx) ClearMerged(ctx context.Context, slug string) error {
	return m.exec(ctx, `UPDATE entities SET merged_into = '', merged_via = '', merge_method = '', merged_at = '', updated_at = ? WHERE slug = ?`, now(), slug)
}

func (m *mergeTx) ViaChildren(ctx context.Context, slug, into string) ([]string, error) {
	return m.slugs(ctx, `SELECT slug FROM entities WHERE merged_via = ? AND merged_into = ? ORDER BY slug`, slug, into)
}

func (m *mergeTx) Restore(ctx context.Context, via, into string) error {
	return m.exec(ctx, `UPDATE entities SET merged_into = ?, merged_via = '', updated_at = ? WHERE merged_via = ? AND merged_into = ?`, via, now(), via, into)
}

func (m *mergeTx) Members(ctx context.Context, slug string) ([]string, error) {
	return m.slugs(ctx, `SELECT slug FROM entities WHERE slug = ? OR merged_into = ? ORDER BY slug`, slug, slug)
}

func (m *mergeTx) slugs(ctx context.Context, q string, args ...any) ([]string, error) {
	out, err := queryStrings(ctx, m.tx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("merge: %w", err)
	}
	return out, nil
}

func (m *mergeTx) Names(ctx context.Context, slug string) (storage.EntityNames, error) {
	e, err := m.Entity(ctx, slug)
	if err != nil {
		return storage.EntityNames{}, err
	}
	labels, err := m.slugs(ctx, `SELECT label FROM entity_labels WHERE entity_slug = ? AND kind <> 'former' ORDER BY norm, lang`, slug)
	if err != nil {
		return storage.EntityNames{}, err
	}
	return storage.EntityNames{Title: e.Title, Aliases: e.Aliases, Labels: labels}, nil
}

func (m *mergeTx) SetAliases(ctx context.Context, slug string, aliases []string) error {
	b, _ := json.Marshal(aliases)
	return m.exec(ctx, `UPDATE entities SET aliases = ?, updated_at = ? WHERE slug = ?`, string(b), now(), slug)
}

// visibleAliases keeps the aliases of e a scoped viewer may see: those
// no label carries, and those a label it sees (seen) or the title
// carries. all holds the match keys of every label of the entity and of
// what is merged into it.
func visibleAliases(e *storage.Entity, all, seen []string) []string {
	hidden := map[string]bool{}
	for _, n := range all {
		hidden[n] = true
	}
	for _, n := range seen {
		delete(hidden, n)
	}
	delete(hidden, entitylabel.Norm(e.Title))
	kept := e.Aliases[:0:0]
	for _, a := range e.Aliases {
		if !hidden[entitylabel.Norm(a)] {
			kept = append(kept, a)
		}
	}
	return kept
}

func (m *mergeTx) SetMetadata(ctx context.Context, slug string, md map[string]any) error {
	b, _ := json.Marshal(md)
	return m.exec(ctx, `UPDATE entities SET metadata = ?, updated_at = ? WHERE slug = ?`, string(b), now(), slug)
}
