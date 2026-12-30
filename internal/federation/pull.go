package federation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/migrate"
	"github.com/ideacrafterslabs/ctxt/internal/projection"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// ErrPullUnauthorized is wrapped by a pull the publisher refused with
// 401 or 403: the key is wrong, expired or revoked. The puller does not
// retry it; the operator mints a new key on the publisher.
var ErrPullUnauthorized = errors.New("publisher refused the pull key")

// RateLimitedError is a pull the publisher answered 429 to. RetryAfter
// is the wait the publisher asked for (Retry-After), or
// defaultPullRetryAfter when it named none.
type RateLimitedError struct {
	RetryAfter time.Duration
}

func (e *RateLimitedError) Error() string {
	return fmt.Sprintf("publisher rate limited the pull; retry after %s", e.RetryAfter)
}

const (
	// defaultPullRetryAfter is the wait after a 429 with no usable
	// Retry-After.
	defaultPullRetryAfter = time.Minute
	// maxPullRetryAfter caps a publisher's Retry-After: a puller that
	// sleeps for days on one header would look stuck.
	maxPullRetryAfter = time.Hour
	pullTimeout       = 30 * time.Second
	// maxPullBody caps one page response.
	maxPullBody = 256 << 20

	// PullOriginKey is the metadata key of a pulled object's
	// provenance: an object with {instance, pull, object_id} came from
	// the publisher instance, not from this one.
	PullOriginKey = "pulled_from"
)

// PullCursorKey is the watermark-store key of the named pull entry's
// cursor: the publisher's change sequence of the last page stored. It
// never collides with a push target's watermark, which is stored under
// the bare federation name.
func PullCursorKey(name string) string { return "pull/" + name }

// PullSyncer pulls from one publisher instance as an ordinary
// authenticated viewer (ADR-089 §7): it reads the publisher's per-viewer
// change feed, GET /api/v1/objects?changed_after=<cursor>, which shows
// only what the publisher's sharing grants the key's person, projected
// to the granted fields, and stores what it receives. The cursor is kept
// in the local watermark store, so a restart resumes where it stopped.
//
// Deletions and retractions on the publisher are not carried: the change
// feed lists changed objects only, so a removed object stays here.
type PullSyncer struct {
	name     string
	baseURL  string
	key      string
	pageSize int
	dst      storage.StorageDriver
	client   *http.Client
	// sealNotes seals the plain set note of the page of an encrypted
	// highlight (service.SealPageNotesFor); nil when the puller runs
	// with no service, which then refuses such a highlight instead.
	sealNotes PageNoteSealer
}

// PageNoteSealer seals the plain set note of every page an encrypted
// highlight in objs lands on, failing closed without the key
// (service.SealPageNotesFor). A writer calls it before it stores the
// highlights, and again once they are stored.
type PageNoteSealer func(ctx context.Context, objs []storage.KnowledgeObject) error

// SetPageNoteSealer makes the puller seal the plain set note of the
// page of each encrypted capture it pulls, with f, before it stores
// the highlight. Without one, such a highlight on a page holding a plain
// note with text is refused (storage.RefusePlainPageNotes).
func (p *PullSyncer) SetPageNoteSealer(f PageNoteSealer) { p.sealNotes = f }

// NewPullSyncer returns a PullSyncer for entry that stores into dst.
func NewPullSyncer(entry config.FederationPullEntry, dst storage.StorageDriver) *PullSyncer {
	size := entry.PageSize
	if size <= 0 {
		size = config.DefaultFederationPullPageSize
	}
	return &PullSyncer{
		name:     entry.Name,
		baseURL:  strings.TrimRight(entry.URL, "/"),
		key:      entry.Key,
		pageSize: size,
		dst:      dst,
		client:   &http.Client{Timeout: pullTimeout},
	}
}

// Name returns the pull entry name.
func (p *PullSyncer) Name() string { return p.name }

// Pull reads the publisher's changes past the stored cursor, a page at a
// time, stores them and moves the cursor to the end of each stored page.
// It returns the number of objects stored (new or updated). On a
// failure the cursor stays at the last stored page and the next Pull
// resumes there; a refused key wraps ErrPullUnauthorized and a 429 is a
// *RateLimitedError, neither retried here. What it stores is queued to be
// embedded here (migrate.QueueArrived): the feed carries no vectors.
func (p *PullSyncer) Pull(ctx context.Context) (int, error) {
	wm := p.dst.Watermarks()
	cursor, err := wm.GetWatermark(ctx, PullCursorKey(p.name))
	if err != nil {
		return 0, fmt.Errorf("pull %q: read cursor: %w", p.name, err)
	}
	stored := 0
	for {
		objs, next, err := p.fetch(ctx, cursor)
		if err != nil {
			return stored, err
		}
		n, err := p.storePage(ctx, objs)
		stored += n
		if err != nil {
			return stored, err
		}
		advanced := next > cursor
		if advanced {
			if err := wm.SetWatermark(ctx, PullCursorKey(p.name), next); err != nil {
				return stored, fmt.Errorf("pull %q: save cursor: %w", p.name, err)
			}
			cursor = next
		}
		if len(objs) < p.pageSize || !advanced {
			return stored, nil
		}
	}
}

