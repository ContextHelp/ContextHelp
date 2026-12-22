package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	"github.com/ideacrafterslabs/ctxt/internal/keys"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// switchKeys is a key provider that is down while down is set (every
// key operation fails with keys.ErrUnavailable) and kp otherwise.
type switchKeys struct {
	keys.Provider
	down *atomic.Bool
}

func (s switchKeys) Current(ctx context.Context) (string, error) {
	if s.down.Load() {
		return "", keys.ErrUnavailable
	}
	return s.Provider.Current(ctx)
}

func (s switchKeys) Wrap(ctx context.Context, id string, m, aad []byte) ([]byte, string, error) {
	if s.down.Load() {
		return nil, "", keys.ErrUnavailable
	}
	return s.Provider.Wrap(ctx, id, m, aad)
}

func (s switchKeys) Unwrap(ctx context.Context, id string, w, aad []byte) ([]byte, error) {
	if s.down.Load() {
		return nil, keys.ErrUnavailable
	}
	return s.Provider.Unwrap(ctx, id, w, aad)
}

// withObligationTokenFlag registers --confirm-token on obligation apply,
// as kit's gate does in a real run. In-process runs bypass the gate.
func withObligationTokenFlag(t *testing.T) {
	t.Helper()
	if obligationApplyCmd.Flags().Lookup("confirm-token") == nil {
		obligationApplyCmd.Flags().String("confirm-token", "", "typed confirmation")
	}
}

// An erase obligation applied while the instance's key is down and a
// sealed page set note is stored is accepted and pending: 202, no
// receipt, exit 70 saying to run it again once the key is back, and the
// subject and the note untouched. The same command run again with the
// key erases both and prints the receipt; once more replays it. Both
// answers are recorded as fixtures of the obligation contract.
func TestObligationApply_ErasePendingThenApplied(t *testing.T) {
	withObligationTokenFlag(t)
	kp, err := keys.NewMemory("k1")
	require.NoError(t, err)
	var down atomic.Bool
	down.Store(true)
	db := setupTestDB(t, dpkmstest.WithKeyProvider(switchKeys{Provider: kp, down: &down}))
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	keyed := service.NewWithOptions(db.Driver, nil, nil, nil, "", nil, []service.Option{service.WithKeyProvider(kp)}, config.Config{})

	const page = "https://example.com/obligation-sealed"
	subj := page + storage.SelectionKeyMark + "h1"
	now := time.Now().UTC().Truncate(time.Second)
	o := storage.KnowledgeObject{
		ID: "o-obl-h1", Type: "note", RawContent: "quote h1", Source: page, SourceKey: subj,
		Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now,
	}
	storage.QuoteAnchor{Exact: "quote h1"}.SetOn(&o.Metadata)
	require.NoError(t, service.EncryptObject(ctx, kp, &o, "", nil))
	require.NoError(t, db.Driver.Objects().Create(ctx, &o))
	_, err = keyed.SetPageNote(ctx, page, "SEALED-OBLIGATION-CANARY", 0)
	require.NoError(t, err)

	doc := filepath.Join(t.TempDir(), "erase.json")
	body, err := json.Marshal(map[string]any{
		"id": "ob-cli-erase", "kind": "erase", "subjects": []string{subj}, "effective_at": "2026-12-18T09:00:00Z",
	})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(doc, body, 0o600))

	out, stderr, err := db.execIO(t, "", "obligation", "apply", doc, "--confirm-token=x", "--format", "json")
	require.Error(t, err, out+stderr)
	assert.Equal(t, output.ExitPrerequisite, exitOf(err), "%v", err)
	var e *output.Error
	require.ErrorAs(t, err, &e)
	assert.Contains(t, e.SuggestedFix, "run the same command with the same document again")
	assert.NotContains(t, out, "receipt")
	assert.NotContains(t, out+stderr, "CANARY")
	checkCLIFixture(t, "obligation-apply.cli-pending.json", out)
	_, err = db.Driver.Objects().Get(ctx, o.ID)
	require.NoError(t, err, "the subject is not erased")
	has, err := db.Driver.PageNotes().HasSealed(ctx)
	require.NoError(t, err)
	assert.True(t, has, "the sealed note is not touched")

	text, _, err := db.execIO(t, "", "obligation", "apply", doc, "--confirm-token=x")
	require.Error(t, err)
	assert.Contains(t, text, "Obligation ob-cli-erase accepted, not applied")

	down.Store(false)
	out, stderr, err = db.execIO(t, "", "obligation", "apply", doc, "--confirm-token=x", "--format", "json")
	require.NoError(t, err, out+stderr)
	checkCLIFixture(t, "obligation-apply.cli-applied.json", out)
	_, err = db.Driver.Objects().Get(ctx, o.ID)
	assert.True(t, errors.Is(err, storage.ErrNotFound), "the subject is erased")
	has, err = db.Driver.PageNotes().HasSealed(ctx)
	require.NoError(t, err)
	assert.False(t, has, "the sealed note is erased")

	text, stderr, err = db.execIO(t, "", "obligation", "apply", doc, "--confirm-token=x")
	require.NoError(t, err, text+stderr)
	assert.Contains(t, text, "Applied obligation ob-cli-erase: 1 object(s)")
	assert.Contains(t, text, "Receipt digest sha256:")
}

