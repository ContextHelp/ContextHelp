//go:build integration

package leaktest

// Postgres parity for the leak-suite tests: the
// same fixtures and assertions over a fresh Postgres database each. Reads the POSTGRES_*
// env block the other integration suites use:
//
//	POSTGRES_HOST=localhost POSTGRES_USER=contexthelp POSTGRES_PASSWORD=test_password \
//	  go test -tags integration,fts5 -count=1 -run 'Postgres' ./internal/sharing/leaktest/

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
		t.Skip("POSTGRES_DSN (or POSTGRES_HOST + POSTGRES_USER) not set; skipping Postgres tests")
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

// freshPostgres opens a driver on a new database, dropped after the test.
func freshPostgres(t *testing.T) storage.StorageDriver {
	t.Helper()
	base := pgBaseDSN(t)
	admin, err := sql.Open("postgres", base)
	require.NoError(t, err)
	t.Cleanup(func() { _ = admin.Close() })
	name := fmt.Sprintf("ctxt_leak_%d_%04d", time.Now().UnixNano(), rand.Intn(10000)) // #nosec G404 -- test database name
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

func TestAdminReadsEveryRouteSeesNothing_Postgres(t *testing.T) {
	adminReadsEveryRouteSeesNothing(t, freshPostgres)
}

func TestAdminViewerMatchesNothing_Postgres(t *testing.T) {
	adminViewerMatchesNothing(t, freshPostgres)
}

func TestAdminDirectFetchIs404_Postgres(t *testing.T) { adminDirectFetchIs404(t, freshPostgres) }

func TestAdminListsAndCountsAreEmpty_Postgres(t *testing.T) {
	adminListsAndCountsAreEmpty(t, freshPostgres)
}

func TestAdminClosedRoutesAreNotShared_Postgres(t *testing.T) {
	adminClosedRoutesAreNotShared(t, freshPostgres)
}

func TestAdminRPCsSeeNothing_Postgres(t *testing.T) { adminRPCsSeeNothing(t, freshPostgres) }

func TestAdminCannotViewAs_Postgres(t *testing.T) { adminCannotViewAs(t, freshPostgres) }

func TestAdminSeesNoOneElsesSavedSearches_Postgres(t *testing.T) {
	adminSeesNoOneElsesSavedSearches(t, freshPostgres)
}

func TestAdminCannotReadTheAccessLog_Postgres(t *testing.T) {
	adminCannotReadTheAccessLog(t, freshPostgres)
}

func TestAdminFindEveryModeFindsNothing_Postgres(t *testing.T) {
	adminFindEveryModeFindsNothing(t, freshPostgres)
}

func TestAdminDifferentialHiddenRowsChangeNothing_Postgres(t *testing.T) {
	adminDifferentialHiddenRowsChangeNothing(t, freshPostgres)
}

func TestAdminSharingChangesAreAudited_Postgres(t *testing.T) {
	adminSharingChangesAreAudited(t, freshPostgres)
}

func TestPerObjectRenderOnEveryReadPath_Postgres(t *testing.T) {
	perObjectRenderOnEveryReadPath(t, freshPostgres)
}

func TestPerObjectCapabilityLimitsTheSurface_Postgres(t *testing.T) {
	perObjectCapabilityLimitsTheSurface(t, freshPostgres)
}

func TestAdminCannotTakeAViewersCredential_Postgres(t *testing.T) {
	adminCannotTakeAViewersCredential(t, freshPostgres)
}

func TestAdminEntityGateHoldsGrantedAdmins_Postgres(t *testing.T) {
	adminEntityGateHoldsGrantedAdmins(t, freshPostgres)
}

func TestStewardEveryReadRouteIsRecorded_Postgres(t *testing.T) {
	stewardEveryReadRouteIsRecorded(t, freshPostgres)
}

func TestStewardDataReadsRecordWhatTheyRelease_Postgres(t *testing.T) {
	stewardDataReadsRecordWhatTheyRelease(t, freshPostgres)
}

func TestStewardRefusedGrantsAreRecorded_Postgres(t *testing.T) {
	stewardRefusedGrantsAreRecorded(t, freshPostgres)
}

func TestStewardConcurrentRequestsAreAllRecorded_Postgres(t *testing.T) {
	stewardConcurrentRequestsAreAllRecorded(t, freshPostgres)
}

func TestListItemsRevealOnlyVisibleItems_Postgres(t *testing.T) {
	listItemsRevealOnlyVisibleItems(t, freshPostgres)
}

func TestCaptureItemListRevealsNothing_Postgres(t *testing.T) {
	captureItemListRevealsNothing(t, freshPostgres)
}

func TestCaptureMentionsRevealNothing_Postgres(t *testing.T) {
	captureMentionsRevealNothing(t, freshPostgres)
}

func TestEdgesCannotWriteListMembership_Postgres(t *testing.T) {
	edgesCannotWriteListMembership(t, freshPostgres)
}

func TestCaptureAttachToListRefused_Postgres(t *testing.T) {
	captureAttachToListRefused(t, freshPostgres)
}

func TestListKeyCannotBeSquatted_Postgres(t *testing.T) {
	listKeyCannotBeSquatted(t, freshPostgres)
}
