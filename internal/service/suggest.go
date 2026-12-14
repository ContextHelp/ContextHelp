package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/ambient/redact"
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/taglabel"
)

// Suggestion kinds.
const (
	SuggestKindTag     = "tag"
	SuggestKindMention = "mention"
)

// Suggestion limits.
const (
	SuggestDefaultLimit = 10
	SuggestMaxLimit     = 50
	// suggestContentBytes is how much of the content is read.
	suggestContentBytes = 256 << 10
	// suggestVocabCap bounds the tags and entities matched against text.
	suggestVocabCap = 5000
	// suggestQueryCap bounds the rows a query-only lookup ranks.
	suggestQueryCap = 100
	// defaultSuggestModelTimeout bounds the model call: suggestions must
	// arrive while the capture form is open.
	defaultSuggestModelTimeout = time.Second
)

// Ranking weights (see rankSuggestions).
const (
	weightRelevance = 0.7
	weightUsage     = 0.3
	boostProfile    = 0.1
	boostModel      = 0.15
	// literalMention is the evidence of a literal @namespace.name.
	literalMention = 2 * weightTitle
	// newValueBase is the base score of the model's first new value;
	// each later one scores a little less, never below newValueFloor.
	newValueBase  = 0.5
	newValueStep  = 0.02
	newValueFloor = 0.1
	// feedbackSway is how far feedback moves a score: at most by half.
	feedbackSway = 0.5
)

// ErrInvalidSuggest is a suggestion or feedback request the caller must
// fix.
var ErrInvalidSuggest = errors.New("invalid suggestion request")

// Model kinds: the model a suggestion's draft was sent to
// (SuggestResult.Model), or would be (SuggestDraftModel); and the
// embedder related and seen-before would use on a draft
// (SuggestDraftEmbedding).
const (
	SuggestModelNone   = "none"
	SuggestModelLocal  = "local"
	SuggestModelHosted = "hosted"
)

// suggestRedactor scrubs secret shapes from a draft before any model
// call: clients redact too, but the server does not rely on it.
var suggestRedactor = redact.New()

// WithSuggestModel gives the service the model suggestions ask for new
// values (providers.llm); hosted reports that it sends text to a third
// party (providers.Factory.LLMHosted). Without one, or with the stub,
// suggestions are existing tags and entities only. A hosted model is
// asked only when providers.suggest.allow_hosted is set.
func WithSuggestModel(llm providers.LLMProvider, hosted bool) Option {
	return func(s *Service) { s.suggestModel, s.suggestModelHosted = llm, hosted }
}

// SuggestEmbedder reports the embedder related and seen-before would
// embed a draft with: ok when one is usable, hosted when it sends text
// to a third party (providers.Factory.EmbeddingHosted). It calls no
// embedder.
type SuggestEmbedder func(ctx context.Context) (ok, hosted bool)

// WithSuggestEmbedder gives the service the embedder report suggest
// answers disclose (SuggestDraftEmbedding). Without one, the embedding
// kind is none.
func WithSuggestEmbedder(e SuggestEmbedder) Option {
	return func(s *Service) { s.suggestEmbedder = e }
}

// WithSuggestModelTimeout bounds one suggestion model call; zero or
// less keeps the default (one second).
func WithSuggestModelTimeout(d time.Duration) Option {
	return func(s *Service) { s.suggestModelTimeout = d }
}

// SuggestRequest asks for tag or mention suggestions: for Query (a
// query-only lookup, autocomplete) when set, else for the draft made of
// Content, Title and URL. The draft is read and dropped: nothing of it
// is stored.
type SuggestRequest struct {
	Kind    string
	Query   string
	Content string
	Title   string
	URL     string
	Profile string
	Limit   int
	// Visible keeps entities whose namespace it accepts (the inbound
	// entitlement gate); nil keeps all.
	Visible func(namespace string) bool
	// NoHostedModel keeps the draft from a hosted model whatever the
	// server allows: the draft then goes to no model (SuggestResult.Model
	// is SuggestModelNone) and the rows are matches only. A local model
	// is not affected. A client without its user's opt-in for a hosted
	// model sets it.
	NoHostedModel bool
}

