package service

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	neturl "net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ideacrafterslabs/ctxt/internal/events"
	"github.com/ideacrafterslabs/ctxt/internal/graph"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
	"github.com/ideacrafterslabs/ctxt/pkg/taxonomy"
)

// Item capture limits.
const (
	// MaxListPages bounds the pages one item capture names and the pages a
	// list object records.
	MaxListPages = 100
	// MaxListItemsPage bounds one page of ListItems; DefaultListItemsPage
	// is its size when none is asked for.
	MaxListItemsPage     = 500
	DefaultListItemsPage = 100
)

// Metadata keys of item captures. A list object keeps its list under
// MetadataList ({url, query, pages}); an item keeps its fields under
// metadata.data.item.
const (
	MetadataList = "list"
	itemDataKey  = "item"
)

// ErrListNotFound is a list the caller cannot see, an object that is not
// a list, or none at all: the three are not told apart. It wraps
// storage.ErrNotFound.
var ErrListNotFound = fmt.Errorf("list: %w", storage.ErrNotFound)

// ErrInvalidCursor is a ListItems or PageHighlights cursor this server
// did not hand out.
var ErrInvalidCursor = errors.New("invalid cursor")

// ItemList is the list an item was captured from: the list page's URL,
// the query it showed (search results), and the pages the items were
// collected over.
type ItemList struct {
	URL   string   `json:"url"`
	Query string   `json:"query,omitempty"`
	Pages []string `json:"pages,omitempty"`
}

// ItemFields are the fields the client mapped out of one item.
type ItemFields struct {
	Title   string `json:"title,omitempty"`
	Link    string `json:"link,omitempty"`
	Authors string `json:"authors,omitempty"`
	Date    string `json:"date,omitempty"`
	Summary string `json:"summary,omitempty"`
}

// ItemCapture is what an item capture adds to an analyze request: the
// item's source (its normalized link, else empty for ItemSource to
// derive), its fields and its list.
type ItemCapture struct {
	Source string
	Fields ItemFields
	List   ItemList
}

// ItemResult is what an item capture settled as. Existing is true when
// the item was already stored (AnalyzeResult.ObjectID names it and no
// job was enqueued). ListID is the caller's list object the item is
// linked to; "" only when the caller's own list key is held by an object
// it cannot see (a restricted caller whose shares do not show the list
// it created on an earlier item) or by an object that is not a list.
type ItemResult struct {
	AnalyzeResult
	ListID   string
	Existing bool
}

// ErrItemNoPrincipal is an item capture by a restricted caller with no
// principal: it has no list of its own (every such caller would share
// one key), so nothing is stored.
var ErrItemNoPrincipal = errors.New("item capture needs a caller with a principal")

// shortHash is the first 16 hex digits of SHA-256(s), as source keys of
// selections and elements carry it.
func shortHash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:8])
}

// ListSourceKey is the source key of the list object of (url, query)
// kept for principal: url + "#list", with ":" and the short hash of
// query when there is one, and "@" + the query-escaped principal for a
// restricted principal ("" for the owner). The escaped principal holds
// no "@" or "#", so a restricted principal's key never equals the
// owner's or another principal's.
func ListSourceKey(url, query, principal string) string {
	key := url + "#list"
	if query != "" {
		key += ":" + shortHash(query)
	}
	if principal != "" {
		key += "@" + neturl.QueryEscape(principal)
	}
	return key
}

// ErrReservedListKey is a capture whose source key, or the URL a stub
// page object would be keyed on, has the form of a list's source key
// (IsListSourceKey). It wraps ErrInvalidSubmission.
var ErrReservedListKey = fmt.Errorf("%w: reserved list key", ErrInvalidSubmission)

// listKeySuffix is the tail ListSourceKey writes after the list URL:
// "#list", ":" and 16 hex digits with a query, "@" and the escaped
// principal (no "#" or "@") for a restricted principal.
var listKeySuffix = regexp.MustCompile(`#list(:[0-9a-f]{16})?(@[^#@]*)?$`)

// IsListSourceKey reports whether key has the form ListSourceKey writes,
// with or without the query and principal parts. Only an item capture
// stores an object under such a key (its list); any other capture
// naming one, as source_key or as the URL a stub page object would be
// keyed on, is refused (ErrReservedListKey).
func IsListSourceKey(key string) bool { return listKeySuffix.MatchString(key) }

