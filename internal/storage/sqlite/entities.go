package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/rowscan"
)

type EntityStore struct {
	db *sql.DB
	// scope, when set, keeps every read to the entities the viewer may
	// see (see scope.go).
	scope *storage.Scope
}

// errEntityNotFound is the answer for a missing entity and for one the
// scope hides alike.
var errEntityNotFound = fmt.Errorf("entity %w", storage.ErrNotFound)

// noEntities reports whether the scope admits no entity at all.
func (s *EntityStore) noEntities() bool { return s.scope != nil && !s.scope.Entities }

// Upsert inserts or fully replaces an entity. Sets content_status = 'full' unless
// the caller has already populated it.
func (s *EntityStore) Upsert(ctx context.Context, entity *storage.Entity) error {
	if entity.ContentStatus == "" {
		entity.ContentStatus = storage.ContentStatusFull
	}

	aliases, _ := json.Marshal(entity.Aliases)
	metadata, _ := json.Marshal(entity.Metadata)

	_, err := s.db.ExecContext(ctx, `INSERT INTO entities (
		slug, title, description, namespace, aliases, metadata,
		content_status, version_hash, registry_url,
		created_at, updated_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(slug) DO UPDATE SET
		title          = excluded.title,
		description    = excluded.description,
		namespace      = excluded.namespace,
		aliases        = excluded.aliases,
		metadata       = excluded.metadata,
		content_status = excluded.content_status,
		version_hash   = excluded.version_hash,
		registry_url   = excluded.registry_url,
		updated_at     = excluded.updated_at`,
		entity.Slug, entity.Title, entity.Description, entity.Namespace,
		string(aliases), string(metadata),
		string(entity.ContentStatus), entity.VersionHash, entity.RegistryURL,
		entity.CreatedAt.Format(time.RFC3339), entity.UpdatedAt.Format(time.RFC3339),
	)
	if err != nil {
		return fmt.Errorf("upsert entity: %w", err)
	}
	return nil
}

// UpsertThin stores an index-only stub. Does NOT overwrite a 'full' record so that
// a prior on-demand pull is not clobbered by a subsequent thin sync.
func (s *EntityStore) UpsertThin(ctx context.Context, entity *storage.Entity) error {
	aliases, _ := json.Marshal(entity.Aliases)

	_, err := s.db.ExecContext(ctx, `INSERT INTO entities (
		slug, title, description, namespace, aliases, metadata,
		content_status, version_hash, registry_url,
		created_at, updated_at
	) VALUES (?, ?, '', ?, ?, '{}', 'thin', ?, ?, ?, ?)
	ON CONFLICT(slug) DO UPDATE SET
		title        = excluded.title,
		namespace    = excluded.namespace,
		aliases      = excluded.aliases,
		version_hash = excluded.version_hash,
		registry_url = excluded.registry_url,
		updated_at   = excluded.updated_at
	WHERE content_status != 'full'`,
		entity.Slug, entity.Title, entity.Namespace,
		string(aliases),
		entity.VersionHash, entity.RegistryURL,
		entity.CreatedAt.Format(time.RFC3339), entity.UpdatedAt.Format(time.RFC3339),
	)
	if err != nil {
		return fmt.Errorf("upsert thin entity: %w", err)
	}
	return nil
}