// SuggestDraftWire is the body of POST /api/v1/suggest/{tags,mentions}
// (ADR-093 §3): exactly its fields. The kind and the entity gate come
// from the route. Nothing of it is stored or logged.
type SuggestDraftWire struct {
	Content string `json:"content"`
	URL     string `json:"url"`
	Title   string `json:"title"`
	Profile string `json:"profile"`
	Limit   int    `json:"limit"`
	// NoHostedModel is SuggestRequest.NoHostedModel; left out when
	// false.
	NoHostedModel bool `json:"no_hosted_model,omitempty"`
}

// Suggestion is one suggested tag or mention.
type Suggestion struct {
	Value    string  `json:"value"`
	Kind     string  `json:"kind"`
	Existing bool    `json:"existing"`
	Score    float64 `json:"score"`
	Count    int     `json:"count"`
}

// SuggestResult is a request's suggestions, the model and the embedder
// (each SuggestModelNone, SuggestModelLocal or SuggestModelHosted). It
// marshals as the served body: {"data","model","embedding"}.
type SuggestResult struct {
	Rows []Suggestion
	// Model is, for a draft, the model it was sent to; for a query, the
	// model a draft from the same caller would be sent to
	// (SuggestDraftModel).
	Model string
	// Embedding is the embedder related and seen-before would use on a
	// draft from the caller (SuggestDraftEmbedding); suggest itself
	// embeds nothing.
	Embedding string
}

// MarshalJSON writes the served body; data is [] rather than null.
func (r SuggestResult) MarshalJSON() ([]byte, error) {
	rows := r.Rows
	if rows == nil {
		rows = []Suggestion{}
	}
	return json.Marshal(struct {
		Data      []Suggestion `json:"data"`
		Model     string       `json:"model"`
		Embedding string       `json:"embedding"`
	}{rows, r.Model, r.Embedding})
}