// ItemSource is the source key of an item: its source when the client
// sent one (the item's normalized link), else the list URL + "#item:" +
// the short hash of the item's content.
func ItemSource(source, listURL, content string) string {
	if source != "" {
		return source
	}
	return listURL + "#item:" + shortHash(content)
}

// listPrincipal is the principal whose list an item capture by the
// caller of ctx lands in: "" for the owner (and the system), the
// caller's principal for a restricted caller
// (storage.JobPrincipalUnresolved when it has none: CaptureItem refuses
// it).
func listPrincipal(ctx context.Context) string {
	principal, _ := submittingPrincipal(ctx)
	return principal
}

// validateItem refuses an item capture whose list or source cannot be
// keyed. principal is the list's (listPrincipal).
func validateItem(item ItemCapture, principal string) error {
	switch {
	case strings.TrimSpace(item.List.URL) == "":
		return fmt.Errorf("%w: list.url is required", ErrInvalidSubmission)
	case len(ListSourceKey(item.List.URL, item.List.Query, principal)) > MaxAnalyzeKeyBytes:
		return fmt.Errorf("%w: list.url is too long (a list key is at most %d bytes)", ErrInvalidSubmission, MaxAnalyzeKeyBytes)
	case len(item.Source) > MaxAnalyzeKeyBytes:
		return fmt.Errorf("%w: source is %d bytes, the limit is %d", ErrInvalidSubmission, len(item.Source), MaxAnalyzeKeyBytes)
	case IsListSourceKey(item.Source):
		return fmt.Errorf("%w: source has the form of a list's source key (…#list)", ErrReservedListKey)
	case len(item.List.Pages) > MaxListPages:
		return fmt.Errorf("%w: list.pages names %d pages, the limit is %d", ErrInvalidSubmission, len(item.List.Pages), MaxListPages)
	}
	for i, p := range item.List.Pages {
		if len(p) > MaxAnalyzeKeyBytes {
			return fmt.Errorf("%w: list.pages[%d] is %d bytes, the limit is %d", ErrInvalidSubmission, i, len(p), MaxAnalyzeKeyBytes)
		}
	}
	return nil
}

// data is the item's fields as metadata.data stores them: the non-empty
// ones under "item".
func (f ItemFields) data() map[string]any {
	m := map[string]any{}
	for k, v := range map[string]string{"title": f.Title, "link": f.Link, "authors": f.Authors, "date": f.Date, "summary": f.Summary} {
		if v != "" {
			m[k] = v
		}
	}
	return map[string]any{itemDataKey: m}
}

// captureItem captures one item of a list. req is the item as an analyze
// request (supplied content, its source and title); item adds its
// source, fields and list.
//
// The caller's list object of (list URL, query) in req's profile is
// looked up as the caller sees the store, and created on the first item
// (type list, the list under metadata.list, pages merged on later
// items). A restricted caller's list is its own: its key carries the
// caller's principal (ListSourceKey), so it never meets the owner's list
// or another principal's, and what the caller is answered does not
// depend on whether someone else captured the same list. When the
// caller's own key is held by an object it cannot see, or by one that is
// not a list, nothing is linked. An item source of the list-key form is
// refused (ErrReservedListKey).
//
// An item with encrypt or encrypt_scope keeps no fields: they would be
// stored in clear (metadata is not sealed), so they are dropped and the
// item's display source is the list URL, not fields.link. Its content
// is sealed as on any capture; its source key is stored in clear, as
// every capture's is.
//
// An item the caller already sees under its source key (ItemSource) is
// not stored again: it is linked to the list and its ID returned with
// Existing set, no job. Otherwise the item is enqueued like any capture,
// keyed on its source, and the worker links it into the list (contains,
// contained-in back) once stored.
func (s *Service) captureItem(ctx context.Context, t admitTicket, req AnalyzeRequest, item ItemCapture) (ItemResult, error) {
	principal := listPrincipal(ctx)
	if principal == storage.JobPrincipalUnresolved {
		return ItemResult{}, fmt.Errorf("capture item: %w", ErrItemNoPrincipal)
	}
	if err := validateItem(item, principal); err != nil {
		return ItemResult{}, fmt.Errorf("capture item: %w", err)
	}
	// The list object is sourced at the list's URL and keyed on it.
	if err := storage.RefuseAuthorityLabel(ctx, storage.LabelField{Name: "list.url", Value: item.List.URL}); err != nil {
		return ItemResult{}, fmt.Errorf("capture item: %w", err)
	}
	req.SourceKey = ItemSource(item.Source, item.List.URL, req.Content)
	if req.Encrypt || strings.TrimSpace(req.EncryptScope) != "" {
		req.Data, req.SourceTitle, req.Source = nil, "", item.List.URL
	} else {
		req.Data = item.Fields.data()
	}
	// Checked before the list is written: a refused submission (a stance
	// from a restricted principal, a hint the tag rule refuses) creates
	// no list.
	if _, _, err := s.prepareSubmission(ctx, req); err != nil {
		return ItemResult{}, fmt.Errorf("capture item: %w", err)
	}
	listID, err := s.itemList(ctx, item.List, principal, req.Profile)
	if err != nil {
		return ItemResult{}, err
	}
	existing, err := s.visibleBySourceKey(ctx, req.SourceKey, req.Profile)
	if err != nil {
		return ItemResult{}, fmt.Errorf("capture item: %w", err)
	}
	if existing != "" {
		if listID != "" && listID != existing {
			if err := s.linkIntoList(ctx, listID, existing); err != nil {
				return ItemResult{}, err
			}
		}
		return ItemResult{AnalyzeResult: AnalyzeResult{ObjectID: existing}, ListID: listID, Existing: true}, nil
	}
	req.listOf = listID
	res, err := s.analyzeAdmitted(ctx, t, req)
	if err != nil {
		return ItemResult{}, err
	}
	return ItemResult{AnalyzeResult: res, ListID: listID}, nil
}

