package scripts

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

// TestEvaStanceContractRejects feeds the stance, suggest, related,
// page-capture and entity stance contracts bodies that break their
// floor, each derived from a recorded fixture, and wants every one
// refused. The owner-only stance rule is checked both ways: an owner
// shape missing the stance key and a restricted shape carrying it are
// both refused, and so is an answer mixing the two.
func TestEvaStanceContractRejects(t *testing.T) {
	schemas := loadEvaSchemas(t)
	// doc returns the fixture name with mutate applied.
	doc := func(name string, mutate func(d map[string]any)) any {
		d := readJSONFile(t, filepath.Join(evaFixturesDir, name)).(map[string]any)
		mutate(d)
		return d
	}
	// row returns the fixture name with mutate applied to data[i].
	row := func(name string, i int, mutate func(r map[string]any)) any {
		return doc(name, func(d map[string]any) { mutate(d["data"].([]any)[i].(map[string]any)) })
	}
	// item returns capture-recent-stance.json with mutate applied to
	// items[i].
	item := func(i int, mutate func(it map[string]any)) any {
		return doc("capture-recent-stance.json", func(d map[string]any) { mutate(d["items"].([]any)[i].(map[string]any)) })
	}
	history := func(name string, i int, mutate func(h map[string]any)) any {
		return doc(name, func(d map[string]any) { mutate(d["stance_history"].([]any)[i].(map[string]any)) })
	}
	num := func(s string) json.Number { return json.Number(s) }

	type reject struct {
		name string
		body any
	}
	cases := map[string][]reject{
		"capture-recent": {
			{"user_stance outside the set", item(0, func(it map[string]any) { it["user_stance"] = "strongly-agree" })},
			{"user_stance null", item(0, func(it map[string]any) { it["user_stance"] = nil })},
			{"user_anchor string", item(0, func(it map[string]any) { it["user_anchor"] = "the burn is short" })},
			{"user_anchor without exact", item(0, func(it map[string]any) { delete(it["user_anchor"].(map[string]any), "exact") })},
			{"user_anchor empty exact", item(0, func(it map[string]any) { it["user_anchor"].(map[string]any)["exact"] = "" })},
			{"user_anchor without suffix", item(0, func(it map[string]any) { delete(it["user_anchor"].(map[string]any), "suffix") })},
			{"user_anchor numeric prefix", item(0, func(it map[string]any) { it["user_anchor"].(map[string]any)["prefix"] = num("1") })},
		},
		"objects-patch": {
			{"missing id", doc("objects-patch-stance.json", func(d map[string]any) { delete(d, "id") })},
			{"missing version", doc("objects-patch-stance.json", func(d map[string]any) { delete(d, "version") })},
			{"version zero", doc("objects-patch-stance.json", func(d map[string]any) { d["version"] = num("0") })},
			{"version string", doc("objects-patch-stance.json", func(d map[string]any) { d["version"] = "2" })},
			{"stance outside the set", doc("objects-patch-stance.json", func(d map[string]any) { d["stance"] = "maybe" })},
			{"stance null", doc("objects-patch-stance.json", func(d map[string]any) { d["stance"] = nil })},
			{"stance_history null", doc("objects-patch-stance.json", func(d map[string]any) { d["stance_history"] = nil })},
			{"stance_history empty", doc("objects-patch-stance.json", func(d map[string]any) { d["stance_history"] = []any{} })},
			{"change missing previous", history("objects-patch-stance.json", 0, func(h map[string]any) { delete(h, "previous") })},
			{"change missing next", history("objects-patch-changed.json", 1, func(h map[string]any) { delete(h, "next") })},
			{"change missing changed_at", history("objects-patch-stance.json", 0, func(h map[string]any) { delete(h, "changed_at") })},
			{"change next outside the set", history("objects-patch-stance.json", 0, func(h map[string]any) { h["next"] = "yes" })},
			{"change empty principal", history("objects-patch-stance.json", 0, func(h map[string]any) { h["principal"] = "" })},
			{"array body", []any{}},
		},
		"suggest-tags": {
			{"missing data", doc("suggest-tags-query.json", func(d map[string]any) { delete(d, "data") })},
			{"data null", doc("suggest-tags-query.json", func(d map[string]any) { d["data"] = nil })},
			{"missing model", doc("suggest-tags-query.json", func(d map[string]any) { delete(d, "model") })},
			{"missing embedding", doc("suggest-tags-query.json", func(d map[string]any) { delete(d, "embedding") })},
			{"model unknown", doc("suggest-tags-query.json", func(d map[string]any) { d["model"] = "remote" })},
			{"embedding unknown", doc("suggest-tags-query.json", func(d map[string]any) { d["embedding"] = "cloud" })},
			{"row kind mention", row("suggest-tags-draft.json", 0, func(r map[string]any) { r["kind"] = "mention" })},
			{"row empty value", row("suggest-tags-draft.json", 0, func(r map[string]any) { r["value"] = "" })},
			{"row score over one", row("suggest-tags-draft.json", 1, func(r map[string]any) { r["score"] = num("1.5") })},
			{"row negative count", row("suggest-tags-draft.json", 0, func(r map[string]any) { r["count"] = num("-1") })},
			{"row existing string", row("suggest-tags-draft.json", 0, func(r map[string]any) { r["existing"] = "true" })},
			{"row missing count", row("suggest-tags-draft.json", 0, func(r map[string]any) { delete(r, "count") })},
		},
		"suggest-mentions": {
			{"row kind tag", row("suggest-mentions-draft.json", 0, func(r map[string]any) { r["kind"] = "tag" })},
			{"row value without @", row("suggest-mentions-draft.json", 0, func(r map[string]any) { r["value"] = "person.ada" })},
			{"row value without namespace", row("suggest-mentions-draft.json", 0, func(r map[string]any) { r["value"] = "@ada" })},
			{"row missing existing", row("suggest-mentions-query.json", 0, func(r map[string]any) { delete(r, "existing") })},
			{"missing embedding", doc("suggest-mentions-query.json", func(d map[string]any) { delete(d, "embedding") })},
		},
		"related": {
			{"missing data", doc("related-owner.json", func(d map[string]any) { delete(d, "data") })},
			{"data null", doc("related-unseen.json", func(d map[string]any) { d["data"] = nil })},
			{"missing seen_before", doc("related-unseen.json", func(d map[string]any) { delete(d, "seen_before") })},
			{"missing embedding", doc("related-owner.json", func(d map[string]any) { delete(d, "embedding") })},
			{"embedding unknown", doc("related-owner.json", func(d map[string]any) { d["embedding"] = "remote" })},
			{"seen_before count zero", doc("related-owner.json", func(d map[string]any) { d["seen_before"].(map[string]any)["count"] = num("0") })},
			{"seen_before missing object_id", doc("related-owner.json", func(d map[string]any) { delete(d["seen_before"].(map[string]any), "object_id") })},
			{"row unknown reason", row("related-owner.json", 0, func(r map[string]any) { r["reason"] = "popular" })},
			{"row missing object_id", row("related-owner.json", 0, func(r map[string]any) { delete(r, "object_id") })},
			{"row missing title", row("related-restricted.json", 0, func(r map[string]any) { delete(r, "title") })},
			{"owner row stance outside the set", row("related-owner.json", 1, func(r map[string]any) { r["stance"] = "maybe" })},
			{"owner row without stance key", row("related-owner.json", 0, func(r map[string]any) { delete(r, "stance") })},
			{"restricted row with stance", row("related-restricted.json", 0, func(r map[string]any) { r["stance"] = "agree" })},
			{"restricted row with null stance", row("related-restricted.json", 0, func(r map[string]any) { r["stance"] = nil })},
			{"restricted answer naming an embedder", doc("related-restricted.json", func(d map[string]any) { d["embedding"] = "local" })},
			{"twenty-one rows", doc("related-restricted.json", func(d map[string]any) {
				rows := d["data"].([]any)
				for len(rows) < 21 {
					rows = append(rows, rows[0])
				}
				d["data"] = rows
			})},
		},
		"page-captures": {
			{"missing data", doc("page-captures-owner.json", func(d map[string]any) { delete(d, "data") })},
			{"missing next_cursor", doc("page-captures-owner.json", func(d map[string]any) { delete(d, "next_cursor") })},
			{"next_cursor empty", doc("page-captures-owner.json", func(d map[string]any) { d["next_cursor"] = "" })},
			{"next_cursor number", doc("page-captures-owner.json", func(d map[string]any) { d["next_cursor"] = num("1") })},
			{"total string", doc("page-captures-owner.json", func(d map[string]any) { d["total"] = "2" })},
			{"row missing anchor", row("page-captures-restricted.json", 0, func(r map[string]any) { delete(r, "anchor") })},
			{"row anchor empty exact", row("page-captures-owner.json", 0, func(r map[string]any) { r["anchor"].(map[string]any)["exact"] = "" })},
			{"row anchor without prefix", row("page-captures-owner.json", 1, func(r map[string]any) { delete(r["anchor"].(map[string]any), "prefix") })},
			{"owner row without note", row("page-captures-owner.json", 0, func(r map[string]any) { delete(r, "note") })},
			{"owner row without stance", row("page-captures-owner.json", 1, func(r map[string]any) { delete(r, "stance") })},
			{"owner row without stance_history", row("page-captures-owner.json", 1, func(r map[string]any) { delete(r, "stance_history") })},
			{"owner row stance_history null", row("page-captures-owner.json", 1, func(r map[string]any) { r["stance_history"] = nil })},
			{"owner row change missing changed_at", row("page-captures-owner.json", 0, func(r map[string]any) {
				delete(r["stance_history"].([]any)[0].(map[string]any), "changed_at")
			})},
			{"restricted row with stance", row("page-captures-restricted.json", 0, func(r map[string]any) { r["stance"] = nil })},
			{"restricted row with stance_history", row("page-captures-restricted.json", 0, func(r map[string]any) { r["stance_history"] = []any{} })},
			{"restricted row with note", row("page-captures-restricted.json", 1, func(r map[string]any) { r["note"] = "" })},
		},
		"entity-stance": {
			{"missing total", doc("entity-stance-spread.json", func(d map[string]any) { delete(d, "total") })},
			{"missing by_stance", doc("entity-stance-spread.json", func(d map[string]any) { delete(d, "by_stance") })},
			{"total negative", doc("entity-stance-spread.json", func(d map[string]any) { d["total"] = num("-1") })},
			{"by_stance without none", doc("entity-stance-spread.json", func(d map[string]any) { delete(d["by_stance"].(map[string]any), "none") })},
			{"by_stance without lean-disagree", doc("entity-stance-none.json", func(d map[string]any) { delete(d["by_stance"].(map[string]any), "lean-disagree") })},
			{"by_stance count fractional", doc("entity-stance-spread.json", func(d map[string]any) { d["by_stance"].(map[string]any)["agree"] = num("0.5") })},
			{"by_stance count null", doc("entity-stance-spread.json", func(d map[string]any) { d["by_stance"].(map[string]any)["disagree"] = nil })},
		},
	}
	for base, rejects := range cases {
		s, ok := schemas[base]
		if !ok {
			t.Fatalf("contract %s.eva.yaml not found", base)
		}
		for _, r := range rejects {
			t.Run(base+"/"+r.name, func(t *testing.T) {
				if err := s.Validate(r.body); err == nil {
					t.Errorf("%s.eva.yaml accepted a body it must refuse", base)
				}
			})
		}
	}
}
