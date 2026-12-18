package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/sharing/sharingtest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// A restricted principal that sees every field of a note, under a
// policy that masks e-mail addresses: its copy of a note is rendered
// with the address masked, and without the owner-private and sealing
// fields.
const (
	rwViewer = "prn_rw_viewer"
	rwEmail  = "ada@example.com"
	rwBody   = "write to " + rwEmail + " about the otters"
	rwQuote  = "mail " + rwEmail
)

// rwSeed stores the note id carrying the address in its content, text,
// summaries and highlight quote, sealed under a scope the address is
// not in (so its text stays readable), with a keyed content hash; and
// grants rwViewer every field of a note with e-mail masked.
func rwSeed(t *testing.T, drv storage.StorageDriver, id string) *storage.KnowledgeObject {
	t.Helper()
	at := time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)
	o := &storage.KnowledgeObject{
		ID: id, Type: "note", RawContent: rwBody, TextContent: rwBody,
		Summaries: []string{"reach " + rwEmail, "second summary " + rwEmail},
		Source:    "https://example.com/otters", SourceKey: "sk-" + id,
		ContentHash: "hmac-sha256:k1:" + id, Encrypted: true, EncryptScope: "phone",
		Status: storage.ObjectStatusActive, InboxNote: "owner note on " + id,
		CreatedAt: at, UpdatedAt: at,
	}
	storage.QuoteAnchor{Exact: rwQuote, Prefix: "before ", Suffix: " after"}.SetOn(&o.Metadata)
	require.NoError(t, drv.Objects().Create(ownerCtx(), o))
	sharingtest.EnsurePrincipal(t, drv, rwViewer, storage.PrincipalKindPerson, authn.RoleReader)
	sharingtest.Grant(t, drv, sharing.Policy{
		Name: "rw-notes", Data: "type==note",
		Fields: map[string][]string{"note": {sharing.FieldAll}},
		Redact: sharing.Redact{Mask: []string{"email"}},
	}, rwViewer)
	stored, err := drv.Objects().Get(ownerCtx(), id)
	require.NoError(t, err)
	return stored
}

func rwViewerCtx(t *testing.T, drv storage.StorageDriver) context.Context {
	t.Helper()
	v, err := sharing.CompileFor(context.Background(), drv.Sharing(), rwViewer, "", time.Now())
	require.NoError(t, err)
	return sharing.WithViewer(context.Background(), v)
}

// assertRowKept checks that what the restricted write did not set is
// still the stored row's: the unmasked text, summaries and quote, the
// owner's note, the sealing fields and the content hash.
func assertRowKept(t *testing.T, drv storage.StorageDriver, before *storage.KnowledgeObject) {
	t.Helper()
	after, err := drv.Objects().Get(ownerCtx(), before.ID)
	require.NoError(t, err)
	assert.Equal(t, before.RawContent, after.RawContent)
	assert.Equal(t, before.TextContent, after.TextContent)
	assert.Equal(t, before.Summaries, after.Summaries)
	assert.Equal(t, before.Source, after.Source)
	assert.Equal(t, before.SourceKey, after.SourceKey)
	a, ok := storage.AnchorOf(after.Metadata)
	require.True(t, ok, "the anchor is gone")
	assert.Equal(t, rwQuote, a.Exact)
	assert.Equal(t, before.InboxNote, after.InboxNote)
	assert.True(t, after.Encrypted, "encrypted dropped")
	assert.Equal(t, before.EncryptScope, after.EncryptScope)
	assert.Equal(t, before.ContentHash, after.ContentHash)
}

// RunRestrictedPatchKeepsRow: a restricted principal's tag and subtype
// edit under a masking policy lands on the stored row; the masked copy
// it reads is not written back.
func RunRestrictedPatchKeepsRow(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	drv := newDriver(t)
	svc := serviceOn(t, drv)
	before := rwSeed(t, drv, "rw-patch")
	ctx := rwViewerCtx(t, drv)

	got, err := svc.PatchObject(ctx, "rw-patch", ObjectPatch{Tags: &[]string{"shared"}, Subtype: strPtr("quote")})
	require.NoError(t, err)
	assert.NotContains(t, got.RawContent, rwEmail, "the caller's answer stays masked")

	assertRowKept(t, drv, before)
	after, err := drv.Objects().Get(ownerCtx(), "rw-patch")
	require.NoError(t, err)
	assert.Equal(t, "quote", after.Subtype)
	assert.Equal(t, []string{"shared"}, labels(after.Tags))
}

func TestRestrictedPatchKeepsRow(t *testing.T) { RunRestrictedPatchKeepsRow(t, sqliteDriver) }

// RunRestrictedKeepBodyKeepsRow: a restricted principal re-sending the
// stored body with a hint keeps the body; the hint lands on the stored
// row, and the masked copy it reads is neither judged as the body nor
// written back.
func RunRestrictedKeepBodyKeepsRow(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	drv := newDriver(t)
	svc := serviceOn(t, drv)
	before := rwSeed(t, drv, "rw-keep")

	out, err := svc.ReplaceBody(rwViewerCtx(t, drv), "rw-keep", storageutil.BodyReplacement{
		Content: rwBody, Raw: true,
		Submission: storageutil.Submission{Note: "viewer note", Hints: []storage.Tag{{Label: "later", Source: "user"}}},
	})
	require.NoError(t, err)
	assert.Equal(t, storageutil.BodyKept, out)

	assertRowKept(t, drv, before)
	after, err := drv.Objects().Get(ownerCtx(), "rw-keep")
	require.NoError(t, err)
	assert.Contains(t, labels(after.Tags), "later")
	assert.Equal(t, before.ReinforcementCount+1, after.ReinforcementCount)
}

// RunRestrictedUpdateStoredKeepsRow: a restricted principal's keyed job
// naming a note it sees updates it by key through the worker; its hint
// lands on the stored row, and the masked copy the job scope reads is
// not written back.
func RunRestrictedUpdateStoredKeepsRow(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	e, drain, _ := rsWorkerEnv(t, newDriver(t))
	before := rwSeed(t, e.drv, "rw-key")
	now := time.Now().UTC()
	job := &storage.Job{
		ID: "rw-key-job", Type: "ingest:text", Payload: rwBody, Pipeline: "text.short",
		UserSourceKey: before.SourceKey, UserPrincipal: rwViewer, UserNote: "viewer note",
		UserHints: []string{"later"}, Status: storage.JobPending, MaxRetries: 3, CreatedAt: now, UpdatedAt: now,
	}
	require.NoError(t, e.drv.Jobs().Create(context.Background(), job))
	done := drain(job.ID)
	assert.Equal(t, "rw-key", done.ResultID)

	assertRowKept(t, e.drv, before)
	after, err := e.drv.Objects().Get(ownerCtx(), "rw-key")
	require.NoError(t, err)
	assert.Contains(t, labels(after.Tags), "later")
}

func TestRestrictedKeepBodyKeepsRow(t *testing.T) { RunRestrictedKeepBodyKeepsRow(t, sqliteDriver) }
func TestRestrictedUpdateStoredKeepsRow(t *testing.T) {
	RunRestrictedUpdateStoredKeepsRow(t, sqliteDriver)
}