// SetContentStatus updates a single entity's content_status column.
func (s *EntityStore) SetContentStatus(ctx context.Context, slug string, status storage.ContentStatus) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE entities SET content_status = ?, updated_at = ? WHERE slug = ?`,
		string(status), time.Now().Format(time.RFC3339), slug,
	)
	if err != nil {
		return fmt.Errorf("set content status: %w", err)
	}
	return nil
}

func (s *EntityStore) Get(ctx context.Context, slug string) (*storage.Entity, error) {
	if s.noEntities() {
		return nil, errEntityNotFound
	}
	clause, sargs := entityScope(s.scope)
	// #nosec G202 -- clause is fixed SQL over compiled predicates; values are bound.
	row := s.db.QueryRowContext(ctx, `SELECT
		slug, title, description, namespace, aliases, metadata,
		content_status, version_hash, registry_url,
		created_at, updated_at, COALESCE(identity_key, '')
	FROM entities WHERE slug = ?`+clause, append([]any{slug}, sargs...)...)
	return scanEntity(row)
}

func (s *EntityStore) List(ctx context.Context, filter storage.EntityFilter) ([]*storage.Entity, error) {
	if s.noEntities() {
		return []*storage.Entity{}, nil
	}
	query := `SELECT slug, title, description, namespace, aliases, metadata,
		content_status, version_hash, registry_url,
		created_at, updated_at, COALESCE(identity_key, '') FROM entities WHERE 1=1`
	var args []any
	if clause, sargs := entityScope(s.scope); clause != "" {
		// #nosec G202 -- clause is fixed SQL over compiled predicates; values are bound.
		query += clause
		args = append(args, sargs...)
	}

	if filter.Namespace != "" {
		query += " AND namespace = ?"
		args = append(args, filter.Namespace)
	}
	if len(filter.Namespaces) > 0 {
		// One JSON array parameter, however many namespaces: no
		// variable-count limit to hit.
		set, err := json.Marshal(filter.Namespaces)
		if err != nil {
			return nil, fmt.Errorf("list entities: encode namespaces: %w", err)
		}
		query += " AND namespace IN (SELECT value FROM json_each(?))"
		args = append(args, string(set))
	}
	if filter.IdentityKey != "" {
		query += " AND identity_key = ?"
		args = append(args, filter.IdentityKey)
	}
	if filter.ContentStatus != "" {
		query += " AND content_status = ?"
		args = append(args, string(filter.ContentStatus))
	}
	if filter.Query != "" {
		query += ` AND (lower(slug) LIKE ? ESCAPE '\' OR lower(title) LIKE ? ESCAPE '\'
			OR EXISTS (SELECT 1 FROM json_each(aliases) WHERE lower(json_each.value) LIKE ? ESCAPE '\'))`
		p := storage.ContainsPattern(filter.Query)
		args = append(args, p, p, p)
	}

	query += " ORDER BY slug ASC"

	if filter.Limit > 0 {
		query += fmt.Sprintf(" LIMIT %d", filter.Limit)
	}
	if filter.Offset > 0 {
		query += fmt.Sprintf(" OFFSET %d", filter.Offset) // #nosec G202 -- integer value
	}

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list entities: %w", err)
	}
	defer rows.Close()

	return rowscan.All(rows, scanEntityFromRows)
}

// placeholderPredicate selects rows nothing was added to since a mention
// made them; the title is checked against the slug in Go.
const placeholderPredicate = `content_status = 'thin' AND COALESCE(description, '') = ''
	AND COALESCE(aliases, '') IN ('', 'null', '[]') AND COALESCE(metadata, '') IN ('', 'null', '{}')
	AND version_hash = '' AND registry_url = '' AND COALESCE(identity_key, '') = ''`