// linkIntoList links item into list: contains, and contained-in back.
// A list that is not a list object links nothing, as in the worker: only
// a list contains. Edges already there are kept.
func (s *Service) linkIntoList(ctx context.Context, list, item string) error {
	obj, err := s.Store(ctx).Objects().Get(ctx, list)
	if err != nil {
		return fmt.Errorf("capture item: list link: %w", err)
	}
	if obj.Type != taxonomy.TypeList {
		slog.WarnContext(ctx, "capture item: list link: not a list; not linked", "object", list)
		return nil
	}
	now := time.Now().UTC()
	edge := func(from string, typ graph.LinkType, to string) *storage.Edge {
		return &storage.Edge{
			ID: uuid.NewString(), FromType: storage.EdgeEndpointObject, FromID: from,
			ToType: storage.EdgeEndpointObject, ToID: to, EdgeType: string(typ), Weight: 1, CreatedAt: now,
		}
	}
	if _, err := s.Store(ctx).Edges().CreateMissing(ctx, []*storage.Edge{
		edge(list, graph.LinkContains, item),
		edge(item, graph.LinkContainedIn, list),
	}); err != nil {
		return fmt.Errorf("capture item: list link: %w", err)
	}
	return nil
}

// itemList is the ID of principal's list object of l in profile the
// caller sees, a new one when its key is free, or "" when the key is
// held by an object the caller cannot see or by one that is not a list
// (a list key is reserved to item captures, IsListSourceKey; an object
// that got there anyway is never taken for the list). The pages of l the
// list object does not record yet are added to it.
func (s *Service) itemList(ctx context.Context, l ItemList, principal, profile string) (string, error) {
	key := ListSourceKey(l.URL, l.Query, principal)
	obj, err := s.visibleObjectBySourceKey(ctx, key, profile)
	if err != nil {
		return "", fmt.Errorf("capture item: list: %w", err)
	}
	if obj == nil {
		id, created, err := s.createList(ctx, l, key, profile)
		if err != nil || created || id == "" {
			return id, err
		}
		if obj, err = s.Store(ctx).Objects().Get(ctx, id); err != nil {
			return "", fmt.Errorf("capture item: list %q: %w", key, err)
		}
	}
	if obj.Type != taxonomy.TypeList {
		return "", nil
	}
	s.mergeListPages(ctx, obj, l.Pages)
	return obj.ID, nil
}

