//go:build integration

package leaktest

import "testing"

func TestStoredContentHTTP_Postgres(t *testing.T) { storedContentHTTP(t, freshPostgres) }

func TestStoredContentGRPCAndEvents_Postgres(t *testing.T) { storedContentRPC(t, freshPostgres) }

func TestStoredContentUnreadable_Postgres(t *testing.T) { storedContentUnreadable(t, freshPostgres) }

func TestStoredContentUnmasked_Postgres(t *testing.T) { storedContentUnmasked(t, freshPostgres) }

func TestSubmittedRefIsPlainText_Postgres(t *testing.T) { submittedRefIsPlainText(t, freshPostgres) }

func TestNoteAboutRefsReads_Postgres(t *testing.T) { noteAboutRefsReads(t, freshPostgres) }
