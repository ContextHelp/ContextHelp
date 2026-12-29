package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/rowscan"
)

// errJobNotFound is returned by scanJob when no row matches.
//
// Mirrors the sqlite driver's sentinel so the same condition is the
// same error across backends: storage.ErrNotFound is what the CLI
// matches to answer NOT_FOUND, and sql.ErrNoRows is what AcquireNext
// reads as "queue empty", not as a failure. Neither sentinel's text
// enters the message — see the sqlite driver for why joining them
// would put "sql: no rows in result set" back into Error().
var errJobNotFound error = jobNotFoundError{}

// jobNotFoundError is the "no such job" fact, phrased for whoever reads
// it and matchable by either sentinel.
type jobNotFoundError struct{}

func (jobNotFoundError) Error() string { return "job not found" }

// Is reports both sentinels without embedding their text.
func (jobNotFoundError) Is(target error) bool {
	return target == storage.ErrNotFound || target == sql.ErrNoRows
}

func (s *JobStore) Create(ctx context.Context, job *storage.Job) error {
	payload := job.Payload
	if s.enc.columnMode() != config.ColumnEncryptionOff && payload != "" {
		enc, err := sealTextColumn(ctx, s.enc.KeyProvider, "jobs", job.ID, "payload", payload)
		if err != nil {
			return fmt.Errorf("create job: %w", err)
		}
		payload = enc
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("create job: begin tx: %w", err)
	}
	defer tx.Rollback()
	if job.UserSourceKey != "" {
		var erased bool
		if err := tx.QueryRowContext(ctx,
			`SELECT EXISTS (SELECT 1 FROM erasure_tombstones WHERE source_key = $1)`, job.UserSourceKey).Scan(&erased); err != nil {
			return fmt.Errorf("create job: check tombstone: %w", err)
		}
		if erased {
			return fmt.Errorf("create job: %w", storage.ErrSourceErased)
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO jobs (
		id, type, status, payload, pipeline, source, result_id, error,
		retry_count, max_retries, created_at, updated_at, started_at, completed_at,
		user_mentions, user_hints, user_profile, user_note, idempotency_key, user_data, user_source_key, user_ambient, payload_encoding, user_expires_at, user_expiry_scope, user_encrypt, user_encrypt_scope, user_principal, user_identity, user_llm_timeout, user_part_of, user_sitting_id, user_stance, user_anchor, user_elements, user_list_of, run_after, dedup_key, admission_scope, resubmit_key
	) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24, $25, $26, $27, $28, $29, $30, $31, $32, $33, $34, $35, $36, $37, $38, $39, $40)`,
		job.ID, job.Type, string(job.Status), payload, job.Pipeline, job.Source,
		job.ResultID, job.Error, job.RetryCount, job.MaxRetries,
		job.CreatedAt.UTC(), job.UpdatedAt.UTC(),
		nullableTime(job.StartedAt), nullableTime(job.CompletedAt),
		encodeUserStrings(job.UserMentions),
		encodeUserStrings(job.UserHints),
		job.UserProfile, job.UserNote, job.IdempotencyKey,
		encodeUserData(job.UserData), job.UserSourceKey,
		encodeUserAmbient(job.UserAmbient), job.PayloadEncoding, nullableTime(job.UserExpiresAt), job.UserExpiryScope, job.UserEncrypt, job.UserEncryptScope,
		job.UserPrincipal, job.UserIdentity, encodeUserLLMTimeout(job.UserLLMTimeout.Duration()),
		job.UserPartOf, job.UserSittingID, string(job.UserStance), job.UserAnchor, job.UserElements, job.UserListOf,
		nullableMillis(job.RunAfter), nullableText(job.DedupKey), nullableText(job.AdmissionScope), nullableText(job.ResubmitKey),
	)
	if err != nil {
		return fmt.Errorf("create job: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("create job: commit: %w", err)
	}
	if job.UserSourceKey == "" {
		return nil
	}
	// A tombstone committed since the check above scrubbed the jobs it
	// could see, which this one was not yet. Checked again now that the
	// job is visible, one of the two always finds the other.
	res, err := s.db.ExecContext(ctx, `DELETE FROM jobs WHERE id = $1
		AND EXISTS (SELECT 1 FROM erasure_tombstones WHERE source_key = $2)`, job.ID, job.UserSourceKey)
	if err != nil {
		return fmt.Errorf("create job: check tombstone: %w", err)
	}
	if n, err := res.RowsAffected(); err == nil && n > 0 {
		return fmt.Errorf("create job: %w", storage.ErrSourceErased)
	}
	return nil
}

// encodeUserStrings marshals a caller-asserted string slice to JSON for
// columns like user_mentions and user_hints. Empty slice → empty string
// (DB default is empty string; matches the column DEFAULT clause set
// in the migrations).
func encodeUserStrings(m []string) string {
	if len(m) == 0 {
		return ""
	}
	b, _ := json.Marshal(m)
	return string(b)
}

// encodeUserData marshals the caller's structured data to the JSON text
// the user_data column holds. Empty map -> empty string (the column
// default).
func encodeUserData(m map[string]any) string {
	if len(m) == 0 {
		return ""
	}
	b, err := json.Marshal(m)
	if err != nil {
		return ""
	}
	return string(b)
}

// decodeUserData parses the user_data column back to a map. Empty or
// invalid JSON -> nil.
func decodeUserData(s string) map[string]any {
	if s == "" {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		return nil
	}
	return m
}

// encodeUserAmbient marshals the ambient context to the JSON text the
// user_ambient column holds. Nil or empty -> empty string (the default).
func encodeUserAmbient(a *storage.AmbientContext) string {
	if a.Empty() {
		return ""
	}
	b, err := json.Marshal(a)
	if err != nil {
		slog.Warn("storage: job ambient context not encoded, dropped", "err", err)
		return ""
	}
	return string(b)
}

// decodeUserAmbient parses the user_ambient column. Empty or invalid
// JSON -> nil.
func decodeUserAmbient(s string) *storage.AmbientContext {
	if s == "" {
		return nil
	}
	var a storage.AmbientContext
	if err := json.Unmarshal([]byte(s), &a); err != nil || a.Empty() {
		return nil
	}
	return &a
}

// decodeUserStrings parses a JSON-encoded string-array column back to a
// slice. Empty or invalid JSON → nil so callers can len()-check uniformly.
func decodeUserStrings(s string) []string {
	if s == "" {
		return nil
	}
	var out []string
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return nil
	}
	return out
}

func (s *JobStore) Get(ctx context.Context, id string) (*storage.Job, error) {
	row := s.db.QueryRowContext(ctx, `SELECT
		id, type, status, payload, pipeline, source, result_id, error,
		retry_count, max_retries, created_at, updated_at, started_at, completed_at,
		user_mentions, user_hints, user_profile, user_note, idempotency_key, user_data, user_source_key, user_ambient, payload_encoding, user_expires_at, user_expiry_scope, user_encrypt, user_encrypt_scope, user_principal, user_identity, user_llm_timeout, user_part_of, user_sitting_id, user_stance, user_anchor, user_elements, user_list_of, replay_count, run_after, admission_scope
	FROM jobs WHERE id = $1`, id)
	j, err := scanJob(row)
	if err != nil {
		return nil, err
	}
	if j.Payload, err = openTextColumn(ctx, s.enc.KeyProvider, "jobs", j.ID, "payload", j.Payload); err != nil {
		return nil, err
	}
	return j, nil
}

func (s *JobStore) List(ctx context.Context, filter storage.JobFilter) ([]*storage.Job, int, error) {
	var conditions []string
	var args []any
	idx := 1

	if filter.Status != "" {
		conditions = append(conditions, fmt.Sprintf("status = $%d", idx))
		args = append(args, string(filter.Status))
		idx++
	}
	if filter.Type != "" {
		conditions = append(conditions, fmt.Sprintf("type = $%d", idx))
		args = append(args, filter.Type)
		idx++
	}
	if filter.SourcePrefix != "" {
		conditions = append(conditions, fmt.Sprintf(`source LIKE $%d ESCAPE '\'`, idx))
		args = append(args, likePrefix(filter.SourcePrefix))
	}

	where := ""
	if len(conditions) > 0 {
		where = "WHERE " + strings.Join(conditions, " AND ")
	}

	var total int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM jobs "+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count jobs: %w", err)
	}

	// #nosec G202 -- where joins fixed column predicates whose values are bound placeholders in args; no caller text reaches the SQL.
	query := `SELECT
		id, type, status, payload, pipeline, source, result_id, error,
		retry_count, max_retries, created_at, updated_at, started_at, completed_at,
		user_mentions, user_hints, user_profile, user_note, idempotency_key, user_data, user_source_key, user_ambient, payload_encoding, user_expires_at, user_expiry_scope, user_encrypt, user_encrypt_scope, user_principal, user_identity, user_llm_timeout, user_part_of, user_sitting_id, user_stance, user_anchor, user_elements, user_list_of, replay_count, run_after, admission_scope
	FROM jobs ` + where + " ORDER BY created_at DESC"

	if filter.Limit > 0 {
		query += fmt.Sprintf(" LIMIT %d", filter.Limit)
	}
	if filter.Offset > 0 {
		query += fmt.Sprintf(" OFFSET %d", filter.Offset) // #nosec G202 -- integer value
	}

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("list jobs: %w", err)
	}
	defer rows.Close()

	jobs, err := rowscan.All(rows, scanJobRow)
	if err != nil {
		return nil, 0, err
	}
	return jobs, total, nil
}

