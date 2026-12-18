//go:build integration

package service

import "testing"

// The resubmit scenarios on Postgres (POSTGRES_* env, as the other
// service integration tests read it).

func TestResubmitRows_Postgres(t *testing.T)       { RunResubmitRows(t, freshPostgres) }
func TestResubmitAppend_Postgres(t *testing.T)     { RunResubmitAppend(t, freshPostgres) }
func TestResubmitRestricted_Postgres(t *testing.T) { RunResubmitRestricted(t, freshPostgres) }
func TestResubmitOutOfScope_Postgres(t *testing.T) { RunResubmitOutOfScope(t, freshPostgres) }
func TestResubmitBounds_Postgres(t *testing.T)     { RunResubmitBounds(t, freshPostgres) }
func TestResubmitConcurrent_Postgres(t *testing.T) { RunResubmitConcurrent(t, freshPostgres) }
func TestResubmitRaces_Postgres(t *testing.T)      { RunResubmitRaces(t, freshPostgres) }
func TestResubmitSweep_Postgres(t *testing.T)      { RunResubmitSweep(t, freshPostgres) }
func TestResubmitJobViews_Postgres(t *testing.T)   { RunResubmitJobViews(t, freshPostgres) }

func TestResubmitWorkerApplies_Postgres(t *testing.T) { RunResubmitWorkerApplies(t, freshPostgres) }
func TestResubmitWorkerSequenceMoved_Postgres(t *testing.T) {
	RunResubmitWorkerSequenceMoved(t, freshPostgres)
}
func TestResubmitWorkerDrops_Postgres(t *testing.T) { RunResubmitWorkerDrops(t, freshPostgres) }
