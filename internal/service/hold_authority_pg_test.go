//go:build integration

package service

import "testing"

func TestHoldAuthority_Postgres(t *testing.T) {
	RunHoldAuthority(t, freshPostgres)
}
