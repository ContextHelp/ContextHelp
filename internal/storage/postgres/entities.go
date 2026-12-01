package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/lib/pq"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/rowscan"
)

// entityColumns is the column list every entity read selects, in the
// order scanEntity and scanEntityRow read it.
const entityColumns = `slug, title, description, namespace, aliases, metadata,
		content_status, version_hash, registry_url,
		created_at, updated_at, merged_into, merge_method`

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
	return labelEntityRecord(ctx, s.db, entity.Slug, entity.Title, entity.Aliases)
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
	return labelEntityRecord(ctx, s.db, entity.Slug, entity.Title, entity.Aliases)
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
		created_at, updated_at, merged_into, merge_method
	FROM entities WHERE slug = $1`+clause, append([]any{slug}, sargs...)...)
	e, err := scanEntity(row)
	if err == nil {
		s.hideAliases(ctx, e)
	}
	return e, err
}

func (s *EntityStore) List(ctx context.Context, filter storage.EntityFilter) ([]*storage.Entity, error) {
	if s.noEntities() {
		return []*storage.Entity{}, nil
	}
	query := `SELECT slug, title, description, namespace, aliases, metadata,
		content_status, version_hash, registry_url,
		created_at, updated_at, merged_into, merge_method FROM entities WHERE 1=1`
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
	if filter.CanonicalOnly {
		query += " AND merged_into = ''"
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

	out, err := rowscan.All(rows, scanEntityRow)
	if err != nil {
		return nil, err
	}
	for _, e := range out {
		s.hideAliases(ctx, e)
	}
	return out, nil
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
	row := s.db.QueryRowContext(ctx, `SELECT `+entityColumns+`
	FROM entities WHERE slug = $1`+clause, append([]any{mention}, sargs...)...)
	entity, err := scanEntity(row)
	if err == nil {
		return s.canonical(ctx, s.shown(ctx, entity)), nil
	}

	// Try alias match using JSONB containment. The probe is JSON-encoded:
	// Go's %q quoting is not JSON for every mention.
	probe, err := json.Marshal([]string{mention})
	if err != nil {
		return nil, fmt.Errorf("resolve entity: %w", err)
	}
	// #nosec G202 -- clause is fixed SQL over compiled predicates; values are bound.
	row = s.db.QueryRowContext(ctx, `SELECT `+entityColumns+`
	FROM entities WHERE aliases @> $1::jsonb`+clause+` ORDER BY merged_into <> '', slug LIMIT 1`, append([]any{string(probe)}, sargs...)...)
	if entity, err = scanEntity(row); err == nil && s.aliasShown(ctx, entity, mention) {
		return s.canonical(ctx, entity), nil
	}

	// Last, the match key of a label, in any language (ADR-087 section 2).
	e, lerr := s.resolveLabel(ctx, mention)
	if lerr != nil {
		return nil, lerr
	}
	return s.canonical(ctx, e), nil
}

// aliasShown applies the scope to an entity matched by an alias: the
// alias must survive hideAliases, so a name only a hidden label carries
// resolves nothing.
func (s *EntityStore) aliasShown(ctx context.Context, e *storage.Entity, alias string) bool {
	s.hideAliases(ctx, e)
	return s.scope == nil || slices.Contains(e.Aliases, alias)
}

// shown applies the scope to an entity read: aliases only hidden
// labels carry are dropped.
func (s *EntityStore) shown(ctx context.Context, e *storage.Entity) *storage.Entity {
	s.hideAliases(ctx, e)
	return e
}

func scanEntity(row *sql.Row) (*storage.Entity, error) {
	var e storage.Entity
	var aliasesJSON, metadataJSON []byte
	var contentStatus string

	err := row.Scan(
		&e.Slug, &e.Title, &e.Description, &e.Namespace,
		&aliasesJSON, &metadataJSON,
		&contentStatus, &e.VersionHash, &e.RegistryURL,
		&e.CreatedAt, &e.UpdatedAt, &e.MergedInto, &e.MergeMethod,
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
		&e.CreatedAt, &e.UpdatedAt, &e.MergedInto, &e.MergeMethod,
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
