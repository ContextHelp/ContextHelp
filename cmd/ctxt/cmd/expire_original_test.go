package cmd

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
)

// expire set says that a selective expiry can delete the original file,
// without asking anything.
func TestExpireSet_WarnsOfOriginalDeletion(t *testing.T) {
	db := setupTestDB(t)
	obj := &storage.KnowledgeObject{ID: "obj_scan", Status: "active", RawContent: "text", TextContent: "text"}
	require.NoError(t, blob.AttachOriginal(obj, blob.DescribeOriginal(nil, "bytes", "image/png", "a.png"), ""))
	seedObj(t, db, obj)

	out, err := db.exec("expire", "set", "obj_scan", "7d", "--scope", "emails")
	require.NoError(t, err, out)
	assert.Contains(t, out, "Warning: ")
	assert.Contains(t, out, "original file")

	out, err = db.exec("expire", "set", "obj_scan", "7d", "--scope", "")
	require.NoError(t, err, out)
	assert.NotContains(t, out, "Warning: ")
}

// Every command that sets a selective expiry says so in its help.
func TestExpiryScopeHelp_NamesOriginalDeletion(t *testing.T) {
	for _, args := range [][]string{
		{"expire", "set"}, {"capture"}, {"watch", "start"}, {"capture", "page"},
	} {
		out, err := executeCommand(append(args, "--help")...)
		require.NoError(t, err, out)
		assert.Contains(t, out, "original file", "%v", args)
	}
}
