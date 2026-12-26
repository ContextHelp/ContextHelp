package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/lib/pq"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/rowscan"
)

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
	) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
	ON CONFLICT (slug) DO UPDATE SET
		title          = EXCLUDED.title,
		description    = EXCLUDED.description,
		namespace      = EXCLUDED.namespace,
		aliases        = EXCLUDED.aliases,
		metadata       = EXCLUDED.metadata,
		content_status = EXCLUDED.content_status,
		version_hash   = EXCLUDED.version_hash,
		registry_url   = EXCLUDED.registry_url,
		updated_at     = EXCLUDED.updated_at`,
		entity.Slug, entity.Title, entity.Description, entity.Namespace,
		aliases, metadata,
		string(entity.ContentStatus), entity.VersionHash, entity.RegistryURL,
		entity.CreatedAt.UTC(), entity.UpdatedAt.UTC(),
	)
	if err != nil {
		return fmt.Errorf("upsert entity: %w", err)
	}
	return nil
}

// UpsertThin stores an index-only stub. Does NOT overwrite a 'full' record.
func (s *EntityStore) UpsertThin(ctx context.Context, entity *storage.Entity) error {
	aliases, _ := json.Marshal(entity.Aliases)

	_, err := s.db.ExecContext(ctx, `INSERT INTO entities (
		slug, title, description, namespace, aliases, metadata,
		content_status, version_hash, registry_url,
		created_at, updated_at
	) VALUES ($1, $2, '', $3, $4, '{}',
		'thin', $5, $6, $7, $8)
	ON CONFLICT (slug) DO UPDATE SET
		title        = EXCLUDED.title,
		namespace    = EXCLUDED.namespace,
		aliases      = EXCLUDED.aliases,
		version_hash = EXCLUDED.version_hash,
		registry_url = EXCLUDED.registry_url,
		updated_at   = EXCLUDED.updated_at
	WHERE entities.content_status != 'full'`,
		entity.Slug, entity.Title, entity.Namespace,
		aliases,
		entity.VersionHash, entity.RegistryURL,
		entity.CreatedAt.UTC(), entity.UpdatedAt.UTC(),
	)
	if err != nil {
		return fmt.Errorf("upsert thin entity: %w", err)
	}
	return nil
}

// SetContentStatus updates a single entity's content_status column.
func (s *EntityStore) SetContentStatus(ctx context.Context, slug string, status storage.ContentStatus) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE entities SET content_status = $1, updated_at = $2 WHERE slug = $3`,
		string(status), time.Now().UTC(), slug,
	)
	if err != nil {
		return fmt.Errorf("set content status: %w", err)
	}
	return nil
}

// errEntityNotFound is the answer for a missing entity and for one the
// scope hides alike.
var errEntityNotFound = fmt.Errorf("entity %w", storage.ErrNotFound)

// noEntities reports whether the scope admits no entity at all.
func (s *EntityStore) noEntities() bool { return s.scope != nil && !s.scope.Entities }

