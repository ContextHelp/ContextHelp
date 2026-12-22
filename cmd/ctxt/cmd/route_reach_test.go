package cmd

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/bosaccess"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// Commands against the in-process dpkms for routes no other command
// test reaches over the real API: each command runs once through its
// own route and the instance's answer is checked in the output.

// hold place, list and release over /holds.
func TestHoldCommands_AgainstInstance(t *testing.T) {
	db := setupTestDB(t)
	seedObj(t, db, &storage.KnowledgeObject{ID: "obj_held", Status: "active", RawContent: "kept for counsel", TextContent: "kept for counsel"})

	out, err := db.exec("hold", "place", "--object", "obj_held", "--hold-id", "lit-1", "--reason", "litigation hold")
	require.NoError(t, err, out)
	assert.Contains(t, out, "Placed hold lit-1 on 1 target(s)")

	out, err = db.exec("hold", "list")
	require.NoError(t, err, out)
	assert.Contains(t, out, "lit-1")
	assert.Contains(t, out, "object=obj_held")

	out, err = db.exec("hold", "release", "--hold-id", "lit-1", "--reason", "matter closed")
	require.NoError(t, err, out)
	assert.Contains(t, out, "Released 1 hold(s) for lit-1")

	out, err = db.exec("hold", "list")
	require.NoError(t, err, out)
	assert.Contains(t, out, "No active holds.")
}

// hold release names no source, so it acts as the operator. With an
// access authority bound, a hold under the authority's source is the
// authority's: the release is refused (exit 5) and the hold stays in
// force. With none bound, no obligation can release it, so the operator
// does.
func TestHoldRelease_AuthorityHold(t *testing.T) {
	for name, bound := range map[string]bool{"authority bound": true, "no authority bound": false} {
		t.Run(name, func(t *testing.T) {
			var opts []dpkmstest.Option
			if bound {
				peer, err := bosaccess.Open(bosaccess.DeclaredProfile("test"), &bosaccess.MemStore{}, nil)
				require.NoError(t, err)
				opts = append(opts, dpkmstest.WithAuthority(peer), dpkmstest.WithAuthorityBinding("prn_authority",
					"bos://core.business_scopes/business_scopes_00000000000000000000000001"))
			}
			db := setupTestDB(t, opts...)
			seedObj(t, db, &storage.KnowledgeObject{ID: "obj_bos_held", Status: "active", RawContent: "kept for counsel", TextContent: "kept for counsel"})
			ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
			_, err := db.Driver.Holds().Place(ctx, &storage.ObjectHold{
				ObjectID: "obj_bos_held", HoldID: "lit-bos", Source: "bos", Reason: "litigation", PlacedBy: "bos", PlacedAt: time.Now().UTC(),
			})
			require.NoError(t, err)

			out, err := db.exec("hold", "release", "--hold-id", "lit-bos", "--object", "obj_bos_held", "--reason", "matter closed")
			active, lerr := db.Driver.Holds().ListAllActive(ctx, storage.HoldFilter{HoldID: "lit-bos"})
			require.NoError(t, lerr)
			if !bound {
				require.NoError(t, err, out)
				assert.Contains(t, out, "Released 1 hold(s) for lit-bos")
				assert.Empty(t, active, "the operator released it")
				return
			}
			require.Error(t, err, out)
			assert.Equal(t, 5, ExitCodeFor(err), "a refused release exits 5: %v", err)
			assert.Len(t, active, 1, "the authority's hold stays in force")
		})
	}
}