// SweepOrphanPlaceholders implements storage.EntityStore. It looks for
// orphans without a lock and deletes them in short transactions, each
// checking again: a capture may have named one since.
func (s *EntityStore) SweepOrphanPlaceholders(ctx context.Context) (int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT slug, title FROM entities WHERE `+placeholderPredicate)
	if err != nil {
		return 0, fmt.Errorf("sweep placeholders: %w", err)
	}
	found, err := rowscan.All(rows, func(r *sql.Rows) (e [2]string, err error) { return e, r.Scan(&e[0], &e[1]) })
	if err != nil {
		return 0, fmt.Errorf("sweep placeholders: %w", err)
	}
	if len(found) == 0 {
		return 0, nil
	}
	titles := make(map[string]string, len(found))
	for _, e := range found {
		titles[e[0]] = e[1]
	}
	rows, err = s.db.QueryContext(ctx, `SELECT to_id FROM edges WHERE to_type = 'entity'
		UNION SELECT from_id FROM edges WHERE from_type = 'entity'`)
	if err != nil {
		return 0, fmt.Errorf("sweep placeholders: edges: %w", err)
	}
	nodes, err := rowscan.All(rows, scanNamespace)
	if err != nil {
		return 0, fmt.Errorf("sweep placeholders: edges: %w", err)
	}
	deleted := 0
	for batch := range slices.Chunk(storage.UnnamedPlaceholders(titles, nodes), sweepBatch) {
		n, err := s.deleteUnnamed(ctx, batch)
		deleted += n
		if err != nil {
			return deleted, fmt.Errorf("sweep placeholders: %w", err)
		}
	}
	return deleted, nil
}

// sweepBatch is how many placeholders one transaction of the sweep
// deletes: the database's only writer meanwhile.
const sweepBatch = 100

// unnamedClause holds while no edge names the entity whose slug, mention
// URI, and that URI's query and fragment ranges are bound to ?1 to ?6.
// One subquery per test: joined with OR, SQLite uses the index for the
// node type alone and reads every entity edge for each slug.
const unnamedClause = `NOT EXISTS (SELECT 1 FROM edges WHERE to_type = 'entity' AND to_id IN (?1, ?2))
	AND NOT EXISTS (SELECT 1 FROM edges WHERE to_type = 'entity' AND to_id >= ?3 AND to_id < ?4)
	AND NOT EXISTS (SELECT 1 FROM edges WHERE to_type = 'entity' AND to_id >= ?5 AND to_id < ?6)
	AND NOT EXISTS (SELECT 1 FROM edges WHERE from_type = 'entity' AND from_id IN (?1, ?2))
	AND NOT EXISTS (SELECT 1 FROM edges WHERE from_type = 'entity' AND from_id >= ?3 AND from_id < ?4)
	AND NOT EXISTS (SELECT 1 FROM edges WHERE from_type = 'entity' AND from_id >= ?5 AND from_id < ?6)`

// #nosec G202 -- both clauses are constants; values are bound.
const deleteUnnamedSQL = `DELETE FROM entities WHERE slug = ?1 AND title = ?7 AND ` + placeholderPredicate + ` AND ` + unnamedClause

// deleteUnnamed deletes the slugs that are still placeholders no edge
// names, in one transaction.
func (s *EntityStore) deleteUnnamed(ctx context.Context, slugs []string) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()
	deleted := 0
	for _, slug := range slugs {
		node := storage.EntityMentionURI(slug)
		// The range of a prefix ends at its last byte plus one: @ follows ?
		// and $ follows #.
		res, err := tx.ExecContext(ctx, deleteUnnamedSQL,
			slug, node, node+"?", node+"@", node+"#", node+"$", storage.MentionTitle(slug))
		if err != nil {
			return 0, fmt.Errorf("delete: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, fmt.Errorf("delete: %w", err)
		}
		deleted += int(n)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit: %w", err)
	}
	return deleted, nil
}

// Namespaces returns each distinct namespace of the stored entities
// once, ascending. A scoped store lists the namespaces of the entities
// its scope shows only, as List does.
func (s *EntityStore) Namespaces(ctx context.Context) ([]string, error) {
	if s.noEntities() {
		return []string{}, nil
	}
	clause, sargs := entityScope(s.scope)
	// #nosec G202 -- clause is fixed SQL over compiled predicates; values are bound.
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT namespace FROM entities WHERE 1=1`+clause+` ORDER BY namespace`, sargs...)
	if err != nil {
		return nil, fmt.Errorf("list entity namespaces: %w", err)
	}
	defer rows.Close()
	return rowscan.All(rows, scanNamespace)
}

func scanNamespace(rows *sql.Rows) (string, error) {
	var ns string
	err := rows.Scan(&ns)
	return ns, err
}

func (s *EntityStore) Resolve(ctx context.Context, mention string) (*storage.Entity, error) {
	if s.noEntities() {
		return nil, errEntityNotFound
	}
	clause, sargs := entityScope(s.scope)
	// First try exact slug match.
	// #nosec G202 -- clause is fixed SQL over compiled predicates; values are bound.
	row := s.db.QueryRowContext(ctx, `SELECT
		slug, title, description, namespace, aliases, metadata,
		content_status, version_hash, registry_url,
		created_at, updated_at, COALESCE(identity_key, '')
	FROM entities WHERE slug = ?`+clause, append([]any{mention}, sargs...)...)
	entity, err := scanEntity(row)
	if err == nil {
		return entity, nil
	}

	// Try alias match.
	// #nosec G202 -- clause is fixed SQL over compiled predicates; values are bound.
	row = s.db.QueryRowContext(ctx, `SELECT
		slug, title, description, namespace, aliases, metadata,
		content_status, version_hash, registry_url,
		created_at, updated_at, COALESCE(identity_key, '')
	FROM entities WHERE EXISTS (
		SELECT 1 FROM json_each(aliases) WHERE json_each.value = ?
	)`+clause, append([]any{mention}, sargs...)...)
	return scanEntity(row)
}

