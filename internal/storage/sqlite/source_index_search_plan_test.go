package sqlite

import (
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// TestSourceIndex_SearchPlan explains the page query ListBySQL runs for
// a compiled source=="<url>" search, bare and with a profile filter: the
// planner reaches the rows through idx_objects_source, not a scan or the
// status, profile or sort-column index.
func TestSourceIndex_SearchPlan(t *testing.T) {
	d := newTestDriver(t)
	const url = "https://example.com/a?b=1"
	for _, q := range []string{
		`source=="` + url + `"`,
		`source=="` + url + `";profile=="work"`,
	} {
		t.Run(q, func(t *testing.T) {
			ast, err := search.Parse(q)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			where, args, err := search.CompileScoped(search.DialectSQLite, ast, nil)
			if err != nil {
				t.Fatalf("compile: %v", err)
			}
			// Same assembly as ListBySQL's page query.
			filter := storage.ObjectFilter{Limit: 20}
			conds, condArgs := objectListConditions(filter, true, nil)
			conds = append([]string{"(" + where + ")"}, conds...)
			order, orderArgs := listOrderSQLite(filter)
			query := "SELECT id FROM objects" + whereClause(conds) + " ORDER BY " + order + sqlLimitClause
			all := append(append(append(append([]any(nil), args...), condArgs...), orderArgs...), filter.Limit)
			plan := objectQueryPlan(t, d, query, all...)
			if !strings.Contains(plan, "SEARCH objects USING") || !strings.Contains(plan, "idx_objects_source (source=?)") {
				t.Errorf("plan %q, want a search using idx_objects_source", plan)
			}
		})
	}
}
