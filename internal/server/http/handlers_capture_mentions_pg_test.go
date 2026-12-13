//go:build integration

package http

// Postgres parity for capture mentions:
//
//	POSTGRES_HOST=localhost POSTGRES_USER=contexthelp POSTGRES_PASSWORD=test_password \
//	  go test -tags integration,fts5 -count=1 -run 'Mentions.*Postgres' ./internal/server/http/

import "testing"

func TestCapture_MentionsPersistOnObject_Postgres(t *testing.T) {
	captureMentionsPersistOnObject(t, freshPostgres)
}

func TestCapture_RestrictedMentionsAccepted_Postgres(t *testing.T) {
	captureRestrictedMentionsAccepted(t, freshPostgres)
}
