package service

import (
	"context"
	"fmt"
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

const (
	hhWriter = "prn_hh_writer"
	hhHeld   = "content an object the writer cannot see already holds"
	hhFresh  = "content no object holds yet"
)

// RunRepeatOfHiddenHeldContent: a restricted writer re-sending content
// an object it cannot see holds gets what re-sending fresh content gets:
// its first capture stores an object of its own, the repeat reinforces
// that object (same ID, count 2). The hidden object is not touched.
func RunRepeatOfHiddenHeldContent(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	e, drain, _ := rsWorkerEnv(t, newDriver(t))
	sharingtest.EnsurePrincipal(t, e.drv, hhWriter, storage.PrincipalKindPerson, authn.RoleWriter)
	sharingtest.Grant(t, e.drv, sharing.Policy{Name: "hh-not-contacts", Data: "type!=contact"}, hhWriter)
	now := time.Now().UTC()
	require.NoError(t, e.drv.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
		ID: "hh-hidden", Type: "contact", RawContent: hhHeld, TextContent: hhHeld,
		ContentHash: storageutil.DraftContentHash(hhHeld, "", nil),
		Status:      storage.ObjectStatusActive, ReinforcementCount: 1, CreatedAt: now, UpdatedAt: now,
	}))
	hidden := e.object("hh-hidden")

	n := 0
	send := func(content string) *storage.KnowledgeObject {
		t.Helper()
		n++
		job := &storage.Job{
			ID: fmt.Sprintf("hh-%d", n), Type: "ingest:text", Payload: content, Pipeline: "text.short",
			UserPrincipal: hhWriter, Status: storage.JobPending, MaxRetries: 3, CreatedAt: now, UpdatedAt: now,
		}
		require.NoError(t, e.drv.Jobs().Create(context.Background(), job))
		return e.object(drain(job.ID).ResultID)
	}
	outcome := func(content string) (sameID bool, count int) {
		first := send(content)
		again := send(content)
		return first.ID == again.ID, again.ReinforcementCount
	}

	freshSame, freshCount := outcome(hhFresh)
	require.True(t, freshSame, "fixture: a repeat of fresh content reinforces")
	heldSame, heldCount := outcome(hhHeld)
	assert.Equal(t, freshSame, heldSame, "the repeat's object tells the hidden object exists")
	assert.Equal(t, freshCount, heldCount, "the repeat's count tells the hidden object exists")

	after := e.object("hh-hidden")
	assert.Equal(t, hidden.ChangeSeq, after.ChangeSeq, "the hidden object was written")
	assert.Equal(t, hidden.ContentHash, after.ContentHash)
}

func TestRepeatOfHiddenHeldContent(t *testing.T) {
	RunRepeatOfHiddenHeldContent(t, sqliteDriver)
}
