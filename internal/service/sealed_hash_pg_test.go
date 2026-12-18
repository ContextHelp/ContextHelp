//go:build integration

package service

import "testing"

func TestSealedContentHash_Postgres(t *testing.T) {
	RunSealedContentHash(t, freshPostgres)
}

func TestSealedRawContentHash_Postgres(t *testing.T) {
	RunSealedRawContentHash(t, freshPostgres)
}