// The CLI cannot store or change an object labelled as an access
// authority record: analyze under an authority address exits 5 and
// stores nothing; expire set and remind set on an authority record exit
// 5 and leave it unchanged.
func TestAuthorityLabel_RefusedFromTheCLI(t *testing.T) {
	db := setupTestDB(t)
	seedObj(t, db, &storage.KnowledgeObject{ID: "obj_bos_record", Status: "active", RawContent: "engagement letter",
		TextContent: "engagement letter", Source: "bos", SourceKey: "bos://core.documents/doc_cli"})

	out, err := db.exec("analyze", "forged record", "--raw", "--source-key", "bos://core.documents/doc_forged")
	require.Error(t, err, out)
	assert.Equal(t, 5, ExitCodeFor(err), "a refused analyze exits 5: %v", err)
	forged, err := db.Driver.Objects().GetBySourceKey(context.Background(), "bos://core.documents/doc_forged", "")
	require.NoError(t, err)
	assert.Nil(t, forged, "nothing stored")

	out, err = db.exec("expire", "set", "obj_bos_record", "7d")
	require.Error(t, err, out)
	assert.Equal(t, 5, ExitCodeFor(err), "a refused change exits 5: %v", err)
	obj, err := db.Driver.Objects().Get(context.Background(), "obj_bos_record")
	require.NoError(t, err)
	assert.Nil(t, obj.ExpiresAt, "the record is unchanged")

	out, err = db.exec("remind", "set", "obj_bos_record", "tomorrow")
	require.Error(t, err, out)
	assert.Equal(t, 5, ExitCodeFor(err), "a refused local change exits 5: %v", err)
	obj, err = db.Driver.Objects().Get(context.Background(), "obj_bos_record")
	require.NoError(t, err)
	assert.Nil(t, obj.RemindAt, "no reminder set")
}

// ctxt delete --source-key on an authority record's address is refused
// (exit 5): only the authority erases its records, through its
// obligations. Nothing is erased and no tombstone is written.
func TestAuthorityRecordErasure_RefusedFromTheCLI(t *testing.T) {
	withTokenFlag(t)
	db := setupTestDB(t)
	seedObj(t, db, &storage.KnowledgeObject{ID: "obj_bos_erase", Status: "active", RawContent: "engagement letter",
		TextContent: "engagement letter", Source: "bos", SourceKey: "bos://core.documents/doc_erase"})

	out, err := db.exec("delete", "--confirm-token="+deleteToken(), "--source-key", "bos://core.documents/doc_erase", "--tombstone")
	require.Error(t, err, out)
	assert.Equal(t, 5, ExitCodeFor(err), "a refused erasure exits 5: %v", err)
	_, err = db.Driver.Objects().Get(context.Background(), "obj_bos_erase")
	require.NoError(t, err, "the record is not erased")
	erased, err := db.Driver.Tombstones().Exists(context.Background(), "bos://core.documents/doc_erase")
	require.NoError(t, err)
	assert.False(t, erased, "no tombstone written")
}

// ctxt delete on an access authority record is a change only the
// authority makes: --id exits 5 with a hold and without one, with an
// authority bound and with none, and the record is kept. A filter delete
// that matches a record deletes every other match, before and after it,
// keeps the record and exits 5.
func TestAuthorityRecordDelete_RefusedFromTheCLI(t *testing.T) {
	for name, bound := range map[string]bool{"authority bound": true, "no authority bound": false} {
		t.Run(name, func(t *testing.T) {
			withTokenFlag(t)
			var opts []dpkmstest.Option
			if bound {
				peer, err := bosaccess.Open(bosaccess.DeclaredProfile("test"), &bosaccess.MemStore{}, nil)
				require.NoError(t, err)
				opts = append(opts, dpkmstest.WithAuthority(peer), dpkmstest.WithAuthorityBinding("prn_authority",
					"bos://core.business_scopes/business_scopes_00000000000000000000000001"))
			}
			db := setupTestDB(t, opts...)
			ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
			// The record sits between two plain matches by id and by
			// creation time, so whichever order the listing takes, a plain
			// match follows the record's refusal.
			seedObj(t, db, &storage.KnowledgeObject{ID: "obj_a_plain", Status: "active", RawContent: "a note",
				TextContent: "a note", Tags: []storage.Tag{{Label: "tmp"}}, CreatedAt: cmdSeedTime, UpdatedAt: cmdSeedTime})
			seedObj(t, db, &storage.KnowledgeObject{ID: "obj_bos_del", Status: "active", RawContent: "engagement letter",
				TextContent: "engagement letter", Source: "bos", SourceKey: "bos://core.documents/doc_del", Tags: []storage.Tag{{Label: "tmp"}},
				CreatedAt: cmdSeedTime.Add(time.Hour), UpdatedAt: cmdSeedTime.Add(time.Hour)})
			seedObj(t, db, &storage.KnowledgeObject{ID: "obj_z_plain", Status: "active", RawContent: "another note",
				TextContent: "another note", Tags: []storage.Tag{{Label: "tmp"}}, CreatedAt: cmdSeedTime.Add(2 * time.Hour), UpdatedAt: cmdSeedTime.Add(2 * time.Hour)})

			out, err := db.exec("delete", "--confirm-token="+deleteToken(), "--id", "obj_bos_del")
			require.Error(t, err, out)
			assert.Equal(t, 5, ExitCodeFor(err), "a refused delete exits 5: %v", err)

			_, err = db.Driver.Holds().Place(ctx, &storage.ObjectHold{
				ObjectID: "obj_bos_del", HoldID: "review", Source: "operator", Reason: "review", PlacedBy: "operator", PlacedAt: time.Now().UTC(),
			})
			require.NoError(t, err)
			out, err = db.exec("delete", "--confirm-token="+deleteToken(), "--id", "obj_bos_del")
			require.Error(t, err, out)
			assert.Equal(t, 5, ExitCodeFor(err), "refused as the authority's record, hold or no hold: %v", err)
			released, err := db.Driver.Holds().Release(ctx, "obj_bos_del", "operator", "review", "operator", "done", time.Now().UTC())
			require.NoError(t, err)
			require.True(t, released)

			out, err = db.exec("delete", "--confirm-token="+deleteToken(), "--tagged", "tmp")
			require.Error(t, err, out)
			assert.Equal(t, 5, ExitCodeFor(err), "a filter delete that met a record exits 5: %v", err)
			assert.Contains(t, out, "2 objects deleted")
			for _, id := range []string{"obj_a_plain", "obj_z_plain"} {
				_, err = db.Driver.Objects().Get(ctx, id)
				require.ErrorIs(t, err, storage.ErrNotFound, id+": every plain match is deleted")
			}
			_, err = db.Driver.Objects().Get(ctx, "obj_bos_del")
			require.NoError(t, err, "the record is kept")
		})
	}
}