func (s *EntityStore) Get(ctx context.Context, slug string) (*storage.Entity, error) {
	if s.noEntities() {
		return nil, errEntityNotFound
	}
	idx := 2
	clause, sargs := entityScope(s.scope, &idx)
	// #nosec G202 -- clause is fixed SQL over compiled predicates; values are bound.
	row := s.db.QueryRowContext(ctx, `SELECT
		slug, title, description, namespace, aliases, metadata,
		content_status, version_hash, registry_url,
		created_at, updated_at, COALESCE(identity_key, '')
	FROM entities WHERE slug = $1`+clause, append([]any{slug}, sargs...)...)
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
	argIdx := 1

	if filter.Namespace != "" {
		query += fmt.Sprintf(" AND namespace = $%d", argIdx)
		args = append(args, filter.Namespace)
		argIdx++
	}
	if len(filter.Namespaces) > 0 {
		query += fmt.Sprintf(" AND namespace = ANY($%d)", argIdx)
		args = append(args, pq.Array(filter.Namespaces))
		argIdx++
	}
	if filter.IdentityKey != "" {
		query += fmt.Sprintf(" AND identity_key = $%d", argIdx)
		args = append(args, filter.IdentityKey)
		argIdx++
	}
	if filter.ContentStatus != "" {
		query += fmt.Sprintf(" AND content_status = $%d", argIdx)
		args = append(args, string(filter.ContentStatus))
		argIdx++
	}
	if filter.Query != "" {
		// aliases may hold a JSON null (an entity stored without any);
		// jsonb_array_elements_text rejects a scalar, so read it as [].
		query += fmt.Sprintf(` AND (lower(slug) LIKE $%[1]d ESCAPE '\' OR lower(title) LIKE $%[1]d ESCAPE '\'
			OR EXISTS (SELECT 1 FROM jsonb_array_elements_text(
				CASE WHEN jsonb_typeof(aliases) = 'array' THEN aliases ELSE '[]'::jsonb END) AS a(v)
				WHERE lower(a.v) LIKE $%[1]d ESCAPE '\'))`, argIdx)
		args = append(args, storage.ContainsPattern(filter.Query))
		argIdx++
	}
	if clause, sargs := entityScope(s.scope, &argIdx); clause != "" {
		// #nosec G202 -- clause is fixed SQL over compiled predicates; values are bound.
		query += clause
		args = append(args, sargs...)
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

	return rowscan.All(rows, scanEntityRow)
}

// placeholderPredicate selects rows nothing was added to since a mention
// made them; the title is checked against the slug in Go.
const placeholderPredicate = `content_status = 'thin' AND COALESCE(description, '') = ''
	AND COALESCE(aliases::text, '') IN ('', 'null', '[]') AND COALESCE(metadata::text, '') IN ('', 'null', '{}')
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
// deletes: edge writers wait for it.
const sweepBatch = 500

// deleteUnnamed deletes the slugs that are still placeholders no edge
// names, in one transaction.
func (s *EntityStore) deleteUnnamed(ctx context.Context, slugs []string) (int, error) {
	titles, nodes := make([]string, len(slugs)), make([]string, len(slugs))
	for i, slug := range slugs {
		titles[i], nodes[i] = storage.MentionTitle(slug), storage.EntityMentionURI(slug)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()
	// Edge writers wait until this commits: one storing an edge after the
	// edges were read would name a row about to go.
	if _, err := tx.ExecContext(ctx, `LOCK TABLE edges IN SHARE ROW EXCLUSIVE MODE`); err != nil {
		return 0, fmt.Errorf("lock edges: %w", err)
	}
	// Each node counts whole and without its query and fragment: a slug
	// may hold a # or ? itself.
	// #nosec G202 -- placeholderPredicate is a constant; values are bound.
	res, err := tx.ExecContext(ctx, `WITH named AS MATERIALIZED (
			SELECT to_id AS id FROM edges WHERE to_type = 'entity'
			UNION SELECT from_id FROM edges WHERE from_type = 'entity'
			UNION SELECT split_part(split_part(to_id, '#', 1), '?', 1) FROM edges WHERE to_type = 'entity'
			UNION SELECT split_part(split_part(from_id, '#', 1), '?', 1) FROM edges WHERE from_type = 'entity'
		)
		DELETE FROM entities USING unnest($1::text[], $2::text[], $3::text[]) AS c(c_slug, c_title, c_node)
		WHERE slug = c_slug AND title = c_title AND `+placeholderPredicate+`
		AND c_slug NOT IN (SELECT id FROM named) AND c_node NOT IN (SELECT id FROM named)`,
		pq.Array(slugs), pq.Array(titles), pq.Array(nodes))
	if err != nil {
		return 0, fmt.Errorf("delete: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("delete: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit: %w", err)
	}
	return int(n), nil
}

// Namespaces returns each distinct namespace of the stored entities
// once, ascending in byte order, as on every driver. A scoped store
// lists the namespaces of the entities its scope shows only, as List
// does.
func (s *EntityStore) Namespaces(ctx context.Context) ([]string, error) {
	if s.noEntities() {
		return []string{}, nil
	}
	idx := 1
	clause, sargs := entityScope(s.scope, &idx)
	// #nosec G202 -- clause is fixed SQL over compiled predicates; values are bound.
	rows, err := s.db.QueryContext(ctx, `SELECT namespace FROM entities WHERE 1=1`+clause+
		` GROUP BY namespace ORDER BY namespace COLLATE "C"`, sargs...)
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
	idx := 2
	clause, sargs := entityScope(s.scope, &idx)
	// Try exact slug match first.
	// #nosec G202 -- clause is fixed SQL over compiled predicates; values are bound.
	row := s.db.QueryRowContext(ctx, `SELECT
		slug, title, description, namespace, aliases, metadata,
		content_status, version_hash, registry_url,
		created_at, updated_at, COALESCE(identity_key, '')
	FROM entities WHERE slug = $1`+clause, append([]any{mention}, sargs...)...)
	entity, err := scanEntity(row)
	if err == nil {
		return entity, nil
	}

	// Try alias match using JSONB containment. The probe is JSON-encoded:
	// Go's %q quoting is not JSON for every mention.
	probe, err := json.Marshal([]string{mention})
	if err != nil {
		return nil, fmt.Errorf("resolve entity: %w", err)
	}
	// #nosec G202 -- clause is fixed SQL over compiled predicates; values are bound.
	row = s.db.QueryRowContext(ctx, `SELECT
		slug, title, description, namespace, aliases, metadata,
		content_status, version_hash, registry_url,
		created_at, updated_at, COALESCE(identity_key, '')
	FROM entities WHERE aliases @> $1::jsonb`+clause, append([]any{string(probe)}, sargs...)...)
	return scanEntity(row)
}

func scanEntity(row *sql.Row) (*storage.Entity, error) {
	var e storage.Entity
	var aliasesJSON, metadataJSON []byte
	var contentStatus string

	err := row.Scan(
		&e.Slug, &e.Title, &e.Description, &e.Namespace,
		&aliasesJSON, &metadataJSON,
		&contentStatus, &e.VersionHash, &e.RegistryURL,
		&e.CreatedAt, &e.UpdatedAt, &e.IdentityKey,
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
	return &e, nil
}

func scanEntityRow(rows *sql.Rows) (*storage.Entity, error) {
	var e storage.Entity
	var aliasesJSON, metadataJSON []byte
	var contentStatus string

	err := rows.Scan(
		&e.Slug, &e.Title, &e.Description, &e.Namespace,
		&aliasesJSON, &metadataJSON,
		&contentStatus, &e.VersionHash, &e.RegistryURL,
		&e.CreatedAt, &e.UpdatedAt, &e.IdentityKey,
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
	return &e, nil
}

// GetByIdentityKey returns the entity the lateral identity key was set
// on, under the store's scope as Get.
func (s *EntityStore) GetByIdentityKey(ctx context.Context, key string) (*storage.Entity, error) {
	if s.noEntities() || key == "" {
		return nil, errEntityNotFound
	}
	idx := 2
	clause, sargs := entityScope(s.scope, &idx)
	// #nosec G202 -- clause is fixed SQL over compiled predicates; values are bound.
	row := s.db.QueryRowContext(ctx, `SELECT
		slug, title, description, namespace, aliases, metadata,
		content_status, version_hash, registry_url,
		created_at, updated_at, COALESCE(identity_key, '')
	FROM entities WHERE identity_key = $1`+clause, append([]any{key}, sargs...)...)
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
	) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
		entity.Slug, entity.Title, entity.Description, entity.Namespace,
		string(aliases), string(metadata),
		string(entity.ContentStatus), entity.VersionHash, entity.RegistryURL,
		entity.CreatedAt.UTC(), entity.UpdatedAt.UTC(), key,
	)
	if err != nil {
		var pqErr *pq.Error
		if errors.As(err, &pqErr) && pqErr.Code == "23505" {
			return fmt.Errorf("entity %q or identity key %q: %w", entity.Slug, key, storage.ErrAlreadyExists)
		}
		return fmt.Errorf("create entity with identity key: %w", err)
	}
	return nil
}