func (s *JobStore) AcquireNext(ctx context.Context) (*storage.Job, error) {
	return s.AcquireNextAt(ctx, time.Now())
}

// AcquireNextAt claims the oldest pending job that is due at at: its
// run_after (Unix milliseconds) is unset or not after at. The claim
// clears run_after.
func (s *JobStore) AcquireNextAt(ctx context.Context, at time.Time) (*storage.Job, error) {
	now := at.UTC()

	// SKIP LOCKED hands concurrent acquirers different rows. Each claim
	// mints a new token and starts unleased; see ExtendLease.
	claim := uuid.NewString()
	row := s.db.QueryRowContext(ctx, `UPDATE jobs SET
		status = 'running', started_at = $1, updated_at = $1,
		claim_token = $2, lease_expires_at = NULL, run_after = NULL
	WHERE id = (
		SELECT id FROM jobs WHERE status = 'pending' AND (run_after IS NULL OR run_after <= $3)
		ORDER BY created_at ASC LIMIT 1 FOR UPDATE SKIP LOCKED
	) AND status = 'pending'
	RETURNING id, type, status, payload, pipeline, source, result_id, error,
		retry_count, max_retries, created_at, updated_at, started_at, completed_at,
		user_mentions, user_hints, user_profile, user_note, idempotency_key, user_data, user_source_key, user_ambient, payload_encoding, user_expires_at, user_expiry_scope, user_encrypt, user_encrypt_scope, user_principal, user_identity, user_llm_timeout, user_part_of, user_sitting_id, user_stance, user_anchor, user_elements, user_list_of, replay_count, run_after, admission_scope`, now, claim, at.UnixMilli())

	j, err := scanJob(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("acquire next: %w", err)
	}
	j.Claim = claim
	return j, nil
}

