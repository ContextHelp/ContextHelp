package sqlite

import (
	"context"
	"strings"
	"testing"
)

// TestDeleteUnnamedProbesEdgesByNode: the sweep's recheck looks a node up
// in the edge indexes. Reading every entity edge for each placeholder,
// under the write lock, starves captures on a large store.
func TestDeleteUnnamedProbesEdgesByNode(t *testing.T) {
	rows, err := newTestDriver(t).DB().QueryContext(context.Background(), "EXPLAIN QUERY PLAN "+deleteUnnamedSQL, "a", "b", "c", "d", "e", "f", "g")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	probes := 0
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(detail, " edges") {
			continue
		}
		probes++
		if !strings.Contains(detail, "to_id") && !strings.Contains(detail, "from_id") {
			t.Errorf("not by node: %s", detail)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if probes != 6 {
		t.Errorf("%d edge lookups in the plan, want 6", probes)
	}
}
