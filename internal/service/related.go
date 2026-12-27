package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/mentions"
	"github.com/ideacrafterslabs/ctxt/internal/retrieval"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// Related limits.
const (
	// RelatedDefaultLimit is the row count of a request that sets none.
	RelatedDefaultLimit = 5
	// RelatedMaxLimit caps the rows one request asks for.
	RelatedMaxLimit = 20
	// RelatedMaxMentions caps the mentions one draft sends.
	RelatedMaxMentions = 50
)

// relatedEmbedRunes caps the draft text the similar leg embeds: title,
// then the start of the content.
const relatedEmbedRunes = 2000

// Related reasons: why a row is related to the draft.
const (
	RelatedSameSource    = "same_source"
	RelatedSharedMention = "shared_mention"
	RelatedSimilar       = "similar"
)

// ErrInvalidRelated marks a related request dpkms refuses as malformed.
// The wrapping error says which field is wrong, never its value.
var ErrInvalidRelated = errors.New("invalid related request")

// RelatedRequest is a capture draft to find related objects for. It is
// read and dropped: nothing of it is stored, logged or recorded in the
// search history.
type RelatedRequest struct {
	// URL is the page the draft captures, normalized by the client as
	// it will be stored in source. Required.
	URL string
	// Title and Content are the draft's text; the similar leg embeds
	// them, secret shapes redacted, when SuggestDraftEmbedding allows an
	// embedder for the caller.
	Title   string
	Content string
	// Mentions are the draft's entities, as @namespace.name or
	// ctxt://entity/ URIs; unparseable ones are skipped.
	Mentions []string
	// Profile is the caller's focus profile: a lens, never a filter,
	// as on search. A name that breaks the profile name rule is
	// refused.
	Profile string
	// Limit caps the rows; 0 means RelatedDefaultLimit.
	Limit int
	// NoHostedEmbedding keeps Title and Content from a hosted embedder
	// whatever the server allows: when SuggestDraftEmbedding names a
	// hosted one, the similar leg is skipped as for a draft without
	// text, and the answer still names it. A client that has no user
	// opt-in for a hosted embedder sets it, so a kind it learned earlier
	// and is now stale fails closed.
	NoHostedEmbedding bool
}

// RelatedDraftWire is the body of POST /api/v1/related (ADR-093 §3):
// exactly its fields, a capture draft. It is read and dropped, never
// stored or logged.
type RelatedDraftWire struct {
	URL      string   `json:"url"`
	Title    string   `json:"title"`
	Content  string   `json:"content"`
	Mentions []string `json:"mentions"`
	Profile  string   `json:"profile"`
	Limit    int      `json:"limit"`
	// NoHostedEmbedding is RelatedRequest.NoHostedEmbedding; left out
	// when false.
	NoHostedEmbedding bool `json:"no_hosted_embedding,omitempty"`
}

// RelatedDraft is RelatedToDraft for a POST body.
func (s *Service) RelatedDraft(ctx context.Context, w RelatedDraftWire, sem retrieval.SemanticSource) (*RelatedResult, error) {
	return s.RelatedToDraft(ctx, RelatedRequest(w), sem)
}

// RelatedHit is one related object and why it is related.
type RelatedHit struct {
	Object *storage.KnowledgeObject
	Reason string
	// Stance is the caller's own stance on Object, nil for none. It is
	// set for the owner only (RelatedResult.Owner), whatever the row
	// carries, and marshalled for the owner only.
	Stance *storage.Stance
}

// SeenBefore says the caller can see captures of the draft's URL: the
// newest one and how many there are.
type SeenBefore struct {
	ObjectID   string    `json:"object_id"`
	CapturedAt time.Time `json:"captured_at"`
	Count      int       `json:"count"`
}

// RelatedResult is what RelatedToDraft found.
type RelatedResult struct {
	// Hits are same-source objects (newest first), then objects
	// sharing a mention with the draft (newest first), then similar
	// content (closest first); each object once, under its first
	// reason.
	Hits []RelatedHit
	// SeenBefore is nil when no visible object has the draft's URL.
	SeenBefore *SeenBefore
	// Embedding is the server's embedder for the caller's draft text,
	// as SuggestDraftEmbedding names it: SuggestModelLocal,
	// SuggestModelHosted or SuggestModelNone. It is the same whether or
	// not this request embedded anything (no text, the first legs
	// filled the limit, NoHostedEmbedding refused a hosted one).
	Embedding string
	// owner reports the caller is the owner, so each hit's Stance was
	// read. Only the service sets it, from the context viewer; the zero
	// value marshals as any other caller's answer. For any other caller
	// the stance is owner-private: each hit's Stance is nil, and so are
	// its Object's Stance and StanceHistory, whatever the store
	// returned, so a surface that serializes the Object hands no stance
	// on.
	owner bool
}

