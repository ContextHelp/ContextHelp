//go:build integration

package http

// Postgres parity for element captures:
//
//	POSTGRES_HOST=localhost POSTGRES_USER=contexthelp POSTGRES_PASSWORD=test_password \
//	  go test -tags integration,fts5 -count=1 -run 'CaptureElement.*Postgres' ./internal/server/http/

import "testing"

func TestCaptureElement_Elements_Postgres(t *testing.T) {
	captureElementsStored(t, freshPostgres)
}

func TestCaptureElement_Tombstone_Postgres(t *testing.T) {
	captureElementsTombstone(t, freshPostgres)
}

func TestCaptureElement_Delete_Postgres(t *testing.T) {
	captureElementsDelete(t, freshPostgres)
}