// expire set and clear over /objects/{id}/expiry.
func TestExpireCommands_AgainstInstance(t *testing.T) {
	db := setupTestDB(t)
	seedObj(t, db, &storage.KnowledgeObject{ID: "obj_ttl", Status: "active", RawContent: "gone soon", TextContent: "gone soon"})

	out, err := db.exec("expire", "set", "obj_ttl", "7d")
	require.NoError(t, err, out)
	assert.Contains(t, out, "Expiry set for obj_ttl at ")
	obj, err := db.Driver.Objects().Get(context.Background(), "obj_ttl")
	require.NoError(t, err)
	assert.NotNil(t, obj.ExpiresAt, "expiry stored")

	out, err = db.exec("expire", "clear", "obj_ttl")
	require.NoError(t, err, out)
	assert.Contains(t, out, "Expiry cleared for obj_ttl")
	obj, err = db.Driver.Objects().Get(context.Background(), "obj_ttl")
	require.NoError(t, err)
	assert.Nil(t, obj.ExpiresAt, "expiry cleared")
}

// feed add, sync and delete over /feeds. Sync only enqueues a job: no
// worker runs in the fixture, so nothing is fetched.
func TestFeedCommands_AgainstInstance(t *testing.T) {
	db := setupTestDB(t)

	out, err := db.exec("feed", "add", "https://example.com/feed.xml")
	require.NoError(t, err, out)
	feedID := ""
	for _, line := range strings.Split(out, "\n") {
		if v, ok := strings.CutPrefix(line, "Feed ID: "); ok {
			feedID = strings.TrimSpace(v)
		}
	}
	require.NotEmpty(t, feedID, "add printed no feed id: %s", out)

	out, err = db.exec("feed", "sync", feedID)
	require.NoError(t, err, out)
	assert.Contains(t, out, "Sync job: ")

	out, err = db.exec("feed", "sync", "--all")
	require.NoError(t, err, out)
	assert.Contains(t, out, "Sync job: ")

	out, err = db.exec("feed", "delete", feedID)
	require.NoError(t, err, out)
	assert.Contains(t, out, "Feed "+feedID+" removed")
}

