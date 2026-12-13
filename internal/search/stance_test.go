package search

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// stance== and stance=in=() compile to the stance column, both dialects.
func TestCompileStance(t *testing.T) {
	for _, c := range []struct {
		query string
		sql   string
		args  []any
	}{
		{"stance==agree", "stance = ?", []any{"agree"}},
		{"stance==lean-disagree", "stance = ?", []any{"lean-disagree"}},
		{"stance=in=(agree,lean-agree)", "stance IN (?,?)", []any{"agree", "lean-agree"}},
	} {
		t.Run(c.query, func(t *testing.T) {
			sql, args, err := Compile(mustParse(t, c.query))
			require.NoError(t, err)
			assert.Equal(t, c.sql, sql)
			assert.Equal(t, c.args, args)

			pg, _, err := CompileFor(DialectPostgres, mustParse(t, c.query))
			require.NoError(t, err)
			assert.Contains(t, pg, "stance")
			assert.NotContains(t, pg, "?")
		})
	}
}

// A value outside the set, or an operator other than == and =in=, is
// refused, naming what is allowed.
func TestCompileStanceRefuses(t *testing.T) {
	for _, q := range []string{"stance==maybe", "stance=in=(agree,Agree)", "stance!=agree", "stance=out=(agree)", "stance>agree"} {
		t.Run(q, func(t *testing.T) {
			_, _, err := Compile(mustParse(t, q))
			require.Error(t, err)
		})
	}
	_, _, err := Compile(mustParse(t, "stance==maybe"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), storage.StanceNames())
}

// The stance is owner-private: a scoped (restricted viewer's) compile
// refuses it, so membership in a result cannot reveal it.
func TestCompileStanceRefusedUnderScope(t *testing.T) {
	scope := &storage.Scope{SQL: "status = ?", Args: []any{storage.ObjectStatusActive}}
	_, _, err := CompileScoped(DialectSQLite, mustParse(t, "stance==agree"), scope)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "owner-private")
}

// The engine selects by stance.
func TestSearchByStance(t *testing.T) {
	driver := storageutil.NewTestDriver(t)
	engine := NewEngine(driver)
	ctx := context.Background()
	now := time.Now().Truncate(time.Second)
	for id, s := range map[string]storage.Stance{"st-a": storage.StanceAgree, "st-la": storage.StanceLeanAgree, "st-d": storage.StanceDisagree, "st-none": ""} {
		require.NoError(t, driver.Objects().Create(ctx, &storage.KnowledgeObject{
			ID: id, Type: "note", Status: storage.ObjectStatusActive, Stance: storage.StancePtr(s), CreatedAt: now, UpdatedAt: now,
		}))
	}
	ids := func(query string) []string {
		t.Helper()
		objs, _, err := engine.Search(ctx, driver.Objects(), query, 10, 0)
		require.NoError(t, err)
		var out []string
		for _, o := range objs {
			out = append(out, o.ID)
		}
		slices.Sort(out)
		return out
	}
	assert.Equal(t, []string{"st-a"}, ids("stance==agree"))
	assert.Equal(t, []string{"st-a", "st-la"}, ids("stance=in=(agree,lean-agree)"))
	assert.Equal(t, []string{"st-d"}, ids("type==note;stance==disagree"))
}