// A hold obligation from stdin places the hold; a refused document is a
// usage error naming the instance's code, and the same id with another
// body is a conflict (exit 4).
func TestObligationApply_HoldAndRefusals(t *testing.T) {
	withObligationTokenFlag(t)
	db := setupTestDB(t)
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	now := time.Now().UTC().Truncate(time.Second)
	require.NoError(t, db.Driver.Objects().Create(ctx, &storage.KnowledgeObject{
		ID: "o-obl-hold", Type: "note", RawContent: "held", SourceKey: "https://example.com/held",
		Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now,
	}))
	hold := `{"id":"ob-cli-hold","kind":"hold","hold":"lit-1","subjects":["https://example.com/held"],"effective_at":"2026-12-18T09:00:00Z"}`
	out, stderr, err := db.execIO(t, hold, "obligation", "apply", "-", "--confirm-token=x")
	require.NoError(t, err, out+stderr)
	assert.Contains(t, out, "Applied obligation ob-cli-hold: 1 object(s)")
	holds, err := db.Driver.Holds().ListActive(ctx, "o-obl-hold")
	require.NoError(t, err)
	assert.Len(t, holds, 1)

	_, _, err = db.execIO(t, `{"id":"ob-cli-hold","kind":"hold","hold":"lit-2","subjects":["https://example.com/held"],"effective_at":"2026-12-18T09:00:00Z"}`,
		"obligation", "apply", "-", "--confirm-token=x")
	require.Error(t, err)
	assert.Equal(t, output.ExitConflict, exitOf(err), "%v", err)
	assert.Contains(t, err.Error(), "id_reused")

	_, _, err = db.execIO(t, `{"id":"ob-bad","kind":"erase","subjects":[],"effective_at":"2026-12-18T09:00:00Z"}`,
		"obligation", "apply", "-", "--confirm-token=x")
	require.Error(t, err)
	assert.Equal(t, output.ExitUsage, exitOf(err), "%v", err)
	assert.Contains(t, err.Error(), "obligation_invalid")

	_, _, err = db.execIO(t, "not json", "obligation", "apply", "-", "--confirm-token=x")
	require.Error(t, err)
	assert.Equal(t, output.ExitUsage, exitOf(err), "%v", err)
}

// ctxt obligation apply erasing an access authority record is refused,
// not permitted (exit 5), not answered as a fault to retry, and nothing
// is erased: the plain subject named beside the record included.
func TestObligationApply_EraseOfAuthorityRecordRefused(t *testing.T) {
	withObligationTokenFlag(t)
	db := setupTestDB(t)
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	now := time.Now().UTC().Truncate(time.Second)
	for id, o := range map[string]storage.KnowledgeObject{
		"o-obl-plain":  {Type: "note", RawContent: "plain", SourceKey: "https://example.com/obl-plain"},
		"o-obl-record": {Type: "note", RawContent: "record", Source: "bos", SourceKey: "https://example.com/obl-record"},
	} {
		o.ID, o.Status, o.CreatedAt, o.UpdatedAt = id, storage.ObjectStatusActive, now, now
		require.NoError(t, db.Driver.Objects().Create(ctx, &o))
	}
	doc := `{"id":"ob-cli-record","kind":"erase","subjects":["https://example.com/obl-plain","https://example.com/obl-record"],"effective_at":"2026-12-18T09:00:00Z"}`
	out, stderr, err := db.execIO(t, doc, "obligation", "apply", "-", "--confirm-token=x")
	require.Error(t, err, out+stderr)
	assert.Equal(t, output.ExitUnauthorized, exitOf(err), "%v", err)
	assert.Contains(t, err.Error(), "not_permitted")
	for _, id := range []string{"o-obl-plain", "o-obl-record"} {
		_, gerr := db.Driver.Objects().Get(ctx, id)
		require.NoError(t, gerr, "%s: nothing erased", id)
	}
}
