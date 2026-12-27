package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/mentions"
	"github.com/ideacrafterslabs/ctxt/internal/pii"
	"github.com/ideacrafterslabs/ctxt/internal/projection"
	"github.com/ideacrafterslabs/ctxt/internal/search/ftsq"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/indexsig"
	"github.com/ideacrafterslabs/ctxt/internal/storage/rowscan"
	"github.com/ideacrafterslabs/ctxt/internal/tagfilter"
	"github.com/ideacrafterslabs/ctxt/internal/taglabel"
	uri "hop.top/cite/scheme"
)

// errObjectNotFound is returned by scanObjectRow when no row matches.
// Wraps storage.ErrNotFound so callers outside this driver can
// recognise a missing row without matching on message text.
var errObjectNotFound = fmt.Errorf("object %w", storage.ErrNotFound)

func (s *ObjectStore) Create(ctx context.Context, obj *storage.KnowledgeObject) error {
	f, err := marshalObjectFields(obj)
	if err != nil {
		return fmt.Errorf("create object: %w", err)
	}
	graphJSON, err := marshalGraph(obj.Graph)
	if err != nil {
		return fmt.Errorf("create object graph: %w", err)
	}
	if obj.Status == "" {
		obj.Status = storage.ObjectStatusActive
	}

	// An empty TextContent defaults to the body the embedding step used
	// (projection.BodyText), so stored text, the FTS projection and the
	// embedded text agree, as on SQLite.
	obj.TextContent = projection.BodyText(obj)

	// Derive FTS bodies from projection — single source of truth for
	// indexed text: the raw body and its masked shadow (ADR-080 §7). The
	// generated tsvector columns track both, so no manual index
	// maintenance is needed beyond writing the bodies.
	index := projection.ProjectIndex(obj)
	w, err := s.enc.prepareObjectWrite(ctx, obj, &f, graphJSON, index.FTSBody, index.MaskedFTSBody)
	if err != nil {
		return fmt.Errorf("create object: %w", err)
	}
	obj.FTSIndexed = w.ftsIndexed

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("create object: begin tx: %w", err)
	}
	defer tx.Rollback()

	if obj.SourceKey != "" {
		var tombCount int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM erasure_tombstones WHERE source_key = $1`, obj.SourceKey).Scan(&tombCount); err != nil {
			return fmt.Errorf("create object: check tombstone: %w", err)
		}
		if tombCount > 0 {
			return fmt.Errorf("create object %s: %w", obj.SourceKey, storage.ErrSourceErased)
		}
	}

	_, err = tx.ExecContext(ctx, `INSERT INTO objects (
		id, type, subtype, raw_content, content_type, text_content,
		metadata, summaries, sections, tags, mentions,
		decisions, tasks, pipeline, source,
		registry_influences, content_hash, reinforcement_count, last_reinforced_at,
		created_at, updated_at, fts_indexed, status, inbox_note,
		remind_at, reminded_at, graph_json, source_key, projected_fts_body,
		projection_version, profile_id, classes, projected_fts_body_masked, session_id, expires_at, expiry_scope, encrypted, encrypt_scope, derivation_sig, tag_keys, stance, highlight_color, blob_keys, `+maskedPIIColumnList+`
	) VALUES (
		$1, $2, $3, $4, $5, $6,
		$7, $8, $9, $10, $11,
		$12, $13, $14, $15,
		$16, $17, $18, $19,
		$20, $21, $22, $23, $24,
		$25, $26, $27, $28, $29,
		$30, $31, $32, $33, $34, $35, $36, $37, $38, $39, $40, $41, $42, $43`+objectInsertMaskedPIIPlaceholders+`
	)`,
		append([]any{obj.ID, obj.Type, obj.Subtype, w.rawContent, obj.ContentType, w.textContent,
			w.metadata, w.summaries, f.sections, f.tags, f.mentions,
			f.decisions, f.tasks, obj.Pipeline, obj.Source,
			f.influences, obj.ContentHash, obj.ReinforcementCount, f.lastReinforcedAt,
			obj.CreatedAt.UTC(), obj.UpdatedAt.UTC(), w.ftsIndexed, obj.Status, obj.InboxNote,
			f.remindAt, f.remindedAt, w.graphJSON, obj.SourceKey, w.ftsBody,
			indexsig.ProjectionVersion, obj.ProfileID, f.classes, w.maskedFTS, nullSessionID(obj.SessionID), f.expiresAt, obj.ExpiryScope, obj.Encrypted, obj.EncryptScope, obj.DerivationSig, f.tagKeys, stanceArg(obj.Stance), highlightColorArg(obj.HighlightColor),
			storage.BlobKeysColumn(storage.ServerBlobKeys(obj, nil)),
		}, w.maskedPII(index)...)...,
	)
	if err != nil {
		if errors.Is(constraintErr(err), storage.ErrAlreadyExists) {
			return fmt.Errorf("create object: %w: %w", storage.ErrAlreadyExists, err)
		}
		return fmt.Errorf("create object: %w", err)
	}
	if err := upsertObjectNodesTx(ctx, tx, obj.ID, obj.Graph); err != nil {
		return fmt.Errorf("create object nodes: %w", err)
	}
	if err := appendOutboxTx(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("create object: commit: %w", err)
	}
	return nil
}

// andScope is " AND (<scope>)" numbered from *idx for a scoped store,
// empty otherwise: a hidden row answers exactly as a missing one.
func (s *ObjectStore) andScope(idx *int) (string, []any) {
	term, args := scopeTerm(s.scope, idx)
	if term == "" {
		return "", nil
	}
	return " AND " + term, args
}

// Get, GetByContentHash, GetBySourceKey and List read on the
// transaction ctx carries (conn): a caller holding a lock in one, such
// as PageNoteStore.Locked, reads under it on the same connection and
// never waits for a second one from the pool.
func (s *ObjectStore) Get(ctx context.Context, id string) (*storage.KnowledgeObject, error) {
	idx := 2
	clause, sargs := s.andScope(&idx)
	// #nosec G202 -- clause is compiled SQL whose values are bound in sargs.
	row := conn(ctx, s.db).QueryRowContext(ctx, objectSelectCols+` FROM objects WHERE id = $1`+clause, append([]any{id}, sargs...)...)
	return s.scanRow(ctx, row)
}

// GetByContentHash returns the object of profileID with content hash
// hash: dedup stays inside a profile (ADR-080 §4).
func (s *ObjectStore) GetByContentHash(ctx context.Context, hash, profileID string) (*storage.KnowledgeObject, error) {
	if hash == "" {
		return nil, nil
	}
	idx := 3
	clause, sargs := s.andScope(&idx)
	// #nosec G202 -- clause is compiled SQL whose values are bound in sargs.
	row := conn(ctx, s.db).QueryRowContext(ctx, objectSelectCols+` FROM objects WHERE content_hash = $1 AND profile_id = $2`+clause+` LIMIT 1`,
		append([]any{hash, profileID}, sargs...)...)
	obj, err := s.scanRow(ctx, row)
	if errors.Is(err, errObjectNotFound) {
		return nil, nil
	}
	return obj, err
}

func (s *ObjectStore) GetBySourceKey(ctx context.Context, key, profileID string) (*storage.KnowledgeObject, error) {
	if key == "" {
		return nil, nil
	}
	idx := 3
	clause, sargs := s.andScope(&idx)
	// #nosec G202 -- clause is compiled SQL whose values are bound in sargs.
	row := conn(ctx, s.db).QueryRowContext(ctx, objectSelectCols+` FROM objects WHERE source_key = $1 AND profile_id = $2`+clause+` LIMIT 1`, append([]any{key, profileID}, sargs...)...)
	obj, err := s.scanRow(ctx, row)
	if errors.Is(err, errObjectNotFound) {
		return nil, nil
	}
	return obj, err
}

func (s *ObjectStore) List(ctx context.Context, filter storage.ObjectFilter) ([]*storage.KnowledgeObject, int, error) {
	conditions, args, idx := objectListConditionsPG(filter, 1, s.scope)

	where := ""
	if len(conditions) > 0 {
		where = "WHERE " + strings.Join(conditions, " AND ")
	}

	var total int
	countArgs := make([]any, len(args))
	copy(countArgs, args)
	q := conn(ctx, s.db)
	if err := q.QueryRowContext(ctx, "SELECT COUNT(*) FROM objects "+where, countArgs...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count objects: %w", err)
	}

	// ListOrder resolves Sort/Dir through a closed allowlist of literals;
	// the tags-matched count tier, whenever f.Ranks(), leads with bound labels.
	order, orderArgs := listOrderPG(filter, &idx)
	args = append(args, orderArgs...)

	// #nosec G202 -- order is one of ListOrder's allowlisted literals, not
	// caller-controlled text; `where` holds only $N placeholders.
	query := objectSelectCols + ` FROM objects ` + where + ` ORDER BY ` + order
	if filter.Limit > 0 {
		// #nosec G202 -- appends a generated "$N" placeholder; value in args.
		query += fmt.Sprintf(" LIMIT $%d", idx)
		args = append(args, filter.Limit)
		idx++
	}
	if filter.Offset > 0 {
		// #nosec G202 -- appends a generated "$N" placeholder; value in args.
		query += fmt.Sprintf(" OFFSET $%d", idx)
		args = append(args, filter.Offset)
	}

	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("list objects: %w", err)
	}
	defer rows.Close()

	objects, err := rowscan.All(rows, func(r *sql.Rows) (*storage.KnowledgeObject, error) { return s.scanRows(ctx, r) })
	if err != nil {
		return nil, 0, err
	}
	return objects, total, nil
}

// objectListConditionsPG turns filter into List's WHERE predicates and their
// bound arguments, numbering placeholders from $start, and returns the next
// free $N placeholder index. A scope's predicate goes last, so the count
// and the page of a restricted viewer are computed inside the scoped
// query.
func objectListConditionsPG(filter storage.ObjectFilter, start int, scope *storage.Scope) ([]string, []any, int) {
	var conditions []string
	var args []any
	idx := start

	if st, ok := filter.StatusScope(); ok {
		conditions = append(conditions, fmt.Sprintf("status = $%d", idx))
		args = append(args, st)
		idx++
	}
	if filter.Type != "" {
		conditions = append(conditions, fmt.Sprintf("type = $%d", idx))
		args = append(args, filter.Type)
		idx++
	}
	if filter.Subtype != "" {
		conditions = append(conditions, fmt.Sprintf("subtype = $%d", idx))
		args = append(args, filter.Subtype)
		idx++
	}
	if filter.Pipeline != "" {
		conditions = append(conditions, fmt.Sprintf("pipeline = $%d", idx))
		args = append(args, filter.Pipeline)
		idx++
	}
	tc, ta := tagConditionsPG(filter.Tags, &idx)
	conditions = append(conditions, tc...)
	args = append(args, ta...)
	if filter.Mention != "" {
		// mentions column stores a JSONB array of canonical ctxt:// URI strings.
		// Parse input to canonical URI to accept either @ns.slug or ctxt:// form.
		if u, ok := mentions.Parse(filter.Mention); ok {
			conditions = append(conditions, fmt.Sprintf(
				`EXISTS (SELECT 1 FROM jsonb_array_elements_text(mentions) AS m WHERE m = $%d)`, idx))
			args = append(args, u.String())
			idx++
		} else {
			conditions = append(conditions, "1 = 0")
		}
	}
	if filter.ProfileID != "" {
		conditions = append(conditions, fmt.Sprintf("profile_id = $%d", idx))
		args = append(args, filter.ProfileID)
		idx++
	}
	if filter.SourceKey != "" {
		conditions = append(conditions, fmt.Sprintf("source_key = $%d", idx))
		args = append(args, filter.SourceKey)
		idx++
	}
	if filter.Source != "" {
		conditions = append(conditions, fmt.Sprintf("source = $%d", idx))
		args = append(args, filter.Source)
		idx++
	}
	if filter.PageSource != "" {
		conditions = append(conditions, fmt.Sprintf(
			"(source = $%d OR source_key = $%d OR starts_with(source_key, $%d))", idx, idx, idx+1))
		args = append(args, filter.PageSource, filter.PageSource+storage.SelectionKeyMark)
		idx += 2
	}
	if len(filter.IDs) > 0 {
		holders := make([]string, len(filter.IDs))
		for i, id := range filter.IDs {
			holders[i] = fmt.Sprintf("$%d", idx)
			args = append(args, id)
			idx++
		}
		conditions = append(conditions, "id IN ("+strings.Join(holders, ",")+")")
	}
	if filter.SessionID != "" {
		conditions = append(conditions, fmt.Sprintf("session_id = $%d", idx))
		args = append(args, filter.SessionID)
		idx++
	}
	if filter.HasAnchor {
		conditions = append(conditions, "metadata->'anchor' IS NOT NULL")
	}
	if filter.SourceMatch != "" {
		conditions = append(conditions, fmt.Sprintf(
			"(starts_with(source, $%d) OR starts_with(source_key, $%d) OR metadata->>'source_type' = $%d)", idx, idx, idx))
		args = append(args, filter.SourceMatch)
		idx++
	}
	cc, ca := createdConditionsPG(filter, &idx)
	conditions = append(conditions, cc...)
	args = append(args, ca...)

	if filter.ChangedAfter != nil {
		conditions = append(conditions, fmt.Sprintf("change_seq > $%d", idx))
		args = append(args, *filter.ChangedAfter)
		idx++
	}
	if k := filter.AfterKey; k != nil {
		conditions = append(conditions, fmt.Sprintf("(created_at > $%d OR (created_at = $%d AND id > $%d))", idx, idx, idx+1))
		args = append(args, k.CreatedAt.UTC(), k.ID)
		idx += 2
	}

	// Metadata facet filters (US-0407).
	mc, ma := metadataFacetConditionsPG(filter, &idx)
	conditions = append(conditions, mc...)
	args = append(args, ma...)

	if term, sargs := scopeTerm(scope, &idx); term != "" {
		conditions = append(conditions, term)
		args = append(args, sargs...)
	}
	return conditions, args, idx
}

func (s *ObjectStore) Update(ctx context.Context, obj *storage.KnowledgeObject) error {
	return s.update(ctx, obj, nil)
}

// UpdateUnchanged implements storage.ObjectStore: Update, refused with
// storage.ErrObjectChanged once the row's change_seq is not changeSeq.
func (s *ObjectStore) UpdateUnchanged(ctx context.Context, obj *storage.KnowledgeObject, changeSeq int64) error {
	return s.update(ctx, obj, &changeSeq)
}

// update writes obj over its row; with changeSeq, only while the row's
// change_seq is still *changeSeq. The check locks the row (FOR UPDATE)
// in the writing transaction, so no write lands between it and the
// UPDATE.
func (s *ObjectStore) update(ctx context.Context, obj *storage.KnowledgeObject, changeSeq *int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("update object: begin tx: %w", err)
	}
	defer tx.Rollback()

	if err := assertNotHeldTx(ctx, tx, obj.ID); err != nil {
		return err
	}
	if changeSeq != nil {
		var seq int64
		err := tx.QueryRowContext(ctx, `SELECT change_seq FROM objects WHERE id = $1 FOR UPDATE`, obj.ID).Scan(&seq)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("update object %s: %w", obj.ID, storage.ErrNotFound)
		}
		if err != nil {
			return fmt.Errorf("update object %s: read change_seq: %w", obj.ID, err)
		}
		if seq != *changeSeq {
			return fmt.Errorf("update object %s: %w", obj.ID, storage.ErrObjectChanged)
		}
	}
	if err := s.updateTx(ctx, tx, obj); err != nil {
		return err
	}
	if err := appendOutboxTx(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("update object: commit: %w", err)
	}
	return nil
}

// updateTx writes obj over its row and its graph nodes through tx; the
// caller holds the transaction and has checked the hold.
func (s *ObjectStore) updateTx(ctx context.Context, tx *sql.Tx, obj *storage.KnowledgeObject) error {
	f, err := marshalObjectFields(obj)
	if err != nil {
		return fmt.Errorf("update object: %w", err)
	}
	// The stored mark is read, under a row lock, in the transaction that
	// writes the graph.
	graph, err := s.graphWithStoredMark(ctx, tx, obj)
	if err != nil {
		return fmt.Errorf("update object graph: %w", err)
	}
	graphJSON, err := marshalGraph(graph)
	if err != nil {
		return fmt.Errorf("update object graph: %w", err)
	}

	// Derive FTS bodies from projection — single source of truth for
	// indexed text; the generated tsvector columns track the rewritten
	// raw and masked bodies.
	index := projection.ProjectIndex(obj)
	w, err := s.enc.prepareObjectWrite(ctx, obj, &f, graphJSON, index.FTSBody, index.MaskedFTSBody)
	if err != nil {
		return fmt.Errorf("update object: %w", err)
	}
	obj.FTSIndexed = w.ftsIndexed

	// The row keeps the keys it records and still names, plus those the
	// server stored for this write.
	stored, err := s.storedBlobKeys(ctx, tx, obj.ID)
	if err != nil {
		return fmt.Errorf("update object: %w", err)
	}

	result, err := tx.ExecContext(ctx, `UPDATE objects SET
		type=$1, subtype=$2, raw_content=$3, content_type=$4, text_content=$5,
		metadata=$6, summaries=$7, sections=$8, tags=$9, mentions=$10,
		decisions=$11, tasks=$12, pipeline=$13, source=$14,
		registry_influences=$15, content_hash=$16,
		reinforcement_count=$17, last_reinforced_at=$18,
		updated_at=$19, fts_indexed=$20, status=$21, inbox_note=$22,
		remind_at=$23, reminded_at=$24, graph_json=$25, projected_fts_body=$26,
		projection_version=$27, profile_id=$28, classes=$29, projected_fts_body_masked=$30, session_id=$31, expires_at=$32, expiry_scope=$33, encrypted=$34, encrypt_scope=$35, tag_keys=$37, blob_keys=$38, `+objectUpdateMaskedPIISets+`
	WHERE id=$36`,
		append([]any{obj.Type, obj.Subtype, w.rawContent, obj.ContentType, w.textContent,
			w.metadata, w.summaries, f.sections, f.tags, f.mentions,
			f.decisions, f.tasks, obj.Pipeline, obj.Source,
			f.influences, obj.ContentHash,
			obj.ReinforcementCount, f.lastReinforcedAt,
			obj.UpdatedAt.UTC(), w.ftsIndexed, obj.Status, obj.InboxNote,
			f.remindAt, f.remindedAt, w.graphJSON, w.ftsBody,
			indexsig.ProjectionVersion, obj.ProfileID, f.classes, w.maskedFTS, nullSessionID(obj.SessionID), f.expiresAt, obj.ExpiryScope, obj.Encrypted, obj.EncryptScope, obj.ID, f.tagKeys,
			storage.BlobKeysColumn(storage.ServerBlobKeys(obj, stored)),
		}, w.maskedPII(index)...)...,
	)
	if err != nil {
		return fmt.Errorf("update object: %w", err)
	}
	n, _ := result.RowsAffected()
	if n == 0 {
		return fmt.Errorf("update object %s: %w", obj.ID, storage.ErrNotFound)
	}
	if err := upsertObjectNodesTx(ctx, tx, obj.ID, obj.Graph); err != nil {
		return fmt.Errorf("update object nodes: %w", err)
	}
	return nil
}

// TransitionStatus implements storage.ObjectStore. The FTS tsvector
// derives from projected_fts_body, which a status change leaves alone.
func (s *ObjectStore) TransitionStatus(ctx context.Context, id, from, to string, at time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("transition object %s to %s: begin tx: %w", id, to, err)
	}
	defer tx.Rollback()
	if err := assertNotHeldTx(ctx, tx, id); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx,
		`UPDATE objects SET status=$1, updated_at=$2 WHERE id=$3 AND status=$4`,
		to, at.UTC(), id, from)
	if err != nil {
		return fmt.Errorf("transition object %s to %s: %w", id, to, err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("transition object %s to %s: %w", id, to, err)
	}
	if n == 0 {
		return fmt.Errorf("object %s with status %s: %w", id, from, storage.ErrNotFound)
	}
	return tx.Commit()
}

func (s *ObjectStore) Delete(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("delete object: begin tx: %w", err)
	}
	defer tx.Rollback()
	if err := assertNotHeldTx(ctx, tx, id); err != nil {
		return err
	}
	if err := purgeObjectSecondaryTx(ctx, tx, id); err != nil {
		return fmt.Errorf("delete object secondary data: %w", err)
	}
	result, err := tx.ExecContext(ctx, "DELETE FROM objects WHERE id = $1", id)
	if err != nil {
		return fmt.Errorf("delete object: %w", err)
	}
	n, _ := result.RowsAffected()
	if n == 0 {
		return fmt.Errorf("delete object %s: %w", id, storage.ErrNotFound)
	}
	if err := appendOutboxTx(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("delete object: commit: %w", err)
	}
	return nil
}

func purgeObjectSecondaryTx(ctx context.Context, tx *sql.Tx, id string) error {
	stmts := []struct {
		query string
		args  []any
	}{
		{"DELETE FROM embeddings WHERE object_id = $1", []any{id}},
		{"DELETE FROM object_proximity WHERE object_a = $1 OR object_b = $2", []any{id, id}},
		{"DELETE FROM watch_file_records WHERE object_id = $1", []any{id}},
		{"DELETE FROM feed_items WHERE object_id = $1", []any{id}},
		{"DELETE FROM aliases WHERE object_id = $1", []any{id}},
		{"DELETE FROM jobs WHERE result_id = $1 AND status IN ('pending', 'queued')", []any{id}},
		{"UPDATE jobs SET payload = '', user_data = '', user_note = '', user_hints = '', user_mentions = '', user_ambient = '', user_stance = '', user_anchor = '', user_elements = '', dedup_key = NULL, resubmit_key = NULL, amendment = '' WHERE result_id = $1", []any{id}},
	}
	for _, st := range stmts {
		if _, err := tx.ExecContext(ctx, st.query, st.args...); err != nil {
			return err
		}
	}
	return nil
}

func (s *ObjectStore) Reinforce(ctx context.Context, hash string, mergeData *storage.KnowledgeObject) (string, error) {
	if hash == "" {
		return "", fmt.Errorf("reinforce: empty content hash")
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("reinforce: begin tx: %w", err)
	}
	defer tx.Rollback()

	// Dedup stays inside a profile (ADR-080 §4): only the row of
	// mergeData's profile is reinforced; the same content under another
	// profile is another object, and no row here is sql.ErrNoRows.
	var obj storage.KnowledgeObject
	var tagsJSON, mentionsJSON []byte
	err = tx.QueryRowContext(ctx, `SELECT id, tags, mentions FROM objects WHERE content_hash = $1 AND profile_id = $2`, hash, mergeData.ProfileID).
		Scan(&obj.ID, &tagsJSON, &mentionsJSON)
	if err != nil {
		return "", fmt.Errorf("reinforce: lookup: %w", err)
	}
	if err := assertNotHeldTx(ctx, tx, obj.ID); err != nil {
		return "", err
	}

	// Decode failures must not be swallowed here: the merged result is
	// written straight back below, so treating corrupt stored tags or
	// mentions as empty would silently overwrite them.
	if err := decodeJSONColumn(tagsJSON, "tags", &obj.Tags); err != nil {
		return "", fmt.Errorf("reinforce: %w", err)
	}
	var mentionStrs []string
	if err := decodeJSONColumn(mentionsJSON, "mentions", &mentionStrs); err != nil {
		return "", fmt.Errorf("reinforce: %w", err)
	}
	obj.Mentions = mentions.ParseSlice(mentionStrs)

	now := time.Now().UTC()
	merged := storage.MergeTags(obj.Tags, mergeData.Tags)
	mergedTagsJSON, _ := json.Marshal(merged)
	mergedMentionStrs := mergeStrings(mentionsToStrings(obj.Mentions), mentionsToStrings(mergeData.Mentions))
	mergedMentionsJSON, _ := json.Marshal(mergedMentionStrs)

	// The content is never replaced: a duplicate is found by the folded
	// content hash, so its bytes may differ from the row's, and the row
	// keeps its first bytes. Content changes go through an update.
	//
	// fts_indexed is not cleared here: the rows are re-indexed below,
	// which sets it when the new body is non-empty. Clearing it
	// misreported reinforced (deduplicated) objects as unindexed.
	_, err = tx.ExecContext(ctx, `UPDATE objects SET
			reinforcement_count = reinforcement_count + 1,
			last_reinforced_at = $1,
			tags = $2,
			tag_keys = $7,
			mentions = $3,
			updated_at = $4
		WHERE content_hash = $5 AND profile_id = $6`,
		now, mergedTagsJSON, mergedMentionsJSON, now, hash, mergeData.ProfileID, storage.TagKeysJSON(merged),
	)
	if err != nil {
		return "", fmt.Errorf("reinforce: update: %w", err)
	}
	// The text, tags and mentions just written feed the FTS body:
	// re-index the row as Update does, or search keeps matching what it
	// held before.
	if err := reindexByHashTx(ctx, tx, hash, mergeData.ProfileID); err != nil {
		return "", fmt.Errorf("reinforce: reindex: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("reinforce: commit: %w", err)
	}
	return obj.ID, nil
}

// reindexByHashTx re-derives the FTS body of every object of profileID
// with content hash from its stored fields (projection.ProjectIndex)
// and stamps the current projection version: what Update stores, for
// rows a narrower write (Reinforce) changed. The generated tsvector
// follows the body.
func reindexByHashTx(ctx context.Context, tx *sql.Tx, hash, profileID string) error {
	var objs []*storage.KnowledgeObject
	err := scanTxRows(ctx, tx, func(rows *sql.Rows) error {
		for rows.Next() {
			obj, err := scanObjectRows(rows)
			if err != nil {
				return err
			}
			objs = append(objs, obj)
		}
		return nil
	}, objectSelectCols+` FROM objects WHERE content_hash = $1 AND profile_id = $2`, hash, profileID)
	if err != nil {
		return fmt.Errorf("load: %w", err)
	}
	for _, obj := range objs {
		body := projection.ProjectIndex(obj).FTSBody
		if _, err := tx.ExecContext(ctx, `UPDATE objects
			SET projected_fts_body = $1,
			    fts_indexed = CASE WHEN $1 <> '' THEN TRUE ELSE fts_indexed END,
			    projection_version = $2
			WHERE id = $3`, body, indexsig.ProjectionVersion, obj.ID); err != nil {
			return fmt.Errorf("write body %s: %w", obj.ID, err)
		}
	}
	return nil
}

func (s *ObjectStore) ListBySQL(ctx context.Context, where string, args []any, filter storage.ObjectFilter) ([]*storage.KnowledgeObject, int, error) {
	q := listBySQLQueries(where, args, filter, s.scope)

	var total int
	if err := s.db.QueryRowContext(ctx, q.count, q.args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count by sql: %w", err)
	}

	rows, err := s.db.QueryContext(ctx, q.page, q.pageArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("list by sql: %w", err)
	}
	defer rows.Close()

	objects, err := rowscan.All(rows, func(r *sql.Rows) (*storage.KnowledgeObject, error) { return s.scanRows(ctx, r) })
	if err != nil {
		return nil, 0, err
	}
	return objects, total, nil
}

// listBySQL is the SQL ListBySQL runs: the count over every matching
// row and the page of them, each with its arguments.
type listBySQL struct {
	count    string
	args     []any
	page     string
	pageArgs []any
}

// listBySQLQueries builds ListBySQL's queries for where (a Postgres
// predicate whose $N placeholders bind args, numbered from 1), filter
// and scope. List's predicates (status scope first, the viewer's scope
// last) are numbered after the caller's placeholders, so where runs
// exactly as compiled; LIMIT and OFFSET bind after them on the page.
func listBySQLQueries(where string, args []any, filter storage.ObjectFilter, scope *storage.Scope) listBySQL {
	conditions, condArgs, idx := objectListConditionsPG(filter, len(args)+1, scope)
	if where != "" {
		conditions = append([]string{"(" + where + ")"}, conditions...)
	}
	args = append(append([]any(nil), args...), condArgs...)
	clause := ""
	if len(conditions) > 0 {
		clause = " WHERE " + strings.Join(conditions, " AND ")
	}

	// where is a compiled RSQL predicate (internal/search): literals are
	// already bound as $N placeholders in args, only operators and column
	// names reach the SQL text. clause adds objectListConditionsPG's fixed
	// fragments (values in args), order is a ListOrder literal, and
	// LIMIT/OFFSET are bound below rather than formatted in.
	// #nosec G202 -- see above; caller values travel in args, not the string.
	order, orderArgs := listOrderPG(filter, &idx)
	page := objectSelectCols + ` FROM objects` + clause + " ORDER BY " + order
	pageArgs := append(append([]any(nil), args...), orderArgs...)
	if filter.Limit > 0 {
		// #nosec G202 -- appends a generated "$N" placeholder; value in args.
		page += fmt.Sprintf(" LIMIT $%d", idx)
		pageArgs = append(pageArgs, filter.Limit)
		idx++
	}
	if filter.Offset > 0 {
		// #nosec G202 -- appends a generated "$N" placeholder; value in args.
		page += fmt.Sprintf(" OFFSET $%d", idx)
		pageArgs = append(pageArgs, filter.Offset)
	}
	return listBySQL{count: "SELECT COUNT(*) FROM objects" + clause, args: args, page: page, pageArgs: pageArgs}
}

// VectorSearch ranks objects through q.ModelID's per-model partial HNSW
// index, joining the object filters in SQL. The model_id predicate and the
// vector(<dim>) cast are literals so the planner matches the partial
// expression index (a bound model_id falls back to a bitmap scan under a
// generic plan); model_id is safe to inline because the registry restricts
// its charset (storage.ValidateEmbeddingModelID). Rows are chunks, so the
// query over-fetches and keeps each object's closest chunk.
// Metadata["score"] is 1 - cosine distance.
func (s *ObjectStore) VectorSearch(ctx context.Context, q storage.VectorQuery, filter storage.ObjectFilter) ([]*storage.KnowledgeObject, error) {
	if len(q.Vector) == 0 {
		return nil, fmt.Errorf("vector search: empty query vector")
	}
	// Cosine distance to a zero-magnitude query is undefined for every
	// row: nothing can rank, so nothing is returned.
	if isZeroVector(q.Vector) {
		return nil, nil
	}
	if err := storage.ValidateEmbeddingModelID(q.ModelID); err != nil {
		return nil, fmt.Errorf("vector search: %w", err)
	}
	dim, err := s.indexedDimension(ctx, q.ModelID)
	if err != nil {
		return nil, fmt.Errorf("vector search: %w", err)
	}
	if len(q.Vector) != dim {
		return nil, fmt.Errorf("vector search: model %s: query has %d dimensions, index has %d: %w",
			q.ModelID, len(q.Vector), dim, storage.ErrEmbeddingDimension)
	}

	// $1 is the query vector (referenced by the score and the ORDER BY);
	// filter conditions number themselves from $2.
	conditions := []string{fmt.Sprintf("e.model_id = '%s'", q.ModelID)}
	args := []any{encodePgVector(q.Vector)}
	idx := 2

	if st, ok := filter.StatusScope(); ok {
		conditions = append(conditions, fmt.Sprintf("status = $%d", idx))
		args = append(args, st)
		idx++
	}
	if filter.Type != "" {
		conditions = append(conditions, fmt.Sprintf("type = $%d", idx))
		args = append(args, filter.Type)
		idx++
	}
	if filter.Subtype != "" {
		conditions = append(conditions, fmt.Sprintf("subtype = $%d", idx))
		args = append(args, filter.Subtype)
		idx++
	}
	if filter.Pipeline != "" {
		conditions = append(conditions, fmt.Sprintf("pipeline = $%d", idx))
		args = append(args, filter.Pipeline)
		idx++
	}
	if filter.ProfileID != "" {
		conditions = append(conditions, fmt.Sprintf("profile_id = $%d", idx))
		args = append(args, filter.ProfileID)
		idx++
	}
	tc, ta := tagConditionsPG(filter.Tags, &idx)
	conditions = append(conditions, tc...)
	args = append(args, ta...)
	cc, ca := createdConditionsPG(filter, &idx)
	conditions = append(conditions, cc...)
	args = append(args, ca...)

	// Metadata facet filters (US-0407).
	mc, ma := metadataFacetConditionsPG(filter, &idx)
	conditions = append(conditions, mc...)
	args = append(args, ma...)

	// The owner ranks the raw variant. A restricted viewer ranks the
	// masked variant where an object has one and otherwise its raw row,
	// only when the object's index row lets the raw vector stand in
	// (storage.RawVectorStandsIn), over the objects its scope selects,
	// filtered before ranking: the predicate sits in the KNN query.
	conditions = append(conditions, "e.variant = '"+storage.EmbeddingVariantRaw+"'")
	if s.scope != nil {
		conditions[len(conditions)-1] = `(e.variant = '` + storage.EmbeddingVariantMasked + `' OR (e.variant = '` + storage.EmbeddingVariantRaw + `'
			AND ` + storage.RawVectorStandsIn("objects") + `
			AND NOT EXISTS (SELECT 1 FROM embeddings m WHERE m.object_id = e.object_id AND m.model_id = e.model_id
				AND m.chunk_idx = e.chunk_idx AND m.variant = '` + storage.EmbeddingVariantMasked + `')))`
		clause, sargs := andObjectIn("objects.id", s.scope, &idx)
		conditions = append(conditions, strings.TrimPrefix(clause, " AND "))
		args = append(args, sargs...)
	}

	limit := filter.Limit
	if limit <= 0 {
		limit = q.TopK
	}
	if limit <= 0 {
		limit = 20
	}

	// The embeddings subquery exposes only object_id, model_id, chunk_idx,
	// variant and vector, none of them an object column, so the bare
	// object column names in objectSelectCols and the facet conditions
	// stay unambiguous; the planner flattens it into a join.
	// Interpolated: the validated model_id, the integer dimension, the
	// condition list (literals, generated $N markers and the compiled
	// scope) and $N indexes.
	dist := fmt.Sprintf("e.vector::vector(%d) <=> $1::vector(%d)", dim, dim)
	// #nosec G201 G202 -- no caller string reaches the query text; values are in args.
	query := objectSelectCols + fmt.Sprintf(
		`, 1 - (%s) AS score
		  FROM objects
		  JOIN (SELECT object_id, model_id, chunk_idx, variant, vector FROM embeddings) e ON e.object_id = objects.id
		 WHERE %s
		 ORDER BY %s
		 LIMIT $%d`,
		dist, strings.Join(conditions, " AND "), dist, idx)
	args = append(args, limit*pgChunkOverfetch)

	seen := map[string]bool{}
	var objects []*storage.KnowledgeObject
	err = queryVectorRows(ctx, s.db, s.caps, func(rows *sql.Rows) error {
		for rows.Next() {
			obj, score, err := s.scanRowWithScore(ctx, rows)
			if err != nil {
				return err
			}
			if seen[obj.ID] || len(objects) >= limit {
				continue
			}
			seen[obj.ID] = true
			if obj.Metadata == nil {
				obj.Metadata = make(map[string]any)
			}
			obj.Metadata["score"] = score
			objects = append(objects, obj)
		}
		return nil
	}, query, args...)
	if err != nil {
		return nil, fmt.Errorf("vector search: %w", err)
	}
	return objects, nil
}

// pgChunkOverfetch bounds how many chunk rows VectorSearch reads per result
// slot so that collapsing chunks to one hit per object can still fill the
// limit.
const pgChunkOverfetch = 4

// indexedDimension returns the registry dimension of modelID when its
// per-model index exists, and ErrEmbeddingIndexMissing otherwise.
func (s *ObjectStore) indexedDimension(ctx context.Context, modelID string) (int, error) {
	var (
		dim     int
		indexed bool
	)
	err := s.db.QueryRowContext(ctx, `
		SELECT dimension, to_regclass($2) IS NOT NULL
		  FROM embedding_models
		 WHERE model_id = $1`,
		modelID, "idx_"+storage.EmbeddingIndexName(modelID),
	).Scan(&dim, &indexed)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && (!indexed || dim <= 0)) {
		return 0, fmt.Errorf("model %s: %w", modelID, storage.ErrEmbeddingIndexMissing)
	}
	if err != nil {
		return 0, fmt.Errorf("model %s index lookup: %w", modelID, err)
	}
	return dim, nil
}

// FTSSearch runs full-text search over the generated tsvector column.
// websearch_to_tsquery neutralizes hostile query syntax by design; ts_rank_cd
// orders best-first (DESC), matching the rank semantics of the SQLite bm25
// leg (which orders ascending because bm25 is smaller-is-better). RRF
// upstream consumes rank order only — score parity with bm25 is explicitly
// not the contract. The score lands in Metadata["fts_score"], same key as
// SQLite.
func (s *ObjectStore) FTSSearch(ctx context.Context, query string, filter storage.ObjectFilter) ([]*storage.KnowledgeObject, error) {
	if query == "" {
		return nil, fmt.Errorf("fts search: empty query")
	}

	// The driver owns its dialect's quoting: raw user text arrives here and
	// is reduced to bare AND'd terms for websearch_to_tsquery (raw
	// hyphenated input would parse as a strict <-> phrase — semantic drift
	// from the SQLite leg). Input with no usable tokens matches nothing.
	switch filter.FTSMatch {
	case storage.FTSAllTokens:
		query = ftsq.ForPostgres(query)
	case storage.FTSMostWords:
		query = ftsq.ForPostgresMostWords(query)
	default:
		query = ftsq.ForPostgresWords(query, filter.FTSMatch == storage.FTSAnyWord)
	}
	if query == "" {
		return nil, nil
	}

	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}

	// $1 is the raw query text; the tsquery is computed once in the FROM
	// clause and shared by the match predicate and the rank expression.
	// Filter placeholders number themselves from $2, mirroring the SQLite
	// filter shape (status + type + profile + metadata facets).
	// A restricted viewer searches the masked shadow tsvector (ADR-080
	// §7): terms a viewer may not see never match, rank or count. The
	// PII values of the categories its policies leave unmasked are
	// concatenated to it, so they match as SQLite's column filter does.
	fts := "fts"
	if s.scope != nil {
		fts = s.scope.MaskedTSVector()
	}
	conditions := []string{fts + " @@ q"}
	args := []any{query}
	idx := 2

	if st, ok := filter.StatusScope(); ok {
		conditions = append(conditions, fmt.Sprintf("status = $%d", idx))
		args = append(args, st)
		idx++
	}
	if filter.Type != "" {
		conditions = append(conditions, fmt.Sprintf("type = $%d", idx))
		args = append(args, filter.Type)
		idx++
	}
	if filter.ProfileID != "" {
		conditions = append(conditions, fmt.Sprintf("profile_id = $%d", idx))
		args = append(args, filter.ProfileID)
		idx++
	}
	tc, ta := tagConditionsPG(filter.Tags, &idx)
	conditions = append(conditions, tc...)
	args = append(args, ta...)
	cc, ca := createdConditionsPG(filter, &idx)
	conditions = append(conditions, cc...)
	args = append(args, ca...)

	// Metadata facet filters (US-0407).
	mc, ma := metadataFacetConditionsPG(filter, &idx)
	conditions = append(conditions, mc...)
	args = append(args, ma...)

	if term, sargs := scopeTerm(s.scope, &idx); term != "" {
		conditions = append(conditions, term)
		args = append(args, sargs...)
	}

	// Relevance orders the pool: the tag selection only filters here, and
	// the caller tiers by tags matched after reading the pool.
	// #nosec G202 -- no user data reaches the SQL text. Every caller
	// value travels as a $N placeholder; the interpolated items are the
	// compile-time const ftsRegconfig, one of two literal column names,
	// a condition list built only from literals, generated $N markers
	// and the compiled scope, and an int limit.
	q := objectSelectCols + fmt.Sprintf(`, ts_rank_cd(%s, q) AS score
		FROM objects, websearch_to_tsquery('%s', $1) AS q
		WHERE %s
		ORDER BY score DESC LIMIT %d`,
		fts, ftsRegconfig, strings.Join(conditions, " AND "), limit)

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("fts search: %w", err)
	}
	defer rows.Close()

	return rowscan.All(rows, func(rows *sql.Rows) (*storage.KnowledgeObject, error) {
		obj, score, err := s.scanRowWithScore(ctx, rows)
		if err != nil {
			return nil, fmt.Errorf("fts search scan: %w", err)
		}
		if obj.Metadata == nil {
			obj.Metadata = make(map[string]any)
		}
		obj.Metadata["fts_score"] = score
		return obj, nil
	})
}

// nodeTypeObjectIDs returns object IDs that contain at least one node of each
// requested type. When nodeTypes is empty, nil is returned (no pre-filter).
func (s *ObjectStore) nodeTypeObjectIDs(ctx context.Context, nodeTypes []string) (map[string]struct{}, error) {
	if len(nodeTypes) == 0 {
		return nil, nil
	}
	// Only objects that have ALL requested node types are returned.
	placeholders := make([]string, len(nodeTypes))
	args := make([]any, len(nodeTypes), len(nodeTypes)+1)
	for i, t := range nodeTypes {
		placeholders[i] = fmt.Sprintf("$%d", i+1)
		args[i] = t
	}
	// #nosec G201 -- the interpolated values are generated $N markers
	// and a count, never caller input: nodeTypes travels in args.
	q := fmt.Sprintf(
		`SELECT object_id FROM object_nodes WHERE node_type IN (%s)
		 GROUP BY object_id HAVING COUNT(DISTINCT node_type) = $%d`,
		strings.Join(placeholders, ", "), len(nodeTypes)+1,
	)
	args = append(args, len(nodeTypes))

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("node type object IDs: %w", err)
	}
	defer rows.Close()

	ids := make(map[string]struct{})
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("node type object IDs scan: %w", err)
		}
		ids[id] = struct{}{}
	}
	return ids, rows.Err()
}

// FTSSearchNodeAware runs FTS search with an optional NodeAwareFilter.
// When naf.NodeTypes is set, only objects containing ALL those node types are
// returned. Results include a populated DocumentView when naf.ReturnNodeHits
// is true. Node-type pre-filtering happens in-process after the query so
// relevance ordering is preserved, mirroring the SQLite shape.
func (s *ObjectStore) FTSSearchNodeAware(
	ctx context.Context,
	query string,
	filter storage.ObjectFilter,
	naf storage.NodeAwareFilter,
) ([]*storage.NodeAwareResult, error) {
	objects, err := s.FTSSearch(ctx, query, filter)
	if err != nil {
		return nil, err
	}

	allowedIDs, err := s.nodeTypeObjectIDs(ctx, naf.NodeTypes)
	if err != nil {
		return nil, err
	}

	out := make([]*storage.NodeAwareResult, 0, len(objects))
	for _, obj := range objects {
		if allowedIDs != nil {
			if _, ok := allowedIDs[obj.ID]; !ok {
				continue
			}
		}
		r := &storage.NodeAwareResult{Object: obj}
		if naf.ReturnNodeHits {
			dv := projection.ProjectDocument(obj)
			r.DocumentView = &dv
		}
		out = append(out, r)
	}
	return out, nil
}

// VectorSearchNodeAware runs vector search with an optional NodeAwareFilter.
// When naf.NodeTypes is set, only objects containing ALL those node types are
// returned. Results include a populated DocumentView when naf.ReturnNodeHits
// is true. Node-type pre-filtering happens in-process after the query so
// distance ordering is preserved, mirroring the SQLite shape.
func (s *ObjectStore) VectorSearchNodeAware(
	ctx context.Context,
	q storage.VectorQuery,
	filter storage.ObjectFilter,
	naf storage.NodeAwareFilter,
) ([]*storage.NodeAwareResult, error) {
	objects, err := s.VectorSearch(ctx, q, filter)
	if err != nil {
		return nil, err
	}

	allowedIDs, err := s.nodeTypeObjectIDs(ctx, naf.NodeTypes)
	if err != nil {
		return nil, err
	}

	out := make([]*storage.NodeAwareResult, 0, len(objects))
	for _, obj := range objects {
		if allowedIDs != nil {
			if _, ok := allowedIDs[obj.ID]; !ok {
				continue
			}
		}
		r := &storage.NodeAwareResult{Object: obj}
		if naf.ReturnNodeHits {
			dv := projection.ProjectDocument(obj)
			r.DocumentView = &dv
		}
		out = append(out, r)
	}
	return out, nil
}

// queryVectorRows executes a KNN query and hands the rows to scan. When the
// extension supports iterative index scans (pgvector >= 0.8.0), the query
// runs in a transaction with hnsw.iterative_scan = strict_order: pgvector
// applies WHERE after HNSW traversal, so without iterative scans a filtered
// KNN can under-return below LIMIT even when qualifying neighbors exist.
// strict_order keeps exact distance ordering, preserving the cross-driver
// rank contract.
func queryVectorRows(ctx context.Context, db *sql.DB, caps *pgCaps,
	scan func(*sql.Rows) error, query string, args ...any,
) error {
	if caps == nil || !caps.iterativeScan {
		rows, err := db.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		if err := scan(rows); err != nil {
			return err
		}
		return rows.Err()
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `SET LOCAL hnsw.iterative_scan = strict_order`); err != nil {
		return fmt.Errorf("enable iterative scan: %w", err)
	}
	if err := scanTxRows(ctx, tx, scan, query, args...); err != nil {
		return err
	}
	return tx.Commit()
}

// objectSelectCols is the SELECT column list (no trailing FROM).
const objectSelectCols = `SELECT
	id, type, subtype, raw_content, content_type, text_content,
	metadata, summaries, sections, tags, mentions,
	decisions, tasks, pipeline, source,
	registry_influences, content_hash, reinforcement_count, last_reinforced_at,
	created_at, updated_at, fts_indexed, status, inbox_note,
	remind_at, reminded_at, graph_json, source_key, profile_id, change_seq, classes, session_id, expires_at, expiry_scope, encrypted, encrypt_scope, stance, highlight_color, version, blob_keys`

func (s *ObjectStore) scanRow(ctx context.Context, row *sql.Row) (*storage.KnowledgeObject, error) {
	obj, err := scanObjectColumnsWithEnc(ctx, s.enc, row, nil)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errObjectNotFound
		}
		return nil, fmt.Errorf("scan object: %w", err)
	}
	return obj, nil
}

func (s *ObjectStore) scanRows(ctx context.Context, rows *sql.Rows) (*storage.KnowledgeObject, error) {
	obj, err := scanObjectColumnsWithEnc(ctx, s.enc, rows, nil)
	if err != nil {
		return nil, fmt.Errorf("scan object row: %w", err)
	}
	return obj, nil
}

func (s *ObjectStore) scanRowWithScore(ctx context.Context, rows *sql.Rows) (*storage.KnowledgeObject, float64, error) {
	var score float64
	obj, err := scanObjectColumnsWithEnc(ctx, s.enc, rows, &score)
	if err != nil {
		return nil, 0, fmt.Errorf("scan object+score: %w", err)
	}
	return obj, score, nil
}

func scanObjectRow(row *sql.Row) (*storage.KnowledgeObject, error) {
	obj, err := scanObjectColumns(row, nil)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errObjectNotFound
		}
		return nil, fmt.Errorf("scan object: %w", err)
	}
	return obj, nil
}

func scanObjectRows(rows *sql.Rows) (*storage.KnowledgeObject, error) {
	obj, err := scanObjectColumns(rows, nil)
	if err != nil {
		return nil, fmt.Errorf("scan object row: %w", err)
	}
	return obj, nil
}

// scanObjectColumns scans objectSelectCols from row, plus the trailing
// score column when score is non-nil. sql.ErrNoRows passes through for
// scanObjectRow to map.
func scanObjectColumns(row interface{ Scan(...any) error }, score *float64) (*storage.KnowledgeObject, error) {
	return scanObjectColumnsWithEnc(context.Background(), EncryptionConfig{}, row, score)
}

func scanObjectColumnsWithEnc(ctx context.Context, enc EncryptionConfig, row interface{ Scan(...any) error }, score *float64) (*storage.KnowledgeObject, error) {
	var obj storage.KnowledgeObject
	var (
		metadataJSON, summariesJSON, sectionsJSON, tagsJSON []byte
		mentionsJSON, decisionsJSON, tasksJSON              []byte
		influencesJSON, classesJSON                         []byte
		lastReinforcedAt, remindAt, remindedAt, expiresAt   sql.NullTime
		graphJSON                                           []byte
		sourceKey, sessionID, expiryScope, encryptScope     sql.NullString
		stance, highlightColor                              sql.NullString
		blobKeys                                            []byte
	)
	dest := []any{
		&obj.ID, &obj.Type, &obj.Subtype, &obj.RawContent, &obj.ContentType, &obj.TextContent,
		&metadataJSON, &summariesJSON, &sectionsJSON, &tagsJSON, &mentionsJSON,
		&decisionsJSON, &tasksJSON, &obj.Pipeline, &obj.Source,
		&influencesJSON, &obj.ContentHash, &obj.ReinforcementCount, &lastReinforcedAt,
		&obj.CreatedAt, &obj.UpdatedAt, &obj.FTSIndexed, &obj.Status, &obj.InboxNote,
		&remindAt, &remindedAt, &graphJSON, &sourceKey, &obj.ProfileID, &obj.ChangeSeq, &classesJSON, &sessionID, &expiresAt, &expiryScope, &obj.Encrypted, &encryptScope, &stance, &highlightColor, &obj.Version, &blobKeys,
	}
	if score != nil {
		dest = append(dest, score)
	}
	if err := row.Scan(dest...); err != nil {
		return nil, err
	}
	if err := enc.decryptRawColumns(ctx, obj.ID, &obj.RawContent, &obj.TextContent, &metadataJSON, &summariesJSON, &graphJSON); err != nil {
		return nil, err
	}
	if err := unmarshalObjectFields(&obj, metadataJSON, summariesJSON, sectionsJSON, tagsJSON,
		mentionsJSON, decisionsJSON, tasksJSON, influencesJSON,
		lastReinforcedAt, remindAt, remindedAt, expiresAt); err != nil {
		return nil, err
	}
	var err error
	if obj.Classes, err = storage.ParseClassesJSON(string(classesJSON)); err != nil {
		return nil, err
	}
	if len(graphJSON) > 0 {
		g, err := unmarshalGraph(string(graphJSON))
		if err != nil {
			return nil, fmt.Errorf("unmarshal graph: %w", err)
		}
		obj.Graph = g
	}
	if sourceKey.Valid {
		obj.SourceKey = sourceKey.String
	}
	if sessionID.Valid {
		obj.SessionID = sessionID.String
	}
	if expiryScope.Valid {
		obj.ExpiryScope = expiryScope.String
	}
	if encryptScope.Valid {
		obj.EncryptScope = encryptScope.String
	}
	obj.Stance = nullStance(stance)
	obj.HighlightColor = nullHighlightColor(highlightColor)
	if err := storage.LoadBlobKeys(&obj, blobKeys); err != nil {
		return nil, err
	}
	return &obj, nil
}

// nullSessionID stores an empty session id as NULL, so the partial index
// on objects.session_id covers only grouped objects.
func nullSessionID(id string) any {
	if id == "" {
		return nil
	}
	return id
}

func unmarshalObjectFields(obj *storage.KnowledgeObject,
	metadataJSON, summariesJSON, sectionsJSON, tagsJSON,
	mentionsJSON, decisionsJSON, tasksJSON,
	influencesJSON []byte,
	lastReinforcedAt, remindAt, remindedAt, expiresAt sql.NullTime,
) error {
	for _, col := range []struct {
		raw  []byte
		name string
		dst  any
	}{
		{metadataJSON, "metadata", &obj.Metadata},
		{summariesJSON, "summaries", &obj.Summaries},
		{sectionsJSON, "sections", &obj.Sections},
		{tagsJSON, "tags", &obj.Tags},
		{decisionsJSON, "decisions", &obj.Decisions},
		{tasksJSON, "tasks", &obj.Tasks},
		{influencesJSON, "registry_influences", &obj.RegistryInfluences},
	} {
		if err := decodeJSONColumn(col.raw, col.name, col.dst); err != nil {
			return err
		}
	}
	var mentionStrs []string
	if err := decodeJSONColumn(mentionsJSON, "mentions", &mentionStrs); err != nil {
		return err
	}
	obj.Mentions = mentions.ParseSlice(mentionStrs)
	if lastReinforcedAt.Valid {
		t := lastReinforcedAt.Time
		obj.LastReinforcedAt = &t
	}
	if remindAt.Valid {
		t := remindAt.Time
		obj.RemindAt = &t
	}
	if remindedAt.Valid {
		t := remindedAt.Time
		obj.RemindedAt = &t
	}
	if expiresAt.Valid {
		t := expiresAt.Time.UTC()
		obj.ExpiresAt = &t
	}
	return nil
}

type objectFields struct {
	metadata, summaries, sections, tags, tagKeys      string
	mentions, decisions, tasks                        string
	influences, classes                               string
	lastReinforcedAt, remindAt, remindedAt, expiresAt sql.NullTime
}

func marshalObjectFields(obj *storage.KnowledgeObject) (objectFields, error) {
	var f objectFields
	var firstErr error

	// Normalize nil slices/maps to empty JSON arrays/objects to avoid JSONB null.
	metadata := obj.Metadata
	if metadata == nil {
		metadata = map[string]any{}
	}
	summaries := obj.Summaries
	if summaries == nil {
		summaries = []string{}
	}
	sections := obj.Sections
	if sections == nil {
		sections = []storage.Section{}
	}
	tags := obj.Tags
	if tags == nil {
		tags = []storage.Tag{}
	}
	mentions := mentionsToStrings(obj.Mentions)
	if mentions == nil {
		mentions = []string{}
	}
	decisions := obj.Decisions
	if decisions == nil {
		decisions = []storage.Decision{}
	}
	tasks := obj.Tasks
	if tasks == nil {
		tasks = []storage.Task{}
	}
	influences := obj.RegistryInfluences
	if influences == nil {
		influences = []string{}
	}

	marshal := func(name string, v any) string {
		if firstErr != nil {
			return ""
		}
		b, e := json.Marshal(v)
		if e != nil {
			firstErr = fmt.Errorf("marshal %s: %w", name, e)
			return ""
		}
		return string(b)
	}
	f.metadata = marshal("metadata", metadata)
	f.summaries = marshal("summaries", summaries)
	f.sections = marshal("sections", sections)
	f.tags = marshal("tags", tags)
	f.tagKeys = storage.TagKeysJSON(tags)
	f.mentions = marshal("mentions", mentions)
	f.decisions = marshal("decisions", decisions)
	f.tasks = marshal("tasks", tasks)
	f.influences = marshal("influences", influences)
	classes, err := storage.ClassesJSON(obj.Classes)
	if err != nil {
		return f, err
	}
	f.classes = classes
	if obj.LastReinforcedAt != nil {
		f.lastReinforcedAt = sql.NullTime{Time: *obj.LastReinforcedAt, Valid: true}
	}
	if obj.RemindAt != nil {
		f.remindAt = sql.NullTime{Time: *obj.RemindAt, Valid: true}
	}
	if obj.RemindedAt != nil {
		f.remindedAt = sql.NullTime{Time: *obj.RemindedAt, Valid: true}
	}
	if obj.ExpiresAt != nil {
		f.expiresAt = sql.NullTime{Time: obj.ExpiresAt.UTC(), Valid: true}
	}
	return f, firstErr
}

// encodePgVector encodes a float32 slice into pgvector literal format "[v1,v2,...]".
func encodePgVector(v []float32) string {
	var b strings.Builder
	b.WriteByte('[')
	for i, f := range v {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "%g", f)
	}
	b.WriteByte(']')
	return b.String()
}

func mergeStrings(existing, newSlice []string) []string {
	seen := make(map[string]bool)
	result := make([]string, 0, len(existing)+len(newSlice))
	for _, s := range existing {
		seen[s] = true
		result = append(result, s)
	}
	for _, s := range newSlice {
		if !seen[s] {
			result = append(result, s)
		}
	}
	return result
}

func mentionsToStrings(uris []uri.URI) []string {
	s := make([]string, len(uris))
	for i, u := range uris {
		s[i] = u.String()
	}
	return s
}

// marshalGraph serialises a graph to JSON for storage. Returns nil for nil graphs.
func marshalGraph(g *storage.ObjectGraph) ([]byte, error) {
	if g == nil {
		return nil, nil
	}
	b, err := json.Marshal(g)
	if err != nil {
		return nil, fmt.Errorf("marshal graph: %w", err)
	}
	return b, nil
}

// unmarshalGraph deserialises a JSON string into an ObjectGraph.
// decodeJSONColumn decodes a JSONB column read back out of our own database.
//
// An empty payload is a legitimately absent column: the JSONB columns carry a
// DEFAULT but no NOT NULL, so a NULL (scanned into []byte as nil) or a row
// written before the column existed reads as empty. Those keep the field's
// zero value, exactly as before.
//
// Anything else that fails to decode is corrupt stored data. That is returned
// so the caller can surface it instead of silently yielding an empty field.
func decodeJSONColumn(raw []byte, column string, dst any) error {
	if len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("unmarshal %s: %w", column, err)
	}
	return nil
}

func unmarshalGraph(raw string) (*storage.ObjectGraph, error) {
	if raw == "" || raw == "{}" {
		return &storage.ObjectGraph{}, nil
	}
	var g storage.ObjectGraph
	if err := json.Unmarshal([]byte(raw), &g); err != nil {
		return nil, fmt.Errorf("unmarshal graph: %w", err)
	}
	return &g, nil
}

// upsertObjectNodesTx replaces object_nodes rows for the given object within tx.
func upsertObjectNodesTx(ctx context.Context, tx *sql.Tx,
	objectID string, g *storage.ObjectGraph,
) error {
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM object_nodes WHERE object_id = $1`, objectID); err != nil {
		return fmt.Errorf("delete object_nodes: %w", err)
	}
	if g == nil {
		return nil
	}
	for _, n := range g.Nodes {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO object_nodes (id, object_id, node_type, ordinal, content, created_at)
			 VALUES ($1, $2, $3, $4, $5, NOW())`,
			n.ID, objectID, n.NodeType, n.Order, n.Content,
		); err != nil {
			return fmt.Errorf("insert object_node %s: %w", n.ID, err)
		}
	}
	return nil
}

// metadataFacetConditionsPG builds WHERE clauses for metadata facet filters
// using Postgres JSONB operators. idx is the current positional param counter.
func metadataFacetConditionsPG(f storage.ObjectFilter, idx *int) ([]string, []any) {
	var conds []string
	var args []any

	if f.MetadataType != "" {
		conds = append(conds, fmt.Sprintf("metadata->>'type' = $%d", *idx))
		args = append(args, f.MetadataType)
		*idx++
	}
	if f.SourceType != "" {
		conds = append(conds, fmt.Sprintf("metadata->>'source_type' = $%d", *idx))
		args = append(args, f.SourceType)
		*idx++
	}
	if f.MetadataTopic != "" {
		conds = append(conds, fmt.Sprintf("metadata->'topics' ? $%d", *idx))
		args = append(args, f.MetadataTopic)
		*idx++
	}
	if f.MetadataPerson != "" {
		conds = append(conds, fmt.Sprintf("metadata->'people' ? $%d", *idx))
		args = append(args, f.MetadataPerson)
		*idx++
	}
	if f.MetadataSince != nil {
		conds = append(conds, fmt.Sprintf(
			"EXISTS (SELECT 1 FROM jsonb_array_elements_text(metadata->'dates_mentioned') d WHERE d.value >= $%d)", *idx))
		args = append(args, f.MetadataSince.Format("2006-01-02"))
		*idx++
	}
	if f.MetadataUntil != nil {
		conds = append(conds, fmt.Sprintf(
			"EXISTS (SELECT 1 FROM jsonb_array_elements_text(metadata->'dates_mentioned') d WHERE d.value <= $%d)", *idx))
		args = append(args, f.MetadataUntil.Format("2006-01-02"))
		*idx++
	}
	return conds, args
}

// isZeroVector reports whether every component is zero.
func isZeroVector(v []float32) bool {
	for _, f := range v {
		if f != 0 {
			return false
		}
	}
	return true
}

// tagConditionsPG is the WHERE predicates selecting f over the JSONB
// tag_keys column, numbering placeholders from *idx: with no required tag
// one IN test over every tag's key, otherwise one containment test per
// required tag (GIN-indexed). Each tag is keyed in Go (taglabel.MatchKey)
// and compared exactly with the keys the store wrote beside the tags.
func tagConditionsPG(f tagfilter.Filter, idx *int) ([]string, []any) {
	if f.IsZero() {
		return nil, nil
	}
	if f.HasRequired() {
		var conds []string
		var args []any
		for _, t := range f.Tags {
			if t.Required {
				conds = append(conds, fmt.Sprintf("tag_keys @> jsonb_build_array($%d::text)", *idx))
				args = append(args, taglabel.MatchKey(t.Label))
				*idx++
			}
		}
		return conds, args
	}
	ph, args := keyPlaceholdersPG(f, idx)
	return []string{"EXISTS (SELECT 1 FROM jsonb_array_elements_text(tag_keys) AS k WHERE k IN (" + ph + "))"}, args
}

// tagMatchPG is the expression counting how many of f's selected tags the
// row's tag_keys carries, numbering its keys from *idx; empty when the
// count cannot reorder results (f.Ranks is false).
func tagMatchPG(f tagfilter.Filter, idx *int) (string, []any) {
	if !f.Ranks() {
		return "", nil
	}
	ph, args := keyPlaceholdersPG(f, idx)
	return "(SELECT COUNT(DISTINCT k) FROM jsonb_array_elements_text(tag_keys) AS k WHERE k IN (" + ph + "))", args
}

// keyPlaceholdersPG binds the key (taglabel.MatchKey) of each of f's tags
// from *idx, returning the "$n, ..." list.
func keyPlaceholdersPG(f tagfilter.Filter, idx *int) (string, []any) {
	ph := make([]string, len(f.Tags))
	args := make([]any, len(f.Tags))
	for i, t := range f.Tags {
		ph[i] = fmt.Sprintf("$%d", *idx)
		args[i] = taglabel.MatchKey(t.Label)
		*idx++
	}
	return strings.Join(ph, ", "), args
}

// listOrderPG is List's ORDER BY: tags matched first when the count can
// differ (more matches first), then the sort, then id so offset pages are
// stable. Placeholders number from *idx. A ChangedAfter page keeps change
// order: the count would reorder it and break paging by the last ChangeSeq.
func listOrderPG(filter storage.ObjectFilter, idx *int) (string, []any) {
	if filter.ChangedAfter != nil {
		return filter.ListOrder(), nil
	}
	match, args := tagMatchPG(filter.Tags, idx)
	if match == "" {
		return filter.ListOrder(), nil
	}
	return match + " DESC, " + filter.ListOrder() + ", id", args
}

// createdConditionsPG bounds created_at by filter's After and Before.
func createdConditionsPG(filter storage.ObjectFilter, idx *int) ([]string, []any) {
	var conds []string
	var args []any
	if filter.After != nil {
		conds = append(conds, fmt.Sprintf("created_at >= $%d", *idx))
		args = append(args, filter.After.UTC())
		*idx++
	}
	if filter.Before != nil {
		conds = append(conds, fmt.Sprintf("created_at < $%d", *idx))
		args = append(args, filter.Before.UTC())
		*idx++
	}
	return conds, args
}

// graphWithStoredMark is obj's graph as an update writes it: marked when
// the stored graph is (storage.KeepStoredMark).
func (s *ObjectStore) graphWithStoredMark(ctx context.Context, tx *sql.Tx, obj *storage.KnowledgeObject) (*storage.ObjectGraph, error) {
	if obj.Graph == nil || obj.Graph.Stamped {
		return obj.Graph, nil
	}
	var stored []byte
	err := tx.QueryRowContext(ctx, `SELECT graph_json FROM objects WHERE id = $1 FOR UPDATE`, obj.ID).Scan(&stored)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("read stored graph: %w", err)
	}
	// With column encryption the column holds a box: open it first.
	stored, err = openObjectJSONColumn(ctx, s.enc.KeyProvider, obj.ID, "graph_json", stored)
	if err != nil {
		return nil, err
	}
	return storage.KeepStoredMark(obj.Graph, storage.GraphJSONMarked(stored)), nil
}

// maskedPIIArgs returns index's PII values in storage.MaskedPIIColumns
// order.
func maskedPIIArgs(index storage.IndexProjection) []any {
	out := make([]any, len(pii.Categories))
	for i, c := range pii.Categories {
		out[i] = index.MaskedPII[c]
	}
	return out
}

// maskedPIIColumnList names the masked PII columns, in
// storage.MaskedPIIColumns order (maskedPIIArgs). They are written in
// the row's own INSERT or UPDATE, never a second statement.
const maskedPIIColumnList = storage.MaskedPIIColumnList

// The object insert's and update's masked PII fragments, as constants
// so both statements are constant SQL: the insert binds the values from
// parameter objectInsertMaskedPIIFrom, the update from
// objectUpdateMaskedPIIFrom. A test keeps each equal to
// maskedPIIPlaceholders / maskedPIISets at its position.
const (
	objectInsertMaskedPIIFrom         = 44
	objectInsertMaskedPIIPlaceholders = ", $44, $45, $46"
	objectUpdateMaskedPIIFrom         = 39
	objectUpdateMaskedPIISets         = "projected_fts_pii_email = $39, projected_fts_pii_ip = $40, projected_fts_pii_phone = $41"
)

// maskedPIIPlaceholders is ", $from, $from+1, ..." for the masked PII
// columns.
func maskedPIIPlaceholders(from int) string {
	var b strings.Builder
	for i := range storage.MaskedPIIColumns() {
		fmt.Fprintf(&b, ", $%d", from+i)
	}
	return b.String()
}

// maskedPIISets is "col = $from, ..." for the masked PII columns.
func maskedPIISets(from int) string {
	cols := storage.MaskedPIIColumns()
	sets := make([]string, len(cols))
	for i, c := range cols {
		sets[i] = fmt.Sprintf("%s = $%d", c, from+i)
	}
	return strings.Join(sets, ", ")
}

// storedBlobKeys reads, under a row lock, the blob keys object id's row
// records, none when there is no such row (the update reports that).
func (s *ObjectStore) storedBlobKeys(ctx context.Context, tx *sql.Tx, id string) ([]string, error) {
	var (
		raw, text               sql.NullString
		meta, graph, keys, none []byte
		encrypted               sql.NullBool
	)
	err := tx.QueryRowContext(ctx, `SELECT raw_content, text_content, metadata, graph_json, blob_keys, encrypted FROM objects WHERE id = $1 FOR UPDATE`, id).
		Scan(&raw, &text, &meta, &graph, &keys, &encrypted)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read stored blob keys: %w", err)
	}
	obj := storage.KnowledgeObject{RawContent: raw.String, TextContent: text.String, Encrypted: encrypted.Bool}
	if keys == nil {
		if err := s.enc.decryptRawColumns(ctx, id, &obj.RawContent, &obj.TextContent, &meta, &none, &graph); err != nil {
			return nil, err
		}
		if err := decodeJSONColumn(meta, "metadata", &obj.Metadata); err != nil {
			return nil, err
		}
		if len(graph) > 0 {
			if obj.Graph, err = unmarshalGraph(string(graph)); err != nil {
				return nil, fmt.Errorf("unmarshal graph: %w", err)
			}
		}
	}
	if err := storage.LoadBlobKeys(&obj, keys); err != nil {
		return nil, err
	}
	return obj.BlobKeys, nil
}
