//go:build integration

package service

import "testing"

// The restricted write-back scenarios on Postgres (POSTGRES_* env, as
// the other service integration tests read it).

func TestRestrictedPatchKeepsRow_Postgres(t *testing.T) {
	RunRestrictedPatchKeepsRow(t, freshPostgres)
}
func TestRestrictedKeepBodyKeepsRow_Postgres(t *testing.T) {
	RunRestrictedKeepBodyKeepsRow(t, freshPostgres)
}
func TestRestrictedUpdateStoredKeepsRow_Postgres(t *testing.T) {
	RunRestrictedUpdateStoredKeepsRow(t, freshPostgres)
}
func TestRestrictedRepeatKeepsRow_Postgres(t *testing.T) {
	RunRestrictedRepeatKeepsRow(t, freshPostgres)
}
func TestRestrictedFillStubKeepsOwnerFields_Postgres(t *testing.T) {
	RunRestrictedFillStubKeepsOwnerFields(t, freshPostgres)
}
func TestRestrictedFillStubKeepsPipelineClasses_Postgres(t *testing.T) {
	RunRestrictedFillStubKeepsPipelineClasses(t, freshPostgres)
}