// Owner reports the result is the owner's: its rows carry their stance.
func (r *RelatedResult) Owner() bool { return r.owner }

// relatedRow is one served row as a caller other than the owner gets
// it: no stance key.
type relatedRow struct {
	ObjectID  string    `json:"object_id"`
	Title     string    `json:"title"`
	Type      string    `json:"type"`
	CreatedAt time.Time `json:"created_at"`
	Reason    string    `json:"reason"`
}

// ownerRelatedRow is a row as the owner gets it: their own stance always
// present, null when none.
type ownerRelatedRow struct {
	relatedRow
	Stance *storage.Stance `json:"stance"`
}

// MarshalJSON writes the served body of POST /related:
// {"data","seen_before","embedding"}, data never null, seen_before null
// when unseen. Rows carry a stance key only in the owner's result.
func (r RelatedResult) MarshalJSON() ([]byte, error) {
	data := make([]any, len(r.Hits))
	for i, h := range r.Hits {
		row := relatedRow{
			ObjectID: h.Object.ID, Title: ObjectTitle(h.Object), Type: h.Object.Type,
			CreatedAt: h.Object.CreatedAt, Reason: h.Reason,
		}
		if r.owner {
			data[i] = ownerRelatedRow{relatedRow: row, Stance: h.Stance}
			continue
		}
		data[i] = row
	}
	return json.Marshal(struct {
		Data       []any       `json:"data"`
		SeenBefore *SeenBefore `json:"seen_before"`
		Embedding  string      `json:"embedding"`
	}{data, r.SeenBefore, r.Embedding})
}

// ObjectTitle is the title an answer shows for o: its metadata title,
// else its first summary, else "".
func ObjectTitle(o *storage.KnowledgeObject) string {
	if t, ok := o.Metadata["title"].(string); ok && strings.TrimSpace(t) != "" {
		return strings.TrimSpace(t)
	}
	if len(o.Summaries) > 0 {
		return strings.TrimSpace(o.Summaries[0])
	}
	return ""
}

// RelatedToDraft finds the objects related to a capture draft, as the
// caller's viewer sees them: same source, then shared mentions, then
// similar content through sem's default embedding model. The similar
// leg runs only when SuggestDraftEmbedding names an embedder for the
// caller (an owner, and a hosted embedder only with
// providers.suggest.allow_hosted and without req.NoHostedEmbedding);
// otherwise it is skipped silently and
// the draft's text reaches no embedder. The server redacts secret shapes
// from the text before embedding, whatever the client redacted. The
// owner's hits carry their stance from the rows the legs read, so it
// costs no read per row; no other caller's hits carry one, on the hit
// or on its Object.
func (s *Service) RelatedToDraft(ctx context.Context, req RelatedRequest, sem retrieval.SemanticSource) (*RelatedResult, error) {
	url, limit, err := validateRelated(req)
	if err != nil {
		return nil, err
	}
	// req.Profile is a lens: it narrows no leg.

	v, ok := sharing.FromContext(ctx)
	res := &RelatedResult{Embedding: SuggestModelNone, owner: ok && v.IsUnrestricted()}
	seen := map[string]bool{}
	add := func(objs []*storage.KnowledgeObject, reason string) {
		for _, o := range objs {
			if len(res.Hits) == limit {
				return
			}
			if seen[o.ID] {
				continue
			}
			seen[o.ID] = true
			res.Hits = append(res.Hits, relatedHit(o, reason, res.owner))
		}
	}
	newest := storage.ObjectFilter{Sort: "created_at", Dir: "desc"}

	same := newest
	same.Source, same.Limit = url, limit
	objs, total, err := s.Store(ctx).Objects().List(ctx, same)
	if err != nil {
		return nil, fmt.Errorf("related same source: %w", err)
	}
	if len(objs) > 0 {
		res.SeenBefore = &SeenBefore{ObjectID: objs[0].ID, CapturedAt: objs[0].CreatedAt, Count: total}
	}
	add(objs, RelatedSameSource)

	if node := mentionNode(req.Mentions); node != nil && len(res.Hits) < limit {
		// Ask for enough rows to fill the limit after dropping the
		// objects already listed.
		f := newest
		f.Limit = limit + len(res.Hits)
		objs, _, err := s.Search.SearchNodeAs(ctx, s.viewer(ctx), s.Store(ctx).Objects(), node, f)
		if err != nil {
			return nil, fmt.Errorf("related shared mentions: %w", err)
		}
		add(objs, RelatedSharedMention)
	}

	// The answer names the server's embedder whether or not this request
	// embeds: a client that withholds its text keeps the kind it learned.
	emb := s.SuggestDraftEmbedding(ctx)
	res.Embedding = emb
	refused := emb == SuggestModelHosted && req.NoHostedEmbedding
	if text := relatedText(req.Title, req.Content); text != "" && emb != SuggestModelNone && !refused && len(res.Hits) < limit {
		objs, rep, err := sem.Similar(ctx, s.Store(ctx), text, storage.ObjectFilter{Limit: limit + len(res.Hits)})
		if err != nil {
			return nil, fmt.Errorf("related similar: %w", err)
		}
		if rep.OK() {
			add(objs, RelatedSimilar)
		}
	}
	return res, nil
}

