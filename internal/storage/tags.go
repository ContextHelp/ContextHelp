package storage

import (
	"encoding/json"
	"errors"

	"github.com/ideacrafterslabs/ctxt/internal/taglabel"
)

// MetaTagsDropped is the metadata key listing the tags a pipeline step
// produced that DropInvalidTags kept out of storage: each entry holds the
// label, escaped (taglabel.Quote), and the reason.
const MetaTagsDropped = "tags_dropped"

// MergeTags is existing with each tag of add appended unless a tag equal
// to it under taglabel.MatchKey is already there: the first-stored spelling,
// source and weight win. existing is kept as stored, even two spellings
// older data may hold.
func MergeTags(existing, add []Tag) []Tag {
	seen := make(map[string]bool, len(existing)+len(add))
	out := make([]Tag, 0, len(existing)+len(add))
	for _, t := range existing {
		seen[taglabel.MatchKey(t.Label)] = true
		out = append(out, t)
	}
	for _, t := range add {
		if k := taglabel.MatchKey(t.Label); !seen[k] {
			seen[k] = true
			out = append(out, t)
		}
	}
	return out
}

// DropInvalidTags removes from obj the tags taglabel.Check refuses and
// records each in obj.Metadata[MetaTagsDropped]. It is the check where
// tags a pipeline step or importer produced enter storage: a step cannot
// return an error to a user, so the one tag is dropped, not the object.
func DropInvalidTags(obj *KnowledgeObject) {
	kept := obj.Tags[:0:0]
	var dropped []any
	for _, t := range obj.Tags {
		err := taglabel.Check(t.Label)
		if err == nil {
			kept = append(kept, t)
			continue
		}
		reason := err.Error()
		var te *taglabel.Error
		if errors.As(err, &te) {
			reason = te.Reason
		}
		dropped = append(dropped, map[string]any{"label": taglabel.Quote(t.Label), "source": t.Source, "reason": reason})
	}
	if len(dropped) == 0 {
		return
	}
	obj.Tags = kept
	if obj.Metadata == nil {
		obj.Metadata = map[string]any{}
	}
	if prev, ok := obj.Metadata[MetaTagsDropped].([]any); ok {
		dropped = append(prev, dropped...)
	}
	obj.Metadata[MetaTagsDropped] = dropped
}

// TagKeys is the stored tag-key list of tags: each label's
// taglabel.MatchKey under the active tags.joiner, once, in tag order,
// empty keys left out. Drivers write it beside the tags, in the same
// statement, and the query language compares tags on it.
func TagKeys(tags []Tag) []string {
	out := make([]string, 0, len(tags))
	seen := make(map[string]bool, len(tags))
	for _, t := range tags {
		k := taglabel.MatchKey(t.Label)
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, k)
	}
	return out
}

// TagKeysJSON is TagKeys as the JSON array drivers store ("[]" for none).
func TagKeysJSON(tags []Tag) string {
	b, _ := json.Marshal(TagKeys(tags)) // a []string always marshals
	return string(b)
}