// createList stores the list object of l under key. created is false
// when the key is taken (the list's ID is returned when the caller sees
// it and it is a list, else "").
func (s *Service) createList(ctx context.Context, l ItemList, key, profile string) (id string, created bool, err error) {
	now := time.Now().UTC().Truncate(time.Second)
	list := &storage.KnowledgeObject{
		ID:          uuid.NewString(),
		Type:        taxonomy.TypeList,
		Source:      l.URL,
		SourceKey:   key,
		ProfileID:   profile,
		Status:      storage.ObjectStatusActive,
		ContentHash: storageutil.ContentHash("", key),
		Metadata:    map[string]any{MetadataList: listMetadata(l.URL, l.Query, mergePages(nil, l.Pages))},
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if l.Query != "" {
		list.Summaries = []string{l.Query}
	}
	cctx, ev := s.announce(ctx, events.TopicObjectIngested, "service.capture", list.ID, events.ObjectIngestedPayload{
		ObjectID: list.ID, Type: list.Type, Source: list.Source, SourceKey: list.SourceKey, ProfileID: list.ProfileID,
	})
	err = s.Store(cctx).Objects().Create(cctx, list)
	if errors.Is(err, storage.ErrAlreadyExists) {
		held, err := s.visibleObjectBySourceKey(ctx, key, profile)
		if err != nil || held == nil || held.Type != taxonomy.TypeList {
			return "", false, err
		}
		return held.ID, false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("capture item: list object: %w", err)
	}
	s.publish(ctx, ev)
	return list.ID, true, nil
}

func listMetadata(url, query string, pages []string) map[string]any {
	m := map[string]any{"url": url, "pages": pages}
	if query != "" {
		m["query"] = query
	}
	return m
}

// mergePages is have with the pages of add it lacks appended, in order,
// at most MaxListPages in all.
func mergePages(have, add []string) []string {
	out := slices.Clone(have)
	if out == nil {
		out = []string{}
	}
	for _, p := range add {
		if len(out) >= MaxListPages {
			break
		}
		if p != "" && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// listPages is the pages a list object records.
func listPages(obj *storage.KnowledgeObject) []string {
	m, _ := obj.Metadata[MetadataList].(map[string]any)
	var out []string
	switch ps := m["pages"].(type) {
	case []string:
		out = ps
	case []any:
		for _, p := range ps {
			if s, ok := p.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}

// mergeListPages records on list, as the caller read it, the pages it
// lacks. The write lands on the stored row (writeTarget): a restricted
// caller's copy is rendered, and written back it would erase what the
// render leaves out. The pages are a record of what was collected, not
// the capture: a failed write is logged and the capture goes on.
func (s *Service) mergeListPages(ctx context.Context, list *storage.KnowledgeObject, pages []string) {
	if len(mergePages(listPages(list), pages)) == len(listPages(list)) {
		return
	}
	row, drv, err := s.writeTarget(ctx, list)
	if err != nil {
		slog.WarnContext(ctx, "capture item: list pages not recorded", "list", list.ID, "class", storage.ErrorClass(err))
		slog.DebugContext(ctx, "capture item: list pages not recorded", "list", list.ID, "err", err)
		return
	}
	if !setListPages(row, pages) {
		return
	}
	uctx, ev := s.announce(ctx, events.TopicObjectUpdated, "service.capture", row.ID, events.ObjectUpdatedPayload{
		ObjectID: row.ID, Type: row.Type, Fields: []string{"metadata"},
	})
	if err := drv.Objects().Update(uctx, row); err != nil {
		slog.WarnContext(ctx, "capture item: list pages not recorded", "list", row.ID, "class", storage.ErrorClass(err))
		slog.DebugContext(ctx, "capture item: list pages not recorded", "list", row.ID, "err", err)
		return
	}
	s.publish(ctx, ev)
}

// setListPages merges pages into list's recorded pages and reports
// whether any was new.
func setListPages(list *storage.KnowledgeObject, pages []string) bool {
	have := listPages(list)
	merged := mergePages(have, pages)
	if len(merged) == len(have) {
		return false
	}
	m, _ := list.Metadata[MetadataList].(map[string]any)
	url, _ := m["url"].(string)
	query, _ := m["query"].(string)
	if url == "" {
		url = list.Source
	}
	if list.Metadata == nil {
		list.Metadata = map[string]any{}
	}
	list.Metadata[MetadataList] = listMetadata(url, query, merged)
	list.UpdatedAt = time.Now().UTC()
	return true
}

// ListItem is one item of a list: the object, its source key (what an
// item capture names as source) and when it was stored.
type ListItem struct {
	ObjectID  string    `json:"object_id"`
	Source    string    `json:"source"`
	CreatedAt time.Time `json:"created_at"`
}

// ListItemsQuery selects a page of a list's items: only the item under
// Source when set (an exact match on its source key), after Cursor (a
// NextCursor of an earlier page), at most Limit (DefaultListItemsPage
// when 0, MaxListItemsPage at most).
type ListItemsQuery struct {
	Source string
	Cursor string
	Limit  int
}

// ListItemsResult is one page of ListItems, the body GET
// /lists/{id}/items serves: the items ([] when none) and the cursor of
// the next page (null on the last).
type ListItemsResult struct {
	Data       []ListItem `json:"data"`
	NextCursor *string    `json:"next_cursor"`
}

// ListItems returns the items of the list object listID the caller sees,
// oldest first (created_at, then ID), and the cursor of the next page,
// nil when this page is the last. A source over MaxPageSourceBytes is
// *ParamError. A list the caller cannot see, an object that is not a
// list and no object at all are all ErrListNotFound; an item hidden from
// the caller is not listed and not counted, so a source lookup cannot
// tell a hidden item from none.
func (s *Service) ListItems(ctx context.Context, listID string, q ListItemsQuery) (ListItemsResult, error) {
	if err := checkPageSource(q.Source); err != nil {
		return ListItemsResult{}, err
	}
	items, next, err := s.listItems(ctx, listID, q)
	if err != nil {
		return ListItemsResult{}, err
	}
	res := ListItemsResult{Data: items}
	if next != "" {
		res.NextCursor = &next
	}
	return res, nil
}

// listItems is a page of ListItems as rows and the next cursor, "" on
// the last page.
func (s *Service) listItems(ctx context.Context, listID string, q ListItemsQuery) ([]ListItem, string, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = DefaultListItemsPage
	}
	limit = min(limit, MaxListItemsPage)
	after, err := decodeItemsCursor(q.Cursor)
	if err != nil {
		return nil, "", err
	}
	st := s.Store(ctx)
	list, err := st.Objects().Get(ctx, listID)
	if errors.Is(err, storage.ErrNotFound) || (err == nil && (list == nil || list.Type != taxonomy.TypeList)) {
		return nil, "", fmt.Errorf("%w: %q", ErrListNotFound, listID)
	}
	if err != nil {
		return nil, "", fmt.Errorf("list items: %w", err)
	}
	edges, err := st.Edges().ListFrom(ctx, storage.EdgeEndpointObject, listID)
	if err != nil {
		return nil, "", fmt.Errorf("list items: %w", err)
	}
	var ids []string
	for _, e := range edges {
		if e.EdgeType == string(graph.LinkContains) && e.ToType == storage.EdgeEndpointObject && !slices.Contains(ids, e.ToID) {
			ids = append(ids, e.ToID)
		}
	}
	if len(ids) == 0 {
		return []ListItem{}, "", nil
	}
	rows, _, err := st.Objects().List(ctx, storage.ObjectFilter{IDs: ids, SourceKey: q.Source, Limit: len(ids)})
	if err != nil {
		return nil, "", fmt.Errorf("list items: %w", err)
	}
	items := make([]ListItem, 0, len(rows))
	for _, o := range rows {
		it := ListItem{ObjectID: o.ID, Source: o.SourceKey, CreatedAt: o.CreatedAt.UTC()}
		if after != nil && !after.before(it) {
			continue
		}
		items = append(items, it)
	}
	slices.SortFunc(items, func(a, b ListItem) int {
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ObjectID, b.ObjectID)
	})
	if len(items) <= limit {
		return items, "", nil
	}
	items = items[:limit]
	return items, encodeItemsCursor(items[limit-1]), nil
}

// itemsCursor is the position of the last item of a page.
type itemsCursor struct {
	at time.Time
	id string
}

// before reports whether the cursor's item sorts before it.
func (c *itemsCursor) before(it ListItem) bool {
	if cmp := c.at.Compare(it.CreatedAt); cmp != 0 {
		return cmp < 0
	}
	return c.id < it.ObjectID
}

// encodeItemsCursor is the opaque cursor after it.
func encodeItemsCursor(it ListItem) string {
	return base64.RawURLEncoding.EncodeToString([]byte(it.CreatedAt.UTC().Format(time.RFC3339Nano) + "|" + it.ObjectID))
}

func decodeItemsCursor(s string) (*itemsCursor, error) {
	if s == "" {
		return nil, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, ErrInvalidCursor
	}
	at, id, ok := strings.Cut(string(raw), "|")
	if !ok || id == "" {
		return nil, ErrInvalidCursor
	}
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return nil, ErrInvalidCursor
	}
	return &itemsCursor{at: t, id: id}, nil
}
