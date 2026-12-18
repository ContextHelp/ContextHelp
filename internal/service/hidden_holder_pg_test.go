//go:build integration

package service

import "testing"

func TestRepeatOfHiddenHeldContent_Postgres(t *testing.T) {
	RunRepeatOfHiddenHeldContent(t, freshPostgres)
}
