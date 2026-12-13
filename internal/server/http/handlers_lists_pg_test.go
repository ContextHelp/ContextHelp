//go:build integration

package http

// Postgres parity for item captures and list items. Reads the POSTGRES_*
// env block the other integration suites use:
//
//	POSTGRES_HOST=localhost POSTGRES_USER=contexthelp POSTGRES_PASSWORD=test_password \
//	  go test -tags integration,fts5 -count=1 -run 'ItemList_Postgres' ./internal/server/http/

import "testing"

func TestItemList_Postgres(t *testing.T) {
	runItemListSuite(t, freshPostgres)
}