// storePage stores one page, up to the first object that fails, and returns
// how many it stored. Those are queued to be embedded before the cursor
// moves, on a failure too: an object that always fails must not keep the
// ones before it out of semantic search.
func (p *PullSyncer) storePage(ctx context.Context, objs []storage.KnowledgeObject) (int, error) {
	var arrived []storage.KnowledgeObject
	defer func() { migrate.QueueArrived(ctx, p.dst, arrived) }()
	for i := range objs {
		ok, err := p.store(ctx, &objs[i])
		if ok {
			arrived = append(arrived, objs[i])
		}
		if err != nil {
			return len(arrived), fmt.Errorf("pull %q: store object %q: %w", p.name, objs[i].ID, err)
		}
	}
	return len(arrived), nil
}

// fetch reads one page of changes past cursor.
func (p *PullSyncer) fetch(ctx context.Context, cursor int64) ([]storage.KnowledgeObject, int64, error) {
	q := url.Values{}
	q.Set("changed_after", strconv.FormatInt(cursor, 10))
	q.Set("limit", strconv.Itoa(p.pageSize))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.baseURL+"/api/v1/objects?"+q.Encode(), nil)
	if err != nil {
		return nil, 0, fmt.Errorf("pull %q: build request: %w", p.name, err)
	}
	req.Header.Set("Authorization", "Bearer "+p.key)
	req.Header.Set("Accept", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("pull %q: %w", p.name, scrubURLError(err))
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusUnauthorized, resp.StatusCode == http.StatusForbidden:
		return nil, 0, fmt.Errorf("pull %q: %w (HTTP %d)", p.name, ErrPullUnauthorized, resp.StatusCode)
	case resp.StatusCode == http.StatusTooManyRequests:
		return nil, 0, &RateLimitedError{RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After"), time.Now())}
	case resp.StatusCode != http.StatusOK:
		return nil, 0, fmt.Errorf("pull %q: publisher answered HTTP %d", p.name, resp.StatusCode)
	}
	var page struct {
		Data []storage.KnowledgeObject `json:"data"`
		Next int64                     `json:"next_changed_after"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxPullBody)).Decode(&page); err != nil {
		return nil, 0, fmt.Errorf("pull %q: decode page: %w", p.name, err)
	}
	return page.Data, page.Next, nil
}

// store writes one pulled object and reports whether it changed the
// store. An object this instance already holds from elsewhere (a local
// capture, another source) is left alone: only a row this pull wrote
// is updated. An encrypted capture's page keeps no plain set note
// (sealPageNotes): the note is sealed first, or the object refused.
func (p *PullSyncer) store(ctx context.Context, obj *storage.KnowledgeObject) (bool, error) {
	changed, err := p.storeObject(ctx, obj)
	if err != nil || !changed {
		return changed, err
	}
	if p.sealNotes != nil {
		// Again once stored: a note a concurrent writer stored plain
		// before the highlight landed.
		if err := p.sealNotes(ctx, []storage.KnowledgeObject{*obj}); err != nil {
			return true, err
		}
	}
	return true, nil
}

// sealPageNotes runs before obj is stored: with the instance's sealer
// it seals the plain set note of each page obj, an encrypted capture,
// lands on; with none it refuses obj when such a page holds a plain
// note with text (storage.RefusePlainPageNotes).
func (p *PullSyncer) sealPageNotes(ctx context.Context, obj *storage.KnowledgeObject) error {
	objs := []storage.KnowledgeObject{*obj}
	if p.sealNotes != nil {
		return p.sealNotes(ctx, objs)
	}
	return storage.RefusePlainPageNotes(ctx, p.dst.PageNotes(), objs)
}

func (p *PullSyncer) storeObject(ctx context.Context, obj *storage.KnowledgeObject) (bool, error) {
	objs := p.dst.Objects()
	// A publisher never stores an access authority record here: one
	// labelled as such is left out, as an object held from elsewhere is.
	if err := storage.RefuseAuthorityLabel(ctx,
		storage.LabelField{Name: "source", Value: obj.Source},
		storage.LabelField{Name: "source_key", Value: obj.SourceKey},
	); err != nil {
		slog.WarnContext(ctx, "federation pull: object refused", "pull", p.name, "object_id", obj.ID, "err", err)
		return false, nil
	}
	// A publisher's stance is never taken (a private publisher answers
	// it to its owner): the stance is owner-private to each store.
	*obj = storage.WithoutOwnerPrivate(*obj)
	if obj.Encrypted {
		// An encrypted object's content hash is a plain hash of its
		// plaintext (from a publisher that never keyed them) or keyed
		// under the publisher's own key, meaningless here: it is stored
		// with none, as the push receivers store it.
		obj.ContentHash = ""
	}
	remoteID := obj.ID
	obj.ProfileID = "" // the publisher's profile means nothing here
	if obj.Status == "" {
		obj.Status = storage.ObjectStatusActive
	}
	meta := make(map[string]any, len(obj.Metadata)+1)
	for k, v := range obj.Metadata {
		meta[k] = v
	}
	meta[PullOriginKey] = map[string]any{
		"instance":  p.baseURL,
		"pull":      p.name,
		"object_id": remoteID,
	}
	obj.Metadata = meta

	existing, err := objs.Get(ctx, remoteID)
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return false, err
	}
	if existing != nil && !p.wrote(existing) {
		return false, nil
	}
	if err := p.sealPageNotes(ctx, obj); err != nil {
		return false, err
	}
	if existing == nil || errors.Is(err, storage.ErrNotFound) {
		if err := objs.Create(ctx, obj); err != nil {
			if errors.Is(err, storage.ErrAlreadyExists) {
				return false, nil // same content already held under another id
			}
			return false, err
		}
		return true, nil
	}
	obj.CreatedAt = existing.CreatedAt
	if err := objs.Update(ctx, obj); err != nil {
		return false, err
	}
	// Vectors of the text it no longer holds: without them it is found by
	// its words until it is embedded, and a migration sees it.
	if projection.EmbeddingText(existing) != projection.EmbeddingText(obj) {
		if err := p.dst.Embeddings().DeleteObject(ctx, obj.ID); err != nil {
			return true, fmt.Errorf("drop vectors of the earlier text: %w", err)
		}
	}
	return true, nil
}

// wrote reports whether obj is a row this pull entry stored.
func (p *PullSyncer) wrote(obj *storage.KnowledgeObject) bool {
	from, _ := obj.Metadata[PullOriginKey].(map[string]any)
	return from != nil && from["pull"] == p.name && from["instance"] == p.baseURL
}

// scrubURLError drops the request URL from a transport error: it names
// the publisher only, but keeps a stray credential in a URL out of logs.
func scrubURLError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return fmt.Errorf("%s: %w", ue.Op, ue.Err)
	}
	return err
}

// parseRetryAfter reads a Retry-After header: delay seconds or an HTTP
// date. An absent or unusable value is defaultPullRetryAfter; the wait
// is capped at maxPullRetryAfter.
func parseRetryAfter(h string, now time.Time) time.Duration {
	h = strings.TrimSpace(h)
	d := defaultPullRetryAfter
	if secs, err := strconv.Atoi(h); err == nil && secs > 0 {
		d = time.Duration(secs) * time.Second
	} else if at, err := http.ParseTime(h); err == nil && at.After(now) {
		d = at.Sub(now)
	}
	return min(d, maxPullRetryAfter)
}

// pullDelay is the wait before the next pull after err: the interval,
// or the publisher's Retry-After when that is longer.
func pullDelay(interval time.Duration, err error) time.Duration {
	var rl *RateLimitedError
	if errors.As(err, &rl) && rl.RetryAfter > interval {
		return rl.RetryAfter
	}
	return interval
}

// PullWorker runs one PullSyncer on its interval.
type PullWorker struct {
	syncer   *PullSyncer
	interval time.Duration
	done     chan struct{}
}

// run pulls, then waits pullDelay, until ctx ends.
func (w *PullWorker) run(ctx context.Context) {
	defer close(w.done)
	slog.Info("federation: pull worker started", "name", w.syncer.name, "url", w.syncer.baseURL, "interval", w.interval)
	delay := time.Duration(0)
	for {
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			slog.Info("federation: pull worker stopping", "name", w.syncer.name, "reason", ctx.Err())
			return
		case <-timer.C:
		}
		n, err := w.syncer.Pull(ctx)
		if n > 0 {
			slog.Debug("federation: pulled changes", "name", w.syncer.name, "objects", n)
		}
		if err != nil {
			slog.Warn("federation: pull failed", "name", w.syncer.name, "err", err)
		}
		delay = pullDelay(w.interval, err)
	}
}
