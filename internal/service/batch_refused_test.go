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

// RunBatchRowStoreFailure: when the batch row cannot be stored, the
// import fails before any record is enqueued: no job runs outside a
// batch the caller can look up.
func RunBatchRowStoreFailure(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	driver := newDriver(t)
	svc := serviceOn(t, driver)
	svc.Pipes.Upsert("batch.import", &pipeline.Pipeline{PipelineName: "batch.import"})
	db, ok := driver.(interface{ DB() *sql.DB })
	require.True(t, ok, "driver exposes no database handle")
	_, err := db.DB().Exec(`DROP TABLE batches`)
	require.NoError(t, err)

	_, err = svc.CreateBatch(ownerCtx(), jsonlRecords(0, 3), ImportFormatJSONL)
	require.ErrorContains(t, err, "create batch")
	assert.Equal(t, 0, jobTotal(t, svc), "no record is enqueued without its batch row")
}

func TestBatchRowStoreFailure(t *testing.T) { RunBatchRowStoreFailure(t, sqliteDriver) }
