package cmd

import (
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/expiry"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// Every command that takes an expiry scope refuses it before anything is
// sent, and says in its help that it is switched off.
func TestPartialExpiry_RefusedByEveryCommand(t *testing.T) {
	db := setupTestDB(t)
	seedObj(t, db, &storage.KnowledgeObject{ID: "obj_1", Status: "active", RawContent: "text", TextContent: "text"})

	for _, args := range [][]string{
		{"expire", "set", "obj_1", "7d", "--scope", "emails"},
		{"capture", "a note", "--ttl", "7d", "--expires-scope", "emails"},
		{"capture", "page", "https://example.com/a", "--expires", "7d", "--expires-scope", "emails"},
		{"watch", "start", t.TempDir(), "--ttl", "7d", "--expires-scope", "emails"},
	} {
		_, err := db.exec(args...)
		require.ErrorContains(t, err, expiry.ErrPartialOff.Error(), "%v", args)
	}
	// The server refuses it as well: capture must not get that far.
	local := &cobra.Command{}
	local.Flags().String("expires", "", "")
	local.Flags().String("ttl", "7d", "")
	local.Flags().String("expires-scope", "emails", "")
	_, _, err := resolveCaptureExpiry(local, time.Now())
	require.ErrorIs(t, err, expiry.ErrPartialOff)

	out, err := db.exec("expire", "set", "obj_1", "7d")
	require.NoError(t, err, out)
	assert.Contains(t, out, "Expiry set for obj_1")

	for _, args := range [][]string{
		{"expire", "set"}, {"capture"}, {"watch", "start"}, {"capture", "page"},
	} {
		out, err := executeCommand(append(args, "--help")...)
		require.NoError(t, err, out)
		assert.Contains(t, out, "switched off", "%v", args)
	}
}