func scanEntity(row *sql.Row) (*storage.Entity, error) {
	var e storage.Entity
	var aliasesJSON, metadataJSON, createdAt, updatedAt string
	var contentStatus string

	err := row.Scan(
		&e.Slug, &e.Title, &e.Description, &e.Namespace,
		&aliasesJSON, &metadataJSON,
		&contentStatus, &e.VersionHash, &e.RegistryURL,
		&createdAt, &updatedAt, &e.IdentityKey,
	)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("entity %w", storage.ErrNotFound)
		}
		return nil, fmt.Errorf("scan entity: %w", err)
	}

	if err := decodeJSONColumn(aliasesJSON, "aliases", &e.Aliases); err != nil {
		return nil, fmt.Errorf("scan entity: %w", err)
	}
	if err := decodeJSONColumn(metadataJSON, "metadata", &e.Metadata); err != nil {
		return nil, fmt.Errorf("scan entity: %w", err)
	}
	e.ContentStatus = storage.ContentStatus(contentStatus)
	e.CreatedAt, _ = time.Parse(time.RFC3339, createdAt)
	e.UpdatedAt, _ = time.Parse(time.RFC3339, updatedAt)
	return &e, nil
}

func scanEntityFromRows(rows *sql.Rows) (*storage.Entity, error) {
	var e storage.Entity
	var aliasesJSON, metadataJSON, createdAt, updatedAt string
	var contentStatus string

	err := rows.Scan(
		&e.Slug, &e.Title, &e.Description, &e.Namespace,
		&aliasesJSON, &metadataJSON,
		&contentStatus, &e.VersionHash, &e.RegistryURL,
		&createdAt, &updatedAt, &e.IdentityKey,
	)
	if err != nil {
		return nil, fmt.Errorf("scan entity row: %w", err)
	}

	if err := decodeJSONColumn(aliasesJSON, "aliases", &e.Aliases); err != nil {
		return nil, fmt.Errorf("scan entity row: %w", err)
	}
	if err := decodeJSONColumn(metadataJSON, "metadata", &e.Metadata); err != nil {
		return nil, fmt.Errorf("scan entity row: %w", err)
	}
	e.ContentStatus = storage.ContentStatus(contentStatus)
	e.CreatedAt, _ = time.Parse(time.RFC3339, createdAt)
	e.UpdatedAt, _ = time.Parse(time.RFC3339, updatedAt)
	return &e, nil
}

// GetByIdentityKey returns the entity the lateral identity key was set
// on, under the store's scope as Get.
func (s *EntityStore) GetByIdentityKey(ctx context.Context, key string) (*storage.Entity, error) {
	if s.noEntities() || key == "" {
		return nil, errEntityNotFound
	}
	clause, sargs := entityScope(s.scope)
	// #nosec G202 -- clause is fixed SQL over compiled predicates; values are bound.
	row := s.db.QueryRowContext(ctx, `SELECT
		slug, title, description, namespace, aliases, metadata,
		content_status, version_hash, registry_url,
		created_at, updated_at, COALESCE(identity_key, '')
	FROM entities WHERE identity_key = ?`+clause, append([]any{key}, sargs...)...)
	return scanEntity(row)
}

// CreateWithIdentityKey inserts entity with its lateral identity key in
// one statement; see storage.EntityStore.
func (s *EntityStore) CreateWithIdentityKey(ctx context.Context, entity *storage.Entity, key string) error {
	if key == "" {
		return fmt.Errorf("create entity with identity key: empty key")
	}
	if entity.ContentStatus == "" {
		entity.ContentStatus = storage.ContentStatusFull
	}
	aliases, _ := json.Marshal(entity.Aliases)
	metadata, _ := json.Marshal(entity.Metadata)
	_, err := s.db.ExecContext(ctx, `INSERT INTO entities (
		slug, title, description, namespace, aliases, metadata,
		content_status, version_hash, registry_url,
		created_at, updated_at, identity_key
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		entity.Slug, entity.Title, entity.Description, entity.Namespace,
		string(aliases), string(metadata),
		string(entity.ContentStatus), entity.VersionHash, entity.RegistryURL,
		entity.CreatedAt.Format(time.RFC3339), entity.UpdatedAt.Format(time.RFC3339), key,
	)
	if err != nil {
		if errors.Is(constraintErr(err), storage.ErrAlreadyExists) {
			return fmt.Errorf("entity %q or identity key %q: %w", entity.Slug, key, storage.ErrAlreadyExists)
		}
		return fmt.Errorf("create entity with identity key: %w", err)
	}
	return nil
}
