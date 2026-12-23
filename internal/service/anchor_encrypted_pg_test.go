//go:build integration

package service

// The service scenarios that need Postgres parity, each on a throwaway
// database. Reads the POSTGRES_* env block the other integration suites
// use:
//
//	POSTGRES_HOST=localhost POSTGRES_USER=contexthelp POSTGRES_PASSWORD=test_password \
//	  go test -tags integration,fts5 -count=1 -run 'Postgres' ./internal/service/

import (
	"database/sql"
	"fmt"
	"math/rand"
	"net"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/postgres"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// pgBaseDSN mirrors the integration env contract: POSTGRES_DSN wins,
// otherwise the POSTGRES_HOST/PORT/USER/PASSWORD/DB block.
func pgBaseDSN(t *testing.T) string {
	t.Helper()
	if dsn := os.Getenv("POSTGRES_DSN"); dsn != "" {
		return dsn
	}
	host, user := os.Getenv("POSTGRES_HOST"), os.Getenv("POSTGRES_USER")
	if host == "" || user == "" {
		t.Skip("POSTGRES_DSN (or POSTGRES_HOST + POSTGRES_USER) not set; skipping Postgres service tests")
	}
	port := os.Getenv("POSTGRES_PORT")
	if port == "" {
		port = "5432"
	}
	db := os.Getenv("POSTGRES_DB")
	if db == "" {
		db = user
	}
	u := &url.URL{Scheme: "postgres", Host: net.JoinHostPort(host, port), Path: "/" + db, RawQuery: "sslmode=disable"}
	if pw := os.Getenv("POSTGRES_PASSWORD"); pw != "" {
		u.User = url.UserPassword(user, pw)
	} else {
		u.User = url.User(user)
	}
	return u.String()
}

// freshPostgres opens a driver on a fresh database, dropped after the
// test.
func freshPostgres(t *testing.T) storage.StorageDriver {
	t.Helper()
	base := pgBaseDSN(t)
	admin, err := sql.Open("postgres", base)
	require.NoError(t, err)
	t.Cleanup(func() { _ = admin.Close() })
	name := fmt.Sprintf("ctxt_service_%d_%04d", time.Now().UnixNano(), rand.Intn(10000)) // #nosec G404 -- test database name
	_, err = admin.Exec("CREATE DATABASE " + name)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = admin.Exec(`SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = $1 AND pid <> pg_backend_pid()`, name)
		_, _ = admin.Exec("DROP DATABASE IF EXISTS " + name)
	})
	u, err := url.Parse(base)
	require.NoError(t, err)
	u.Path = "/" + name
	d, err := postgres.New(u.String(), storageutil.NewTestBlobStore(t))
	require.NoError(t, err)
	require.NoError(t, d.Init(ownerCtx()))
	t.Cleanup(func() { _ = d.Close(ownerCtx()) })
	return d
}

func TestAnchorNeverOnEncrypted_Postgres(t *testing.T) {
	RunAnchorNeverOnEncrypted(t, freshPostgres)
}

func TestDedupKeyStoredAsHMAC_Postgres(t *testing.T) {
	RunDedupStorage(t, freshPostgres)
}

func TestBatchRefusedAtFirstRecord_Postgres(t *testing.T) {
	RunBatchRefusedAtFirstRecord(t, freshPostgres)
}

func TestBatchRowStoreFailure_Postgres(t *testing.T) {
	RunBatchRowStoreFailure(t, freshPostgres)
}

func TestNoteSealedOnRepeat_Postgres(t *testing.T) {
	RunNoteSealedOnRepeat(t, freshPostgres)
}

func TestRestrictedNoteKeepsOwnerNote_Postgres(t *testing.T) {
	RunRestrictedNoteKeepsOwnerNote(t, freshPostgres)
}

func TestErasePageNotes_Postgres(t *testing.T) {
	RunErasePageNotes(t, freshPostgres)
}

func TestEraseSealedNoteStoredAfterCheck_Postgres(t *testing.T) {
	RunEraseSealedNoteStoredAfterCheck(t, freshPostgres)
}

func TestPlainNoteSealedWhenPageTurnsEncrypted_Postgres(t *testing.T) {
	RunPlainNoteSealedWhenPageTurnsEncrypted(t, freshPostgres)
}

func TestSealedNoteStaysSealedAfterHighlightsDeleted_Postgres(t *testing.T) {
	RunSealedNoteStaysSealedAfterHighlightsDeleted(t, freshPostgres)
}

func TestClearPageNoteKeyDown_Postgres(t *testing.T) {
	RunClearPageNoteKeyDown(t, freshPostgres)
}

func TestPageNoteConcurrentWrites_Postgres(t *testing.T) {
	RunPageNoteConcurrentWrites(t, freshPostgres)
}

func TestSetPageNotePlainPageCallsNoKeyProvider_Postgres(t *testing.T) {
	RunSetPageNotePlainPageCallsNoKeyProvider(t, freshPostgres)
}

func TestEncryptedCaptureSealsPageNote_Postgres(t *testing.T) {
	RunEncryptedCaptureSealsPageNote(t, freshPostgres)
}

func TestPageNoteErasureRespectsHolds_Postgres(t *testing.T) {
	RunPageNoteErasureRespectsHolds(t, freshPostgres)
}

func TestNoteSetDuringEraseGoes_Postgres(t *testing.T) {
	RunNoteSetDuringEraseGoes(t, freshPostgres)
}

func TestEraseNamingNoPageSkipsSealedCheck_Postgres(t *testing.T) {
	RunEraseNamingNoPageSkipsSealedCheck(t, freshPostgres)
}

func TestPageNoteSetRefusedUnderHold_Postgres(t *testing.T) {
	RunPageNoteSetRefusedUnderHold(t, freshPostgres)
}

func TestExpiryKeepsNoteUntilLastCapture_Postgres(t *testing.T) {
	RunExpiryKeepsNoteUntilLastCapture(t, freshPostgres)
}

func TestRestrictedEraseLeavesPageNotes_Postgres(t *testing.T) {
	RunRestrictedEraseLeavesPageNotes(t, freshPostgres)
}

func TestSealedDecisionCountsEveryStatus_Postgres(t *testing.T) {
	RunSealedDecisionCountsEveryStatus(t, freshPostgres)
}

func TestNoteHoldsOnlyWhereANoteIs_Postgres(t *testing.T) {
	RunNoteHoldsOnlyWhereANoteIs(t, freshPostgres)
}