// import batch and import batch status over /import.
func TestImportBatchCommands_AgainstInstance(t *testing.T) {
	db := setupTestDB(t)
	file := filepath.Join(t.TempDir(), "notes.jsonl")
	require.NoError(t, os.WriteFile(file, []byte(`{"content":"first imported note"}`+"\n"+`{"content":"second imported note"}`+"\n"), 0o600))

	out, err := db.exec("import", "batch", "--file", file)
	require.NoError(t, err, out)
	batchID := ""
	for _, line := range strings.Split(out, "\n") {
		if v, ok := strings.CutPrefix(line, "Batch ID: "); ok {
			batchID = strings.TrimSpace(v)
		}
	}
	require.NotEmpty(t, batchID, "import printed no batch id: %s", out)

	out, err = db.exec("import", "batch", "status", batchID)
	require.NoError(t, err, out)
	assert.Regexp(t, `Total:\s+2`, out, "status reports the batch's two records")
}

// capture --inbox over POST /inbox: the object waits in the inbox.
func TestCaptureInbox_AgainstInstance(t *testing.T) {
	db := setupTestDB(t)
	out, err := db.exec("capture", "an idea to triage later", "--inbox")
	require.NoError(t, err, out)
	assert.Contains(t, out, "Inbox object: ")
	id := strings.TrimSpace(strings.SplitN(strings.SplitN(out, "Inbox object: ", 2)[1], "\n", 2)[0])
	obj, err := db.Driver.Objects().Get(context.Background(), id)
	require.NoError(t, err)
	assert.Equal(t, "inbox", obj.Status)
}

// ui open --no-browser mints a sign-in code over POST /ui/login-codes.
func TestUIOpen_AgainstInstance(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	swapUISeams(t, &fakeOpener{}, func(io.Writer) bool { return false })
	out, err := db.exec("ui", "open", "--no-browser")
	require.NoError(t, err, out)
	assert.Contains(t, out, db.Server.URL+"/ui/auth#code=")
}

// principal identity add and remove (owner, for another principal), and
// auth identity remove (the principal, for its own identity).
func TestIdentityCommands_AgainstInstance(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	reader := db.Server.Principal(dpkmstest.RoleReader)

	add := func(subject string) string {
		t.Helper()
		out, err := db.exec("principal", "identity", "add", reader, "--method", "oidc",
			"--issuer", "https://login.example.com", "--subject", subject)
		require.NoError(t, err, out)
		id := strings.TrimSpace(firstLine(out))
		require.True(t, strings.HasPrefix(id, "idn_"), "add printed %q, want the identity id first", out)
		return id
	}
	first, second := add("reader-sub-1"), add("reader-sub-2")

	out, err := db.exec("principal", "identity", "remove", reader, first)
	require.NoError(t, err, out)
	assert.Contains(t, out, first)

	db.useRole(t, dpkmstest.RoleReader)
	out, err = db.exec("auth", "identity", "remove", second)
	require.NoError(t, err, out)
	assert.Contains(t, out, "Removed identity "+second+".")

	idns, err := db.Driver.Auth().Identities().ListByPrincipal(context.Background(), reader)
	require.NoError(t, err)
	for _, idn := range idns {
		if idn.ID == first || idn.ID == second {
			assert.NotNil(t, idn.RevokedAt, "identity %s still active", idn.ID)
		}
	}
}

// auth session end over DELETE /self/sessions/{session}: the reader
// ends its own browser session.
func TestAuthSessionEnd_AgainstInstance(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	reader := db.Server.Principal(dpkmstest.RoleReader)
	idns, err := db.Driver.Auth().Identities().ListByPrincipal(context.Background(), reader)
	require.NoError(t, err)
	require.NotEmpty(t, idns)
	minted, err := db.Server.Stack.UISessions.MintFor(context.Background(), reader, idns[0].ID, authn.ClientInfo{})
	require.NoError(t, err)

	db.useRole(t, dpkmstest.RoleReader)
	out, err := db.exec("auth", "session", "end", minted.Session.ID)
	require.NoError(t, err, out)
	assert.Contains(t, out, "Ended session "+minted.Session.ID+".")

	out, err = db.exec("auth", "session", "list", "--format", "json")
	require.NoError(t, err, out)
	assert.NotContains(t, out, minted.Session.ID, "ended session still listed as active")
}