// validateRelated checks a related request and returns its trimmed URL
// and its limit, RelatedDefaultLimit when the request sets none.
func validateRelated(req RelatedRequest) (url string, limit int, err error) {
	url = strings.TrimSpace(req.URL)
	switch {
	case url == "":
		return "", 0, fmt.Errorf("%w: url is required", ErrInvalidRelated)
	case req.Limit < 0 || req.Limit > RelatedMaxLimit:
		return "", 0, fmt.Errorf("%w: limit must be between 1 and %d", ErrInvalidRelated, RelatedMaxLimit)
	case len(req.Mentions) > RelatedMaxMentions:
		return "", 0, fmt.Errorf("%w: at most %d mentions", ErrInvalidRelated, RelatedMaxMentions)
	}
	if err := checkProfileName(req.Profile); err != nil {
		return "", 0, fmt.Errorf("%w: %w", ErrInvalidRelated, err)
	}
	limit = req.Limit
	if limit == 0 {
		limit = RelatedDefaultLimit
	}
	return url, limit, nil
}

// mentionNode is the search matching objects that mention any of the
// draft's entities, by their edge target; nil when none parses.
func mentionNode(ms []string) search.Node {
	var or search.OrNode
	dup := map[string]bool{}
	for _, m := range ms {
		u, ok := mentions.Parse(strings.TrimSpace(m))
		if !ok || storage.MentionSlug(u) == "" {
			continue
		}
		target := storage.MentionTarget(u)
		if dup[target] {
			continue
		}
		dup[target] = true
		or.Children = append(or.Children, search.ComparisonNode{Field: "mention", Operator: search.OpEq, Value: target})
	}
	if len(or.Children) == 0 {
		return nil
	}
	return or
}

// relatedText is the draft text the similar leg embeds: the title, then
// the content, secret shapes redacted as for suggest, then capped at
// relatedEmbedRunes. Redacting before the cap keeps a secret that
// straddles it from surviving as an unrecognized fragment.
func relatedText(title, content string) string {
	text := strings.TrimSpace(strings.TrimSpace(title) + "\n\n" + strings.TrimSpace(content))
	if text == "" {
		return ""
	}
	text = suggestRedactor.Text(text)
	if r := []rune(text); len(r) > relatedEmbedRunes {
		text = string(r[:relatedEmbedRunes])
	}
	return text
}

// relatedHit is the hit for o found by reason. The owner's carries o's
// stance; anyone else's carries no owner-private field, on the hit or on
// its Object.
func relatedHit(o *storage.KnowledgeObject, reason string, owner bool) RelatedHit {
	if owner {
		return RelatedHit{Object: o, Reason: reason, Stance: o.Stance}
	}
	// Defence in depth: the restricted render drops them already; blank
	// them here too.
	*o = storage.WithoutOwnerPrivate(*o)
	return RelatedHit{Object: o, Reason: reason}
}