// UnmarshalJSON reads a served body back.
func (r *SuggestResult) UnmarshalJSON(b []byte) error {
	var v struct {
		Data      []Suggestion `json:"data"`
		Model     string       `json:"model"`
		Embedding string       `json:"embedding"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*r = SuggestResult{Rows: v.Data, Model: v.Model, Embedding: v.Embedding}
	return nil
}

// SuggestDraft is Suggest for a POST body: kind and visible come from
// the route, everything else from w.
func (s *Service) SuggestDraft(ctx context.Context, kind string, w SuggestDraftWire, visible func(string) bool) (SuggestResult, error) {
	return s.Suggest(ctx, SuggestRequest{
		Kind: kind, Content: w.Content, Title: w.Title, URL: w.URL,
		Profile: w.Profile, Limit: w.Limit, Visible: visible, NoHostedModel: w.NoHostedModel,
	})
}

// candidate is a value on its way to a Suggestion.
type candidate struct {
	value    string
	key      string // feedback key
	existing bool
	evidence float64 // where and how often it occurs (existing)
	base     float64 // the starting score (new)
	count    int
	boost    float64
}

// Suggest returns the request's suggestions, existing values first, the
// model and the embedder. A model is asked only for a draft, only by the
// owner, only when one is configured (a hosted one only with
// providers.suggest.allow_hosted and without req.NoHostedModel), and
// only with the draft redacted; one that fails or exceeds its time bound
// is no model.
func (s *Service) Suggest(ctx context.Context, req SuggestRequest) (SuggestResult, error) {
	prof, err := s.checkSuggest(ctx, &req)
	if err != nil {
		return SuggestResult{}, err
	}
	var model *suggestCall
	if req.Query == "" {
		model = s.draftModel(ctx, req)
	}
	var cands []*candidate
	switch {
	case req.Kind == SuggestKindTag && req.Query != "":
		cands, err = s.queryTags(ctx, req, prof)
	case req.Kind == SuggestKindTag:
		cands, err = s.draftTags(ctx, req, prof, model)
	case req.Query != "":
		cands, err = s.queryMentions(ctx, req, prof)
	default:
		cands, err = s.draftMentions(ctx, req, prof, model)
	}
	if err != nil {
		return SuggestResult{}, fmt.Errorf("suggest %ss: %w", req.Kind, err)
	}
	res := SuggestResult{
		Rows:      s.rankSuggestions(ctx, req.Kind, cands, req.Limit),
		Model:     model.used(),
		Embedding: s.SuggestDraftEmbedding(ctx),
	}
	if req.Query != "" {
		res.Model = s.callerModel(ctx, req.NoHostedModel).kind()
	}
	return res, nil
}

// checkSuggest validates req, fills its default limit, trims its query
// and returns its profile (zero when none is named). A profile is the
// owner's configuration: for any other caller the name is ignored, as
// if none were named, and never refused as unknown, so its terms and
// namespaces stay private and an unknown name tells nothing (as on
// related, where a profile is a lens). A name that breaks the profile
// name rule is refused for every caller: its shape alone decides.
func (s *Service) checkSuggest(ctx context.Context, req *SuggestRequest) (config.FocusProfile, error) {
	if req.Kind != SuggestKindTag && req.Kind != SuggestKindMention {
		return config.FocusProfile{}, fmt.Errorf("%w: kind %q: want tag or mention", ErrInvalidSuggest, req.Kind)
	}
	switch {
	case req.Limit == 0:
		req.Limit = SuggestDefaultLimit
	case req.Limit < 1 || req.Limit > SuggestMaxLimit:
		return config.FocusProfile{}, fmt.Errorf("%w: limit %d: want 1 to %d", ErrInvalidSuggest, req.Limit, SuggestMaxLimit)
	}
	req.Query = strings.TrimSpace(req.Query)
	if req.Query == "" && strings.TrimSpace(req.Content+req.Title+req.URL) == "" {
		return config.FocusProfile{}, fmt.Errorf("%w: nothing to suggest for: give content, title or url", ErrInvalidSuggest)
	}
	if err := checkProfileName(req.Profile); err != nil {
		return config.FocusProfile{}, fmt.Errorf("%w: %w", ErrInvalidSuggest, err)
	}
	if v, ok := sharing.FromContext(ctx); !ok || !v.IsUnrestricted() {
		req.Profile = ""
	}
	if req.Profile == "" {
		return config.FocusProfile{}, nil
	}
	prof, ok := s.profile(req.Profile)
	if !ok {
		return config.FocusProfile{}, fmt.Errorf("%w: unknown profile %q", ErrInvalidSuggest, req.Profile)
	}
	return prof, nil
}

// profileVocabulary is the profile's tags and topic vocabulary.
func profileVocabulary(p config.FocusProfile) []string {
	return slices.Concat(p.Tags, p.Schema.TopicVocabulary)
}

// queryTags is the existing tags and profile terms starting with the
// query; an exact match fits best.
func (s *Service) queryTags(ctx context.Context, req SuggestRequest, prof config.FocusProfile) ([]*candidate, error) {
	tags, err := s.TagCounts(ctx, req.Query, suggestQueryCap)
	if err != nil {
		return nil, err
	}
	want := taglabel.MatchKey(req.Query)
	fit := func(key string) float64 {
		if key == want {
			return 1
		}
		return 0.5
	}
	byKey := map[string]*candidate{}
	var out []*candidate
	for _, t := range tags {
		c := &candidate{value: t.Label, key: taglabel.MatchKey(t.Label), existing: true, count: t.Count}
		c.evidence = fit(c.key)
		byKey[c.key] = c
		out = append(out, c)
	}
	prefix := taglabel.MatchPrefix(req.Query)
	for _, term := range profileVocabulary(prof) {
		key := taglabel.MatchKey(term)
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		c, ok := byKey[key]
		if !ok {
			c = &candidate{value: term, key: key, existing: true, evidence: fit(key)}
			byKey[key] = c
			out = append(out, c)
		}
		c.boost = boostProfile
	}
	return out, nil
}

// draftTags is the existing tags and profile terms the draft names,
// plus, with a model, the tags it proposes.
func (s *Service) draftTags(ctx context.Context, req SuggestRequest, prof config.FocusProfile, model *suggestCall) ([]*candidate, error) {
	tags, err := s.TagCounts(ctx, "", suggestVocabCap)
	if err != nil {
		return nil, err
	}
	ev := newEvidence(req.Title, req.Content, req.URL, suggestContentBytes)
	vocab := make(map[string]*candidate, len(tags))
	for _, t := range tags {
		key := taglabel.MatchKey(t.Label)
		vocab[key] = &candidate{value: t.Label, key: key, existing: true, count: t.Count}
	}
	for _, term := range profileVocabulary(prof) {
		key := taglabel.MatchKey(term)
		c, ok := vocab[key]
		if !ok {
			c = &candidate{value: term, key: key, existing: true}
			vocab[key] = c
		}
		c.boost = boostProfile
	}
	picked := map[string]*candidate{}
	for key, c := range vocab {
		if taglabel.Prefixed(c.value) {
			continue
		}
		if w := ev.weight(c.value); w > 0 {
			c.evidence = w
			picked[key] = c
		}
	}
	for i, label := range s.modelTags(ctx, req, model) {
		key := taglabel.MatchKey(label)
		if c, ok := vocab[key]; ok {
			c.boost += boostModel
			picked[key] = c
			continue
		}
		if _, ok := picked[key]; ok || taglabel.Check(label) != nil {
			continue
		}
		picked[key] = &candidate{value: label, key: key, base: newValueScore(i)}
	}
	return mapValues(picked), nil
}

// modelTags is the tags the model proposes for the draft, in its order;
// nil without a model, on failure or past the time bound.
func (s *Service) modelTags(ctx context.Context, req SuggestRequest, model *suggestCall) []string {
	if model == nil {
		return nil
	}
	mctx, cancel := context.WithTimeout(ctx, s.suggestTimeout())
	defer cancel()
	draft := &storage.KnowledgeObject{RawContent: draftText(req)}
	if _, err := steps.NewTaggerWithLLM(model).Run(mctx, draft); err != nil {
		// The error class only: a provider error may quote the prompt.
		slog.Debug("suggest: model tags unavailable", "err_type", fmt.Sprintf("%T", err))
		return nil
	}
	var out []string
	for _, t := range draft.Tags {
		if t.Source == "llm" {
			out = append(out, t.Label)
		}
	}
	return out
}

// rankSuggestions scores cands and returns the best limit of them,
// existing first. An existing value scores by its evidence (relative to
// the best, log-damped) and its usage (likewise); a new one starts from
// its base. Profile and model boosts add; the caller's feedback then
// moves the score by up to feedbackSway either way.
func (s *Service) rankSuggestions(ctx context.Context, kind string, cands []*candidate, limit int) []Suggestion {
	var maxEv float64
	maxCount := 0
	keys := make([]string, 0, len(cands))
	for _, c := range cands {
		keys = append(keys, c.key)
		if c.existing {
			maxEv = math.Max(maxEv, c.evidence)
			maxCount = max(maxCount, c.count)
		}
	}
	tallies := s.suggestTallies(ctx, kind, keys)
	out := make([]Suggestion, 0, len(cands))
	for _, c := range cands {
		score := c.base
		if c.existing {
			score = weightRelevance*damp(c.evidence, maxEv) + weightUsage*damp(float64(c.count), float64(maxCount))
		}
		score += c.boost
		if t, ok := tallies[c.key]; ok {
			score *= 1 + feedbackSway*float64(t.Accepted-t.Dismissed)/float64(t.Accepted+t.Dismissed+2)
		}
		out = append(out, Suggestion{
			Value: c.value, Kind: kind, Existing: c.existing, Count: c.count,
			Score: math.Round(math.Min(1, math.Max(0, score))*1e4) / 1e4,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		switch {
		case a.Existing != b.Existing:
			return a.Existing
		case a.Score != b.Score:
			return a.Score > b.Score
		case a.Count != b.Count:
			return a.Count > b.Count
		}
		return a.Value < b.Value
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// damp is v relative to maxV on a log scale, 0 to 1.
func damp(v, maxV float64) float64 {
	if maxV <= 0 || v <= 0 {
		return 0
	}
	return math.Log1p(v) / math.Log1p(maxV)
}

func newValueScore(i int) float64 {
	return math.Max(newValueFloor, newValueBase-newValueStep*float64(i))
}

func mapValues(m map[string]*candidate) []*candidate {
	out := make([]*candidate, 0, len(m))
	for _, c := range m {
		out = append(out, c)
	}
	return out
}

// draftText is the text the model and the extractor read: the title,
// then the content, secret shapes redacted, then cut to
// suggestContentBytes. Never the URL. Redacting before the cut keeps a
// secret that straddles it from surviving as an unrecognized fragment.
// Each step cuts it again to its own model input cap
// (steps.TaggerLLMInputBytes, steps.EntityLLMInputBytes).
func draftText(req SuggestRequest) string {
	text := req.Content
	if req.Title != "" {
		text = req.Title + "\n\n" + text
	}
	text = suggestRedactor.Text(text)
	if len(text) > suggestContentBytes {
		text = strings.ToValidUTF8(text[:suggestContentBytes], "")
	}
	return text
}

// draftModel is the model req's draft may be sent to, nil when none
// may: there is no content, or callerModel says none.
func (s *Service) draftModel(ctx context.Context, req SuggestRequest) *suggestCall {
	if req.Content == "" {
		return nil
	}
	return s.callerModel(ctx, req.NoHostedModel)
}

// callerModel is the model a draft from ctx's caller may be sent to, nil
// when none may: no usable model, the caller is not the owner, or the
// model is hosted and either providers.suggest.allow_hosted is off or
// the request refuses a hosted model (noHosted).
func (s *Service) callerModel(ctx context.Context, noHosted bool) *suggestCall {
	if !providers.LLMUsable(s.suggestModel) {
		return nil
	}
	if v, ok := sharing.FromContext(ctx); !ok || !v.IsUnrestricted() {
		return nil
	}
	if s.suggestModelHosted && (noHosted || !s.Cfg.Providers.Suggest.AllowHosted) {
		return nil
	}
	return &suggestCall{llm: s.suggestModel, hosted: s.suggestModelHosted}
}

// SuggestDraftModel is the model a draft suggestion request from ctx's
// caller would be sent to: SuggestModelLocal or SuggestModelHosted, or
// SuggestModelNone when none would (no usable model, a restricted
// caller, or a hosted model without providers.suggest.allow_hosted). It
// lets a client disclose the model before sending any draft; it calls
// no model. A draft too short for a step's model call may still go
// unsent (SuggestResult.Model then says none).
func (s *Service) SuggestDraftModel(ctx context.Context) string {
	return s.callerModel(ctx, false).kind()
}

// SuggestDraftEmbedding is the embedder related and seen-before would
// use on draft content from ctx's caller: SuggestModelLocal or
// SuggestModelHosted, or SuggestModelNone when none may (no usable
// embedder, a restricted caller, or a hosted embedder without
// providers.suggest.allow_hosted, the flag the suggest model shares).
// It lets a client disclose the embedder before sending any draft; it
// embeds nothing.
func (s *Service) SuggestDraftEmbedding(ctx context.Context) string {
	if s.suggestEmbedder == nil {
		return SuggestModelNone
	}
	if v, ok := sharing.FromContext(ctx); !ok || !v.IsUnrestricted() {
		return SuggestModelNone
	}
	ok, hosted := s.suggestEmbedder(ctx)
	switch {
	case !ok:
		return SuggestModelNone
	case !hosted:
		return SuggestModelLocal
	case s.Cfg.Providers.Suggest.AllowHosted:
		return SuggestModelHosted
	}
	return SuggestModelNone
}

func (s *Service) suggestTimeout() time.Duration {
	if s.suggestModelTimeout > 0 {
		return s.suggestModelTimeout
	}
	return defaultSuggestModelTimeout
}
