package service

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/admission"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func batchRows(t *testing.T, driver storage.StorageDriver) int {
	t.Helper()
	db, ok := driver.(interface{ DB() *sql.DB })
	require.True(t, ok, "driver exposes no database handle")
	var n int
	require.NoError(t, db.DB().QueryRow(`SELECT COUNT(*) FROM batches`).Scan(&n))
	return n
}

// RunBatchRefusedAtFirstRecord: a batch import refused at its first
// record answers the refusal and stores no batch row; a batch that
// admitted records is stored.
func RunBatchRefusedAtFirstRecord(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	driver := newDriver(t)
	clk := newAdmissionClock()
	svc := serviceOn(t, driver)
	svc.SetAdmissionClock(clk.Now)
	svc.Pipes.Upsert("batch.import", &pipeline.Pipeline{PipelineName: "batch.import"})
	ctx := ownerCtx()

	full, err := svc.CreateBatch(ctx, jsonlRecords(0, PerScopePerMinute), ImportFormatJSONL)
	require.NoError(t, err)
	assert.Equal(t, "completed", full.Status)
	assert.Equal(t, 1, batchRows(t, driver))

	_, err = svc.CreateBatch(ctx, jsonlRecords(1000, 5)+"not json\n", ImportFormatJSONL)
	rateLimited(t, err, admission.ScopePrincipal)
	assert.Equal(t, 1, batchRows(t, driver), "a batch refused at its first record leaves no row")
}

func TestBatchRefusedAtFirstRecord(t *testing.T) { RunBatchRefusedAtFirstRecord(t, sqliteDriver) }
