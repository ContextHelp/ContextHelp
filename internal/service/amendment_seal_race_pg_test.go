//go:build integration

package service

import "testing"

func TestAmendmentSealedBeforeWrite_Postgres(t *testing.T) {
	RunAmendmentSealedBeforeWrite(t, freshPostgres)
}