// approval reject (the owner) and approval withdraw (the requester),
// each on a steward request the requester filed.
func TestApprovalRejectAndWithdraw_AgainstInstance(t *testing.T) {
	db, requesterKey := stewardDB(t)
	file := func() string {
		t.Helper()
		db.useToken(t, requesterKey)
		out, err := db.exec("steward", "request", "--steward", cliSteward, "--scope", scopeFile(t),
			"--expires", "7d", "--reason", cliReason)
		require.NoError(t, err, out)
		id := strings.TrimSpace(firstLine(out))
		require.True(t, strings.HasPrefix(id, "apr_"), "request printed %q", out)
		return id
	}
	rejected, withdrawn := file(), file()

	db.useRole(t, dpkmstest.RoleAdmin)
	out, err := db.exec("approval", "show", rejected, "--format", "json")
	require.NoError(t, err, out)
	var shown approvalReply
	require.NoError(t, json.Unmarshal([]byte(out), &shown), out)
	out, err = db.exec("approval", "reject", rejected, "--digest", shown.PayloadDigest, "--note", "wrong matter", "--format", "json")
	require.NoError(t, err, out)
	var decided approvalReply
	require.NoError(t, json.Unmarshal([]byte(out), &decided), out)
	assert.Equal(t, "rejected", decided.State)

	db.useToken(t, requesterKey)
	out, err = db.exec("approval", "withdraw", withdrawn)
	require.NoError(t, err, out)
	assert.Contains(t, out, "Withdrew approval request "+withdrawn+".")
}

// import slack --server-dir starts one importer run on the server: one
// importer:slack job, admitted under the owner, whose ID is the run ID.
func TestImportSlackServerDir_AgainstInstance(t *testing.T) {
	db := setupTestDB(t)
	dir := writeSlackExport(t)

	out, err := db.exec("import", "slack", "--server-dir", dir, "--dry-run")
	require.NoError(t, err, out)
	assert.Contains(t, out, "Dry run: the server would start a slack run")

	out, err = db.exec("import", "slack", "--server-dir", dir, "--channel", "general")
	require.NoError(t, err, out)
	runID := ""
	for _, line := range strings.Split(out, "\n") {
		if v, ok := strings.CutPrefix(line, "Import run: "); ok {
			runID = strings.Fields(v)[0]
		}
	}
	require.NotEmpty(t, runID, "no run printed: %s", out)
	job, err := db.Driver.Jobs().Get(context.Background(), runID)
	require.NoError(t, err)
	assert.Equal(t, "importer:slack", job.Type)
	assert.Equal(t, "owner", job.AdmissionScope)
	assert.Contains(t, job.Payload, `"slack_export_dir":"`+dir+`"`)
	assert.Contains(t, job.Payload, `"slack_channel_filter":["general"]`)
}

// import discord --server-file starts one importer run on the server.
func TestImportDiscordServerFile_AgainstInstance(t *testing.T) {
	db := setupTestDB(t)
	file := writeDiscordExport(t)
	out, err := db.exec("import", "discord", "--server-file", file, "--max-items", "5")
	require.NoError(t, err, out)
	require.Contains(t, out, "Import run: ")
	runID := strings.Fields(strings.SplitN(out[strings.Index(out, "Import run: ")+len("Import run: "):], "\n", 2)[0])[0]
	job, err := db.Driver.Jobs().Get(context.Background(), runID)
	require.NoError(t, err)
	assert.Equal(t, "importer:discord", job.Type)
	assert.Equal(t, "owner", job.AdmissionScope)
	assert.Contains(t, job.Payload, `"discord_max_items":5`)
}

// import dropbox has no server-run mode: the token would be stored in
// the run's job, so the flag is refused and no importer job is created.
func TestImportDropboxHasNoServerRun_AgainstInstance(t *testing.T) {
	db := setupTestDB(t)
	out, err := db.exec("import", "dropbox", "--access-token", "dbx-test", "--path", "/docs", "--server-run")
	require.Error(t, err, out)
	assert.Contains(t, err.Error(), "unknown flag: --server-run")
	jobs, _, err := db.Driver.Jobs().List(context.Background(), storage.JobFilter{})
	require.NoError(t, err)
	for _, j := range jobs {
		assert.NotEqual(t, "importer:dropbox", j.Type)
	}
}
