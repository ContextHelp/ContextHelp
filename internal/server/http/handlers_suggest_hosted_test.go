package http

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/service"
)

// no_hosted_model on a POST draft keeps it from a hosted model the
// operator allows: the model is not called and the answer says the
// draft went to none. Without the field the hosted model is asked; a
// local model is asked either way.
func TestSuggestPostNoHostedModel(t *testing.T) {
	draft := strings.Repeat("Go and Rust compared at length, with Go first and Rust after. ", 3)
	for name, tc := range map[string]struct {
		hosted   bool
		noHosted any
		want     string
		called   bool
	}{
		"hosted, refused":      {true, true, "none", false},
		"hosted, field false":  {true, false, "hosted", true},
		"hosted, field absent": {true, nil, "hosted", true},
		"local, refused":       {false, true, "local", true},
	} {
		t.Run(name, func(t *testing.T) {
			env := newSuggestEnv(t)
			env.svc.Cfg.Providers.Suggest.AllowHosted = true
			llm := &echoLLM{}
			service.WithSuggestModel(llm, tc.hosted)(env.svc)
			for _, kind := range []string{"tags", "mentions"} {
				body := map[string]any{"content": draft}
				if tc.noHosted != nil {
					body["no_hosted_model"] = tc.noHosted
				}
				code, raw := env.do(t, http.MethodPost, "/api/v1/suggest/"+kind, body)
				require.Equal(t, http.StatusOK, code, "%s", raw)
				assert.Equal(t, tc.want, suggestModelOf(t, raw), kind)
			}
			assert.Equal(t, tc.called, len(llm.prompts) > 0, "model called")
		})
	}
}

// Fields a server sets from the caller never ride a suggest or related
// body: sending one is refused as an unknown field, as before.
func TestSuggestRelatedRefuseServerSetFields(t *testing.T) {
	env := newSuggestEnv(t)
	for _, field := range []string{"visible", "owner", "record_history"} {
		for _, kind := range []string{"tags", "mentions"} {
			code, raw := env.do(t, http.MethodPost, "/api/v1/suggest/"+kind, map[string]any{"content": "go", field: true})
			assert.Equal(t, http.StatusBadRequest, code, "%s %s: %s", kind, field, raw)
			assert.Equal(t, "INVALID_REQUEST", errorCode(t, raw), field)
		}
	}
	ts, _ := newRelatedServer(t)
	for _, field := range []string{"visible", "owner", "record_history"} {
		code, raw := postRelated(t, ts.URL+"/api/v1/related", `{"url":"`+relatedPage+`","`+field+`":true}`)
		assert.Equal(t, http.StatusBadRequest, code, "%s: %s", field, raw)
		assert.Equal(t, "INVALID_REQUEST", errorCode(t, raw), field)
	}
}
