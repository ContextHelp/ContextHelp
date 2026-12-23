//go:build integration

package bosobligations_test

// The erase obligation scenarios on Postgres, each on a throwaway
// database. Reads the POSTGRES_* env block the other integration suites
// use:
//
//	POSTGRES_HOST=localhost POSTGRES_USER=contexthelp POSTGRES_PASSWORD=test_password \
//	  go test -tags integration,fts5 -count=1 -run 'Postgres' ./internal/bosobligations/

import (
	"context"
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
		t.Skip("POSTGRES_DSN (or POSTGRES_HOST + POSTGRES_USER) not set; skipping Postgres obligation tests")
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
	name := fmt.Sprintf("ctxt_obligations_%d_%04d", time.Now().UnixNano(), rand.Intn(10000)) // #nosec G404 -- test database name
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
	require.NoError(t, d.Init(context.Background()))
	t.Cleanup(func() { _ = d.Close(context.Background()) })
	return d
}

func TestEraseObligation_SealedNoteKeyDownStaysPending_Postgres(t *testing.T) {
	RunSealedNoteKeyDownStaysPending(t, freshPostgres)
}

func TestEraseObligation_SealedNoteStoredAfterCheckStaysPending_Postgres(t *testing.T) {
	RunSealedNoteStoredAfterCheckStaysPending(t, freshPostgres)
}

func TestEraseObligation_SealedNoteKeyDownHoldOnLaterSubjectIs409_Postgres(t *testing.T) {
	RunSealedNoteKeyDownHoldOnLaterSubjectIs409(t, freshPostgres)
}

func TestOwnerObligationIsTheOperators_Postgres(t *testing.T) {
	RunOwnerObligationIsTheOperators(t, freshPostgres)
}

func TestOwnerReleaseOfAuthorityHoldRefused_Postgres(t *testing.T) {
	RunOwnerReleaseOfAuthorityHoldRefused(t, freshPostgres)
}

func TestOwnerReleasesAuthorityHoldWhenNoneBound_Postgres(t *testing.T) {
	RunOwnerReleasesAuthorityHoldWhenNoneBound(t, freshPostgres)
}

func TestOwnerEraseOfAuthorityRecordRefused_Postgres(t *testing.T) {
	RunOwnerEraseOfAuthorityRecordRefused(t, freshPostgres)
}

func TestOwnerAndAuthorityObligationIDsApart_Postgres(t *testing.T) {
	RunOwnerAndAuthorityObligationIDsApart(t, freshPostgres)
}

func TestEraseObligation_PartialStopThenApplied_Postgres(t *testing.T) {
	RunPartialStopThenApplied(t, freshPostgres)
}

func TestEraseObligation_PageNoteHoldOnLaterSubjectErasesNothing_Postgres(t *testing.T) {
	RunPageNoteHoldOnLaterSubjectErasesNothing(t, freshPostgres)
}

func TestReleaseUnderSharedHoldIDFreesOnlyOwn_Postgres(t *testing.T) {
	RunReleaseUnderSharedHoldIDFreesOnlyOwn(t, freshPostgres)
}