func (s *JobStore) Complete(ctx context.Context, id string, resultID string) error {
	now := time.Now().UTC()
	result, err := s.db.ExecContext(ctx,
		"UPDATE jobs SET status = 'completed', result_id = $1, completed_at = $2, updated_at = $2 WHERE id = $3",
		resultID, now, id)
	if err != nil {
		return fmt.Errorf("complete job: %w", err)
	}
	n, _ := result.RowsAffected()
	if n == 0 {
		return fmt.Errorf("job %s not found", id)
	}
	return nil
}

func (s *JobStore) Fail(ctx context.Context, id string, errMsg string) error {
	now := time.Now().UTC()
	result, err := s.db.ExecContext(ctx,
		"UPDATE jobs SET status = 'failed', error = $1, updated_at = $2 WHERE id = $3",
		errMsg, now, id)
	if err != nil {
		return fmt.Errorf("fail job: %w", err)
	}
	n, _ := result.RowsAffected()
	if n == 0 {
		return fmt.Errorf("job %s not found", id)
	}
	return nil
}

// FailClaimed fails the job only while it runs under claim.
func (s *JobStore) FailClaimed(ctx context.Context, id, claim, errMsg string) error {
	now := time.Now().UTC()
	result, err := s.db.ExecContext(ctx,
		"UPDATE jobs SET status = 'failed', error = $1, updated_at = $2 WHERE id = $3 AND status = 'running' AND claim_token = $4",
		errMsg, now, id, claim)
	if err != nil {
		return fmt.Errorf("fail claimed job: %w", err)
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return fmt.Errorf("job %s: %w", id, storage.ErrClaimLost)
	}
	return nil
}

func (s *JobStore) Retry(ctx context.Context, id, admissionScope string) error {
	now := time.Now().UTC()
	result, err := s.db.ExecContext(ctx, `UPDATE jobs SET
		status = 'pending', error = '', started_at = NULL, completed_at = NULL,
		claim_token = '', lease_expires_at = NULL, run_after = NULL,
		retry_count = retry_count + 1, updated_at = $1,
		admission_scope = COALESCE(NULLIF($3, ''), admission_scope)
	WHERE id = $2 AND status = 'failed' AND retry_count < max_retries`, now, id, admissionScope)
	if err != nil {
		return fmt.Errorf("retry job: %w", err)
	}
	n, _ := result.RowsAffected()
	if n == 0 {
		return s.retryRefusal(ctx, id)
	}
	return nil
}

