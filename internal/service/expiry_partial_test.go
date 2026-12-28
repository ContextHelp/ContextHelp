package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/expiry"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
)

// No way of setting an expiry takes one that covers part of an object, and
// a refused one stores nothing.
func TestPartialExpiry_Refused(t *testing.T) {
	svc, drv, _ := newEraseTestService(t)
	ctx, exp := ownerCtx(), time.Now().UTC().Add(time.Hour)
	mustCreateExpiryObj(t, drv, &storage.KnowledgeObject{ID: "doc", Type: "note", RawContent: "x",
		Status: storage.ObjectStatusActive, CreatedAt: exp, UpdatedAt: exp})

	for name, set := range map[string]func() error{
		"raw capture": func() error {
			_, err := svc.Analyze(ctx, AnalyzeRequest{Content: "a", Type: "text", Raw: true, ExpiresAt: &exp, ExpiryScope: "PII"})
			return err
		},
		"capture": func() error {
			_, err := svc.Analyze(ctx, AnalyzeRequest{Content: "b", Type: "text", ExpiresAt: &exp, ExpiryScope: "PII"})
			return err
		},
		"scope without a date": func() error {
			_, err := svc.Analyze(ctx, AnalyzeRequest{Content: "c", Type: "text", ExpiryScope: "PII"})
			return err
		},
		"inbox": func() error {
			_, err := svc.CaptureToInbox(ctx, InboxCaptureRequest{Content: "d", Type: "text", ExpiresAt: &exp, ExpiryScope: "PII"})
			return err
		},
		"existing object": func() error { return svc.SetObjectExpiry(ctx, "doc", exp, " raw content ") },
	} {
		err := set()
		require.ErrorIs(t, err, expiry.ErrPartialOff, name)
		require.ErrorIs(t, err, ErrInvalidSubmission, name)
	}
	objs, _, err := drv.Objects().List(ctx, storage.ObjectFilter{Limit: 10})
	require.NoError(t, err)
	require.Len(t, objs, 1)
	assert.Nil(t, objs[0].ExpiresAt)
	require.NoError(t, svc.SetObjectExpiry(ctx, "doc", exp, " "))
}

// An expiry of part of an object stored earlier, or synced from elsewhere,
// changes nothing of it: not redacted, not erased, and counted each time.
func TestSweepExpired_PartialExpiryLeavesTheObjectWhole(t *testing.T) {
	svc, drv, _ := newEraseTestService(t)
	ctx, now := ownerCtx(), time.Now().UTC().Truncate(time.Second)
	past := now.Add(-time.Hour)
	for id, scope := range map[string]string{"emails": "emails", "raw": "raw content", "words": "the salary part", "whole": ""} {
		mustCreateExpiryObj(t, drv, &storage.KnowledgeObject{ID: id, Type: "note", RawContent: "mail bob@example.com " + id,
			Summaries: []string{"about bob@example.com"}, Status: storage.ObjectStatusActive,
			ExpiresAt: &past, ExpiryScope: scope, CreatedAt: past, UpdatedAt: past})
	}
	before, err := drv.Objects().Get(ctx, "raw")
	require.NoError(t, err)
	for range 2 {
		res, err := svc.SweepExpired(ctx, now, 100)
		require.NoError(t, err)
		assert.Equal(t, 3, res.PartialLeft)
		assert.Empty(t, res.RedactedIDs)
		assert.Zero(t, res.Errors)
	}
	after, err := drv.Objects().Get(ctx, "raw")
	require.NoError(t, err)
	assert.Equal(t, before, after)
	_, err = drv.Objects().Get(ctx, "whole")
	require.ErrorIs(t, err, storage.ErrNotFound)
}

// Where partial expiry is on, setting one that can reach the content of an
// object with an original warns that the file goes too.
func TestExpiryScopeWarning(t *testing.T) {
	svc, drv, _ := newEraseTestService(t)
	ctx, now := ownerCtx(), time.Now().UTC()
	obj := &storage.KnowledgeObject{ID: "scan", Type: "image", Status: storage.ObjectStatusActive, RawContent: "text", CreatedAt: now, UpdatedAt: now}
	require.NoError(t, blob.AttachOriginal(obj, blob.DescribeOriginal(nil, "bytes", "image/png", "a.png"), ""))
	mustCreateExpiryObj(t, drv, obj)
	mustCreateExpiryObj(t, drv, &storage.KnowledgeObject{ID: "note", Type: "note", RawContent: "x", Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now})
	for scope, warned := range map[string]bool{"emails": true, "raw content": true, "salary figures": true, "metadata": false, "inbox note": false, "": false} {
		assert.Equal(t, warned, svc.ExpiryScopeWarning(ctx, "scan", scope) != "", scope)
		assert.Empty(t, svc.ExpiryScopeWarning(ctx, "note", scope), scope)
	}
}
