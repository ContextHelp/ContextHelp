//go:build integration

package service

import "testing"

func TestAuthorityLabel_Postgres(t *testing.T) {
	RunAuthorityLabel(t, freshPostgres)
}
