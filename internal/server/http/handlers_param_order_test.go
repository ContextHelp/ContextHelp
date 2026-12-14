package http

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/service"
)

// paramOrderRow is a query with several bad parameters and the one
// parameter the 400 INVALID_PARAM answer names.
type paramOrderRow struct {
	name, path, param string
}

// checkParamOrder serves each row and asserts 400 INVALID_PARAM with
// details.param naming the row's parameter.
func checkParamOrder(t *testing.T, rows []paramOrderRow) {
	t.Helper()
	ts := newTestServerBundle(t)
	defer ts.Close()
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			resp, err := http.Get(ts.URL + row.path)
			require.NoError(t, err)
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			require.Equal(t, http.StatusBadRequest, resp.StatusCode, "%s", body)
			var env ErrorEnvelope
			require.NoError(t, json.Unmarshal(body, &env), string(body))
			assert.Equal(t, CodeInvalidParam, env.Error.Code)
			assert.Equal(t, row.param, env.Error.Details["param"])
		})
	}
}

var paramOrderLongSource = strings.Repeat("u", service.MaxPageSourceBytes+1)

// GET /captures checks kind, then history, then source (missing, then
// too long), then cursor, whatever order the query sends them in.
func TestPageCaptures_SeveralBadParamsNameTheFirstChecked(t *testing.T) {
	const p = "/api/v1/captures?"
	checkParamOrder(t, []paramOrderRow{
		{"kind before history", p + "history=nope&kind=page", "kind"},
		{"kind before missing source", p + "kind=page", "kind"},
		{"kind before everything", p + "cursor=not-a-cursor&source=" + paramOrderLongSource + "&history=nope&kind=page", "kind"},
		{"history before missing source", p + "history=nope", "history"},
		{"history before long source and cursor", p + "cursor=not-a-cursor&source=" + paramOrderLongSource + "&history=nope", "history"},
		{"missing source before cursor", p + "cursor=not-a-cursor", "source"},
		{"empty source before cursor", p + "cursor=not-a-cursor&source=", "source"},
		{"long source before cursor", p + "cursor=not-a-cursor&source=" + paramOrderLongSource, "source"},
	})
}

// GET /lists/{id}/items checks limit, then source, then cursor, whatever
// order the query sends them in, and all three before looking the list
// up: a bad parameter on a list that does not exist is still 400.
func TestListItems_SeveralBadParamsNameTheFirstChecked(t *testing.T) {
	const p = "/api/v1/lists/no-such-list/items?"
	checkParamOrder(t, []paramOrderRow{
		{"limit before source and cursor", p + "cursor=not-a-cursor&source=" + paramOrderLongSource + "&limit=0", "limit"},
		{"non-numeric limit before cursor", p + "cursor=not-a-cursor&limit=many", "limit"},
		{"limit over the page bound before source", p + "source=" + paramOrderLongSource + "&limit=100000", "limit"},
		{"source before cursor", p + "cursor=not-a-cursor&source=" + paramOrderLongSource, "source"},
		{"cursor before the list lookup", p + "cursor=not-a-cursor", "cursor"},
	})
}