// Replay moves a failed job back to pending in one conditional update,
// so of concurrent replays only one sees a row change; the same update
// counts the replay.
func (s *JobStore) Replay(ctx context.Context, id, admissionScope string) (bool, error) {
	now := time.Now().UTC()
	result, err := s.db.ExecContext(ctx, `UPDATE jobs SET
		status = 'pending', error = '', started_at = NULL, completed_at = NULL,
		claim_token = '', lease_expires_at = NULL, run_after = NULL,
		retry_count = 0, replay_count = replay_count + 1, updated_at = $1,
		admission_scope = COALESCE(NULLIF($3, ''), admission_scope)
	WHERE id = $2 AND status = 'failed'`, now, id, admissionScope)
	if err != nil {
		return false, fmt.Errorf("replay job: %w", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("replay job: %w", err)
	}
	return n == 1, nil
}

// ReplayTotal sums replay_count over every job.
func (s *JobStore) ReplayTotal(ctx context.Context) (int, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(replay_count), 0) FROM jobs`).Scan(&n); err != nil {
		return 0, fmt.Errorf("replay total: %w", err)
	}
	return n, nil
}

func (s *JobStore) Requeue(ctx context.Context, id, claim string) error {
	return s.requeue(ctx, id, claim, nil)
}

// RequeueAt requeues the claimed job, spending a retry, and holds it
// back until runAfter.
func (s *JobStore) RequeueAt(ctx context.Context, id, claim string, runAfter time.Time) error {
	return s.requeue(ctx, id, claim, &runAfter)
}

func (s *JobStore) requeue(ctx context.Context, id, claim string, runAfter *time.Time) error {
	now := time.Now().UTC()
	result, err := s.db.ExecContext(ctx, `UPDATE jobs SET
		status = 'pending', error = '', started_at = NULL, completed_at = NULL,
		claim_token = '', lease_expires_at = NULL, run_after = $4,
		retry_count = retry_count + 1, updated_at = $1
	WHERE id = $2 AND status = 'running' AND claim_token = $3 AND retry_count < max_retries`, now, id, claim, nullableMillis(runAfter))
	if err != nil {
		return fmt.Errorf("requeue job: %w", err)
	}
	n, _ := result.RowsAffected()
	if n == 0 {
		return s.requeueRefusal(ctx, id, claim)
	}
	return nil
}

// Defer puts the claimed job back to pending until runAfter without
// spending a retry.
func (s *JobStore) Defer(ctx context.Context, id, claim string, runAfter time.Time) error {
	now := time.Now().UTC()
	result, err := s.db.ExecContext(ctx, `UPDATE jobs SET
		status = 'pending', started_at = NULL, claim_token = '', lease_expires_at = NULL,
		run_after = $1, updated_at = $2
	WHERE id = $3 AND status = 'running' AND claim_token = $4`, runAfter.UnixMilli(), now, id, claim)
	if err != nil {
		return fmt.Errorf("defer job: %w", err)
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return fmt.Errorf("job %s: %w", id, storage.ErrClaimLost)
	}
	return nil
}

func (s *JobStore) Cancel(ctx context.Context, id string) error {
	now := time.Now().UTC()
	result, err := s.db.ExecContext(ctx,
		"UPDATE jobs SET status = 'cancelled', updated_at = $1 WHERE id = $2 AND status IN ('pending', 'running')",
		now, id)
	if err != nil {
		return fmt.Errorf("cancel job: %w", err)
	}
	n, _ := result.RowsAffected()
	if n == 0 {
		return fmt.Errorf("job %s not found or not cancellable", id)
	}
	return nil
}

func (s *JobStore) RecoverStale(ctx context.Context, timeoutSeconds int64) (int, error) {
	cutoff := time.Now().Add(-time.Duration(timeoutSeconds) * time.Second).UTC()
	now := time.Now().UTC()

	// Leases are stamped and compared on the database clock, so two
	// hosts with skewed clocks agree on expiry.
	result, err := s.db.ExecContext(ctx, `UPDATE jobs SET
		status = 'pending', started_at = NULL, claim_token = '', lease_expires_at = NULL, updated_at = $1
	WHERE status = 'running' AND CASE
		WHEN lease_expires_at IS NULL THEN started_at <= $2
		ELSE lease_expires_at <= now()
	END`, now, cutoff)
	if err != nil {
		return 0, fmt.Errorf("recover stale: %w", err)
	}
	n, _ := result.RowsAffected()
	return int(n), nil
}

func (s *JobStore) ExtendLease(ctx context.Context, id, claim string, ttl time.Duration) (bool, error) {
	if claim == "" {
		return false, nil
	}
	result, err := s.db.ExecContext(ctx, `UPDATE jobs
		SET lease_expires_at = now() + make_interval(secs => $1)
		WHERE id = $2 AND claim_token = $3 AND status = 'running'`,
		ttl.Seconds(), id, claim)
	if err != nil {
		return false, fmt.Errorf("extend lease: %w", err)
	}
	n, _ := result.RowsAffected()
	return n == 1, nil
}

func (s *JobStore) ReleaseLease(ctx context.Context, id, claim string) error {
	if claim == "" {
		return nil
	}
	if _, err := s.db.ExecContext(ctx,
		"UPDATE jobs SET lease_expires_at = NULL WHERE id = $1 AND claim_token = $2 AND status = 'running'",
		id, claim); err != nil {
		return fmt.Errorf("release lease: %w", err)
	}
	return nil
}

func scanJob(row *sql.Row) (*storage.Job, error) {
	var j storage.Job
	var status string
	var startedAt, completedAt, userExpiresAt sql.NullTime
	var userMentions, userHints, userProfile, userNote, idemKey, userData, userSourceKey, userAmbient, payloadEncoding, userExpiryScope, userEncryptScope sql.NullString
	var userLLMTimeout sql.NullInt64
	var runAfter sql.NullInt64
	var admissionScope sql.NullString

	err := row.Scan(&j.ID, &j.Type, &status, &j.Payload, &j.Pipeline, &j.Source,
		&j.ResultID, &j.Error, &j.RetryCount, &j.MaxRetries,
		&j.CreatedAt, &j.UpdatedAt, &startedAt, &completedAt, &userMentions, &userHints, &userProfile, &userNote, &idemKey, &userData, &userSourceKey, &userAmbient, &payloadEncoding, &userExpiresAt, &userExpiryScope, &j.UserEncrypt, &userEncryptScope, &j.UserPrincipal, &j.UserIdentity, &userLLMTimeout, &j.UserPartOf, &j.UserSittingID, &j.UserStance, &j.UserAnchor, &j.UserElements, &j.UserListOf, &j.ReplayCount, &runAfter, &admissionScope)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errJobNotFound
		}
		return nil, fmt.Errorf("scan job: %w", err)
	}
	j.Status = storage.JobStatus(status)
	if startedAt.Valid {
		t := startedAt.Time
		j.StartedAt = &t
	}
	if completedAt.Valid {
		t := completedAt.Time
		j.CompletedAt = &t
	}
	if userMentions.Valid {
		j.UserMentions = decodeUserStrings(userMentions.String)
	}
	if userHints.Valid {
		j.UserHints = decodeUserStrings(userHints.String)
	}
	if userProfile.Valid {
		j.UserProfile = userProfile.String
	}
	if userNote.Valid {
		j.UserNote = userNote.String
	}
	if idemKey.Valid {
		j.IdempotencyKey = idemKey.String
	}
	if userData.Valid {
		j.UserData = decodeUserData(userData.String)
	}
	if userSourceKey.Valid {
		j.UserSourceKey = userSourceKey.String
	}
	if userAmbient.Valid {
		j.UserAmbient = decodeUserAmbient(userAmbient.String)
	}
	if payloadEncoding.Valid {
		j.PayloadEncoding = payloadEncoding.String
	}
	if userExpiresAt.Valid {
		t := userExpiresAt.Time.UTC()
		j.UserExpiresAt = &t
	}
	if userExpiryScope.Valid {
		j.UserExpiryScope = userExpiryScope.String
	}
	if userEncryptScope.Valid {
		j.UserEncryptScope = userEncryptScope.String
	}
	j.UserLLMTimeout = storage.CallTimeout(decodeUserLLMTimeout(userLLMTimeout))
	j.RunAfter = millisTime(runAfter)
	j.AdmissionScope = admissionScope.String
	return &j, nil
}

func scanJobRow(rows *sql.Rows) (*storage.Job, error) {
	var j storage.Job
	var status string
	var startedAt, completedAt, userExpiresAt sql.NullTime
	var userMentions, userHints, userProfile, userNote, idemKey, userData, userSourceKey, userAmbient, payloadEncoding, userExpiryScope, userEncryptScope sql.NullString
	var userLLMTimeout sql.NullInt64
	var runAfter sql.NullInt64
	var admissionScope sql.NullString

	err := rows.Scan(&j.ID, &j.Type, &status, &j.Payload, &j.Pipeline, &j.Source,
		&j.ResultID, &j.Error, &j.RetryCount, &j.MaxRetries,
		&j.CreatedAt, &j.UpdatedAt, &startedAt, &completedAt, &userMentions, &userHints, &userProfile, &userNote, &idemKey, &userData, &userSourceKey, &userAmbient, &payloadEncoding, &userExpiresAt, &userExpiryScope, &j.UserEncrypt, &userEncryptScope, &j.UserPrincipal, &j.UserIdentity, &userLLMTimeout, &j.UserPartOf, &j.UserSittingID, &j.UserStance, &j.UserAnchor, &j.UserElements, &j.UserListOf, &j.ReplayCount, &runAfter, &admissionScope)
	if err != nil {
		return nil, fmt.Errorf("scan job row: %w", err)
	}
	j.Status = storage.JobStatus(status)
	if startedAt.Valid {
		t := startedAt.Time
		j.StartedAt = &t
	}
	if completedAt.Valid {
		t := completedAt.Time
		j.CompletedAt = &t
	}
	if userMentions.Valid {
		j.UserMentions = decodeUserStrings(userMentions.String)
	}
	if userHints.Valid {
		j.UserHints = decodeUserStrings(userHints.String)
	}
	if userProfile.Valid {
		j.UserProfile = userProfile.String
	}
	if userNote.Valid {
		j.UserNote = userNote.String
	}
	if idemKey.Valid {
		j.IdempotencyKey = idemKey.String
	}
	if userData.Valid {
		j.UserData = decodeUserData(userData.String)
	}
	if userSourceKey.Valid {
		j.UserSourceKey = userSourceKey.String
	}
	if userAmbient.Valid {
		j.UserAmbient = decodeUserAmbient(userAmbient.String)
	}
	if payloadEncoding.Valid {
		j.PayloadEncoding = payloadEncoding.String
	}
	if userExpiresAt.Valid {
		t := userExpiresAt.Time.UTC()
		j.UserExpiresAt = &t
	}
	if userExpiryScope.Valid {
		j.UserExpiryScope = userExpiryScope.String
	}
	if userEncryptScope.Valid {
		j.UserEncryptScope = userEncryptScope.String
	}
	j.UserLLMTimeout = storage.CallTimeout(decodeUserLLMTimeout(userLLMTimeout))
	j.RunAfter = millisTime(runAfter)
	j.AdmissionScope = admissionScope.String
	return &j, nil
}

// GetByIdempotencyKey returns the job principal submitted with the given
// non-empty idempotency key, or (nil, nil) when no such job exists. The
// empty key is the "no dedupe" sentinel and never matches a row.
func (s *JobStore) GetByIdempotencyKey(ctx context.Context, principal, key string) (*storage.Job, error) {
	if key == "" {
		return nil, nil
	}
	row := s.db.QueryRowContext(ctx, `SELECT
		id, type, status, payload, pipeline, source, result_id, error,
		retry_count, max_retries, created_at, updated_at, started_at, completed_at,
		user_mentions, user_hints, user_profile, user_note, idempotency_key, user_data, user_source_key, user_ambient, payload_encoding, user_expires_at, user_expiry_scope, user_encrypt, user_encrypt_scope, user_principal, user_identity, user_llm_timeout, user_part_of, user_sitting_id, user_stance, user_anchor, user_elements, user_list_of, replay_count, run_after, admission_scope
	FROM jobs WHERE user_principal = $1 AND idempotency_key = $2`, principal, key)
	j, err := scanJob(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("get job by idempotency key: %w", err)
	}
	return j, nil
}

// FindByDedupKey returns the newest job principal created with dedupKey
// at or after since; nil when there is none. Jobs carrying a dedup key
// are created with a UTC created_at, so the comparison holds.
func (s *JobStore) FindByDedupKey(ctx context.Context, principal, dedupKey string, since time.Time) (*storage.Job, error) {
	j, err := s.newestByKey(ctx, "dedup_key", principal, dedupKey, since)
	if err != nil {
		return nil, fmt.Errorf("find job by dedup key: %w", err)
	}
	return j, nil
}

// FindByResubmitKey is FindByDedupKey over resubmit_key.
func (s *JobStore) FindByResubmitKey(ctx context.Context, principal, resubmitKey string, since time.Time) (*storage.Job, error) {
	j, err := s.newestByKey(ctx, "resubmit_key", principal, resubmitKey, since)
	if err != nil {
		return nil, fmt.Errorf("find job by resubmit key: %w", err)
	}
	return j, nil
}

// newestByKey is the newest job principal created with key in column
// (dedup_key or resubmit_key) at or after since.
func (s *JobStore) newestByKey(ctx context.Context, column, principal, key string, since time.Time) (*storage.Job, error) {
	if key == "" {
		return nil, nil
	}
	row := s.db.QueryRowContext(ctx, `SELECT
		id, type, status, payload, pipeline, source, result_id, error,
		retry_count, max_retries, created_at, updated_at, started_at, completed_at,
		user_mentions, user_hints, user_profile, user_note, idempotency_key, user_data, user_source_key, user_ambient, payload_encoding, user_expires_at, user_expiry_scope, user_encrypt, user_encrypt_scope, user_principal, user_identity, user_llm_timeout, user_part_of, user_sitting_id, user_stance, user_anchor, user_elements, user_list_of, replay_count, run_after, admission_scope
	FROM jobs WHERE user_principal = $1 AND `+column+` = $2 AND created_at >= $3
	ORDER BY created_at DESC LIMIT 1`, principal, key, since.UTC()) // #nosec G202 -- column is one of two constants
	j, err := scanJob(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return j, nil
}

// ReplacePendingPayload implements storage.JobStore.
func (s *JobStore) ReplacePendingPayload(ctx context.Context, id, payload, encoding, dedupKey string) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		"UPDATE jobs SET payload = $1, payload_encoding = $2, dedup_key = $3, updated_at = $4 WHERE id = $5 AND status = 'pending'",
		payload, encoding, nullableText(dedupKey), time.Now().UTC(), id)
	if err != nil {
		return false, fmt.Errorf("replace pending payload: %w", err)
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// SwapPendingPayload implements storage.JobStore.
func (s *JobStore) SwapPendingPayload(ctx context.Context, id, old, payload string, runAfter *time.Time) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		"UPDATE jobs SET payload = $1, run_after = COALESCE($2, run_after), updated_at = $3 WHERE id = $4 AND status = 'pending' AND payload = $5",
		payload, nullableMillis(runAfter), time.Now().UTC(), id, old)
	if err != nil {
		return false, fmt.Errorf("swap pending payload: %w", err)
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// Amendment implements storage.JobStore.
func (s *JobStore) Amendment(ctx context.Context, id string) (storage.JobAmendment, int64, error) {
	var raw string
	var seq int64
	err := s.db.QueryRowContext(ctx, "SELECT amendment, amendment_seq FROM jobs WHERE id = $1", id).Scan(&raw, &seq)
	if errors.Is(err, sql.ErrNoRows) {
		return storage.JobAmendment{}, 0, fmt.Errorf("job %s: %w", id, storage.ErrNotFound)
	}
	if err != nil {
		return storage.JobAmendment{}, 0, fmt.Errorf("job amendment: %w", err)
	}
	a, err := storage.DecodeJobAmendment(raw)
	if err != nil {
		return storage.JobAmendment{}, 0, fmt.Errorf("job amendment: %w", err)
	}
	return a, seq, nil
}

// Amend implements storage.JobStore.
func (s *JobStore) Amend(ctx context.Context, id string, a storage.JobAmendment, seq int64, dedupKey string) (bool, error) {
	raw, err := storage.EncodeJobAmendment(a)
	if err != nil {
		return false, fmt.Errorf("amend job: %w", err)
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE jobs SET amendment = $1, amendment_seq = amendment_seq + 1,
			dedup_key = CASE WHEN $2::text = '' THEN dedup_key ELSE $2::text END, updated_at = $3
		WHERE id = $4 AND status IN ('pending', 'running') AND amendment_seq = $5`,
		raw, dedupKey, time.Now().UTC(), id, seq)
	if err != nil {
		return false, fmt.Errorf("amend job: %w", err)
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// CompleteAmended implements storage.JobStore.
func (s *JobStore) CompleteAmended(ctx context.Context, id, resultID string, seq int64) (bool, error) {
	now := time.Now().UTC()
	res, err := s.db.ExecContext(ctx,
		"UPDATE jobs SET status = 'completed', result_id = $1, completed_at = $2, updated_at = $2, amendment = '' WHERE id = $3 AND amendment_seq = $4",
		resultID, now, id, seq)
	if err != nil {
		return false, fmt.Errorf("complete job: %w", err)
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// SetDedupKey implements storage.JobStore.
func (s *JobStore) SetDedupKey(ctx context.Context, id, dedupKey string) error {
	if _, err := s.db.ExecContext(ctx, "UPDATE jobs SET dedup_key = $1 WHERE id = $2", nullableText(dedupKey), id); err != nil {
		return fmt.Errorf("set dedup key: %w", err)
	}
	return nil
}

// ClearDedupKeys clears dedup_key, resubmit_key and the amendment on
// every job created before before.
func (s *JobStore) ClearDedupKeys(ctx context.Context, before time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE jobs SET dedup_key = NULL, resubmit_key = NULL, amendment = ''
		WHERE (dedup_key IS NOT NULL OR resubmit_key IS NOT NULL OR amendment <> '') AND created_at < $1`, before.UTC())
	if err != nil {
		return 0, fmt.Errorf("clear dedup keys: %w", err)
	}
	return res.RowsAffected()
}

// PendingCounts counts pending jobs admitted under scope, all of them,
// and those not due before now, in one scan of the pending rows.
func (s *JobStore) PendingCounts(ctx context.Context, scope string, now time.Time) (storage.PendingCounts, error) {
	var c storage.PendingCounts
	err := s.db.QueryRowContext(ctx,
		"SELECT COALESCE(SUM(CASE WHEN admission_scope = $1 THEN 1 ELSE 0 END), 0), COUNT(*), "+
			"COALESCE(SUM(CASE WHEN run_after > $2 THEN 1 ELSE 0 END), 0) FROM jobs WHERE status = 'pending'",
		scope, now.UnixMilli()).Scan(&c.InScope, &c.Total, &c.Waiting)
	if err != nil {
		return storage.PendingCounts{}, fmt.Errorf("count pending jobs: %w", err)
	}
	return c, nil
}

func nullableTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC()
}

// retryRefusal explains why Retry updated no row: the job is unknown
// (storage.ErrNotFound), is not failed, or is out of retries (both
// storage.ErrJobNotRetryable).
func (s *JobStore) retryRefusal(ctx context.Context, id string) error {
	j, err := s.Get(ctx, id)
	if err != nil || j == nil {
		return fmt.Errorf("job %s: %w", id, storage.ErrNotFound)
	}
	if j.Status != storage.JobFailed {
		return fmt.Errorf("job %s is %s: only failed jobs can be retried: %w", id, j.Status, storage.ErrJobNotRetryable)
	}
	return fmt.Errorf("job %s: max retries exceeded: %w", id, storage.ErrJobNotRetryable)
}

// requeueRefusal explains why Requeue updated no row: the job is gone,
// settled or claimed by another worker (storage.ErrClaimLost), or out of
// retries (storage.ErrJobNotRetryable).
func (s *JobStore) requeueRefusal(ctx context.Context, id, claim string) error {
	var status, held string
	var retries, max int
	err := s.db.QueryRowContext(ctx, "SELECT status, claim_token, retry_count, max_retries FROM jobs WHERE id = $1", id).
		Scan(&status, &held, &retries, &max)
	if err != nil || status != string(storage.JobRunning) || held != claim {
		return fmt.Errorf("job %s: %w", id, storage.ErrClaimLost)
	}
	return fmt.Errorf("job %s: max retries exceeded: %w", id, storage.ErrJobNotRetryable)
}

// encodeUserLLMTimeout is the user_llm_timeout column value: NULL (no
// override) for an unset timeout, else nanoseconds.
func encodeUserLLMTimeout(d time.Duration) any {
	if d <= 0 {
		return nil
	}
	return int64(d)
}

// decodeUserLLMTimeout reads user_llm_timeout; NULL or non-positive is
// no override.
func decodeUserLLMTimeout(n sql.NullInt64) time.Duration {
	if !n.Valid || n.Int64 <= 0 {
		return 0
	}
	return time.Duration(n.Int64)
}

// nullableMillis is a time column held as Unix milliseconds: NULL for
// nil.
func nullableMillis(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UnixMilli()
}

// millisTime reads a Unix-milliseconds column; NULL is nil.
func millisTime(n sql.NullInt64) *time.Time {
	if !n.Valid {
		return nil
	}
	t := time.UnixMilli(n.Int64).UTC()
	return &t
}

// nullableText is NULL for the empty string.
func nullableText(v string) any {
	if v == "" {
		return nil
	}
	return v
}

// Annotate sets the job's log line (its error column) without changing
// its state.
func (s *JobStore) Annotate(ctx context.Context, id, note string) error {
	if _, err := s.db.ExecContext(ctx, "UPDATE jobs SET error = $1 WHERE id = $2", note, id); err != nil {
		return fmt.Errorf("annotate job: %w", err)
	}
	return nil
}
