//go:build integration

package service

import "testing"

func TestSealedContentHash_Postgres(t *testing.T) {
	RunSealedContentHash(t, freshPostgres)
}

func TestSealedRawContentHash_Postgres(t *testing.T) {
	RunSealedRawContentHash(t, freshPostgres)
}

func TestSealedInboxContentHash_Postgres(t *testing.T) {
	RunSealedInboxContentHash(t, freshPostgres)
}

func TestSealedBinaryBlobKey_Postgres(t *testing.T) {
	RunSealedBinaryBlobKey(t, freshPostgres)
}

func TestFederationAccept_ResendAfterAFailedLookupSettles_Postgres(t *testing.T) {
	RunFederationAcceptResendAfterAFailedLookupSettles(t, freshPostgres)
}
