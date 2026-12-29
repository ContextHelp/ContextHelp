// Package jobs runs queued work: ingest jobs through their pipelines and
// task jobs through registered handlers.
package jobs

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	kitbus "hop.top/kit/go/runtime/bus"

	"github.com/google/uuid"
	"golang.org/x/sync/errgroup"

	uri "hop.top/cite/scheme"

	"github.com/ideacrafterslabs/ctxt/internal/backoff"
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/migrate"
	"github.com/ideacrafterslabs/ctxt/internal/events"
	"github.com/ideacrafterslabs/ctxt/internal/graph"
	"github.com/ideacrafterslabs/ctxt/internal/keys"
	"github.com/ideacrafterslabs/ctxt/internal/keys/hashkey"
	"github.com/ideacrafterslabs/ctxt/internal/mentions"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blobref"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
	"github.com/ideacrafterslabs/ctxt/internal/taglabel"
	"github.com/ideacrafterslabs/ctxt/pkg/taxonomy"
)

// parseUserMentions converts caller-asserted @namespace.slug strings
// to the URI form draft.Mentions expects. Empty / unparseable tokens are
// silently dropped — the user's free-form input shouldn't kill the job.
func parseUserMentions(raw []string) []uri.URI {
	if len(raw) == 0 {
		return nil
	}
	return mentions.ParseSlice(raw)
}

// parseUserHints converts caller-asserted hint strings into the
// Tag form draft.Tags expects, with Source:"user". Each string resolves
// by the tag rule (taglabel.Split: the service checked them when it took
// the request, and a tag that fails the check is dropped at the write
// like any step's); blank ones are dropped — `--hint ""`
// shouldn't kill the job. The auto-tagger (pipeline/steps/tagger.go)
// merges with these rather than overwriting, preserving operator intent.
func parseUserHints(raw []string) []storage.Tag {
	labels := taglabel.Split(raw)
	if len(labels) == 0 {
		return nil
	}
	out := make([]storage.Tag, 0, len(labels))
	for _, label := range labels {
		out = append(out, storage.Tag{
			Label:  label,
			Source: "user",
			Weight: 1.0,
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// FanOutFunc is called after a successful ingest with the new object ID.
// It runs fan-out enrichment (cross-reference edges, audit log).
// Returning an error is logged but does not fail the ingest job.
type FanOutFunc func(ctx context.Context, objectID string) error

// WorkerPool runs pipeline jobs from the queue.
type WorkerPool struct {
	queue          *Queue
	pipelines      pipeline.Registry
	store          storage.StorageDriver
	bus            kitbus.Bus
	workers        int
	staleTimeout   time.Duration
	pollInterval   time.Duration
	drainTimeout   time.Duration
	maxHops        int
	maxRetries     int
	fanOut         FanOutFunc
	replaceBody    ReplaceBodyFunc
	jobScope       JobScopeFunc
	executor       PipelineExecutor       // optional Stage 1 pipeline executor (nil = in-process)
	handlers       map[string]TaskHandler // task job type -> handler (tasks.go)
	inflight       sync.Map               // task job ID -> *taskClaim, running in this pool
	keyProvider    keys.Provider
	encryptLocator keys.SpanLocator
	// hashKeys hands out the content hash key an encrypted capture's
	// hashes are keyed with (set with the key provider).
	hashKeys *hashkey.Keyer
	// sealNotes seals the plain set note of the pages an encrypted
	// capture lands on (SetPageNoteSealer); nil refuses such a capture
	// over a plain note with text.
	sealNotes    PageNoteSealer
	leaseTTL     time.Duration  // task job lease; renewed every leaseTTL/3
	recoverEvery time.Duration  // stale recovery interval
	backoff      backoff.Policy // delay before a failed run's retry
	breakers     *providers.Breakers
	// deferredAtStart and degradedRuns count runs put off because a
	// provider they need was unavailable, and runs that completed without
	// some LLM enrichment.
	deferredAtStart atomic.Int64
	degradedRuns    atomic.Int64
	// amendmentsDropped counts resubmit amendments not applied because
	// the job's result ended up sealed (completeJob).
	amendmentsDropped atomic.Int64
	observer          RunObserver
}

// RunObserver hears of the runs the provider breakers changed: one put
// off before it started, one that completed degraded; and of a resubmit
// amendment dropped at completion because the result ended up sealed.
type RunObserver interface {
	RunDeferred(job *storage.Job)
	RunDegraded(job *storage.Job)
	AmendmentDropped(job *storage.Job)
}

// SetRunObserver installs o.
func (p *WorkerPool) SetRunObserver(o RunObserver) { p.observer = o }

// RunCounters are the pool's provider-breaker counts since it was built.
type RunCounters struct {
	// DeferredAtStart counts runs put off before any paid call because a
	// provider breaker their pipeline needs was open.
	DeferredAtStart int64
	// DegradedRuns counts runs that completed with at least one LLM call
	// failed or refused: stored without that enrichment.
	DegradedRuns int64
	// AmendmentsDropped counts resubmit amendments not applied because
	// the job's result ended up sealed.
	AmendmentsDropped int64
}

// RunCounters reports the pool's counts.
func (p *WorkerPool) RunCounters() RunCounters {
	return RunCounters{DeferredAtStart: p.deferredAtStart.Load(), DegradedRuns: p.degradedRuns.Load(),
		AmendmentsDropped: p.amendmentsDropped.Load()}
}

// SetProviderBreakers puts every run under b: a run whose pipeline needs
// a provider whose breaker is open waits without spending a retry, the
// LLM calls a run makes while the LLM breaker is open are refused (the
// steps degrade, the run completes and is marked degraded), and an
// embedder failure or refusal ends the run as a retryable failure that
// waits at least until the embedder breaker half-opens.
func (p *WorkerPool) SetProviderBreakers(b *providers.Breakers) { p.breakers = b }

// NewWorkerPool creates a worker pool.
func NewWorkerPool(queue *Queue, pipelines pipeline.Registry, store storage.StorageDriver, workers int, bus kitbus.Bus, cfg config.JobsConfig) *WorkerPool {
	return &WorkerPool{
		queue:        queue,
		pipelines:    pipelines,
		store:        store,
		bus:          bus,
		workers:      workers,
		staleTimeout: cfg.StaleTimeout,
		pollInterval: cfg.PollInterval,
		drainTimeout: cfg.DrainTimeout,
		maxHops:      cfg.MaxHops,
		maxRetries:   cfg.MaxRetries,
		leaseTTL:     defaultTaskLeaseTTL,
		recoverEvery: time.Minute,
		backoff:      backoff.JobRetry(),
	}
}

// SetRetryBackoff replaces the policy a failed run's retry delay is drawn
// from (default backoff.JobRetry).
func (p *WorkerPool) SetRetryBackoff(b backoff.Policy) { p.backoff = b }

// SetFanOut installs a post-ingest fan-out callback.
func (p *WorkerPool) SetFanOut(fn FanOutFunc) { p.fanOut = fn }

// PageNoteSealer seals the plain set note of every page an encrypted
// capture in objs lands on, failing when it cannot
// (service.Service.SealPageNotesFor).
type PageNoteSealer func(ctx context.Context, objs []storage.KnowledgeObject) error

// SetPageNoteSealer makes the pool seal, with f, the plain set note of
// the page of each encrypted capture before it stores it.
func (p *WorkerPool) SetPageNoteSealer(f PageNoteSealer) { p.sealNotes = f }

// ReplaceBodyFunc replaces the body of the stored object id with the
// body a re-submission under its source key carries, re-deriving it, and
// reports what it did (storageutil.ReplaceOutcome): NotABody when the
// job's pipeline does not derive the object from the submitted content.
// A refusal is a *pipeline.PermanentError. service.Service.ReplaceBodyHook
// is the implementation.
type ReplaceBodyFunc func(ctx context.Context, id string, r storageutil.BodyReplacement) (storageutil.ReplaceOutcome, error)

// SetReplaceBody installs the body replacement of keyed re-submissions.
// Without one, a re-submission under a stored source key runs its
// pipeline and updates only the note, data, hints and mentions.
func (p *WorkerPool) SetReplaceBody(fn ReplaceBodyFunc) { p.replaceBody = fn }

// JobScopeFunc binds ctx to the viewer job runs its keyed lookup and
// update under, and returns the store as that viewer sees it: the viewer
// of the principal that submitted the job (Job.UserPrincipal), or the
// system for a job none did. An error is a failure to resolve the viewer.
// service.Service.JobScope is the implementation.
type JobScopeFunc func(ctx context.Context, job *storage.Job) (context.Context, storage.StorageDriver, error)

// SetJobScope installs the job scope. Without one, keyed lookups and
// updates run on the pool's store, with ctx as it is.
func (p *WorkerPool) SetJobScope(fn JobScopeFunc) { p.jobScope = fn }

// keyedLookup finds the object the submitting principal stored under key
// in profile, looked up as that principal sees the store (jobScope), and
// returns it with the scoped context and store to update it through.
// stored is nil when there is none. When the key names an object the
// principal cannot see, the job is failed at once and settled reports
// true: a submission never reaches an object its principal cannot see.
// A failed lookup settles the job as a retry or failure.
func (p *WorkerPool) keyedLookup(ctx context.Context, job *storage.Job, key, profile string) (sctx context.Context, st storage.StorageDriver, stored *storage.KnowledgeObject, settled bool) {
	sctx, st = ctx, p.store
	if p.jobScope != nil {
		var err error
		if sctx, st, err = p.jobScope(ctx, job); err != nil {
			p.retryOrFail(ctx, job, fmt.Sprintf("resolve submitting principal: %s", err))
			return ctx, nil, nil, true
		}
	}
	stored, err := st.Objects().GetBySourceKey(sctx, key, profile)
	if errors.Is(err, storage.ErrNotFound) {
		stored, err = nil, nil
	}
	if err != nil {
		p.retryOrFail(ctx, job, fmt.Sprintf("source key lookup: %s", err))
		return ctx, nil, nil, true
	}
	if stored != nil || job.UserPrincipal == "" {
		return sctx, st, stored, false
	}
	hidden, err := p.store.Objects().GetBySourceKey(ctx, key, profile)
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		p.retryOrFail(ctx, job, fmt.Sprintf("source key lookup: %s", err))
		return ctx, nil, nil, true
	}
	if hidden != nil {
		p.markFailed(ctx, job.ID, fmt.Sprintf("source key %q names an object the submitting principal cannot see: refusing to update it", key))
		return ctx, nil, nil, true
	}
	return sctx, st, nil, false
}

// hiddenFromSubmitter reports whether the object id a content-hash
// match names is one the submitting principal cannot see. A job with no
// principal sees every object. A principal's job on a pool with no job
// scope is refused (refusedWithoutJobScope), never taken to see it. A
// failed lookup settles the job as a retry or failure and reports
// settled.
func (p *WorkerPool) hiddenFromSubmitter(ctx context.Context, job *storage.Job, id string) (hidden, settled bool) {
	if job.UserPrincipal == "" {
		return false, false
	}
	if p.refusedWithoutJobScope(ctx, job) {
		return false, true
	}
	sctx, st, err := p.jobScope(ctx, job)
	if err != nil {
		p.retryOrFail(ctx, job, fmt.Sprintf("resolve submitting principal: %s", err))
		return false, true
	}
	visible, err := st.Objects().Get(sctx, id)
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		p.retryOrFail(ctx, job, fmt.Sprintf("content hash lookup: %s", err))
		return false, true
	}
	return err != nil || visible == nil, false
}

// refusedWithoutJobScope fails job for good, and reports true, when it
// has a submitting principal and the pool has no job scope: every lookup
// on its behalf would run on the pool's store, where the principal would
// see every object, and its submission could reach one hidden from it.
func (p *WorkerPool) refusedWithoutJobScope(ctx context.Context, job *storage.Job) bool {
	if job.UserPrincipal == "" || p.jobScope != nil {
		return false
	}
	p.markFailed(ctx, job.ID, pipeline.Permanent(errNoJobScope).Error())
	return true
}

// errNoJobScope refuses a principal's job on a pool with no job scope.
var errNoJobScope = errors.New("the job has a submitting principal and the worker has no job scope to look up the store as it: " +
	"refusing to run it")

// staleScratchAge is how old a scratch dir must be before start-up
// removes it; a live run finishes long before.
const staleScratchAge = 24 * time.Hour

// SetExecutor installs an optional Stage 1 pipeline executor (for example, the
// opt-in pod job executor router). Passing nil restores the default in-process
// execution path.
func (p *WorkerPool) SetExecutor(exec PipelineExecutor) { p.executor = exec }

// Start runs the worker pool until the context is cancelled.
// On cancellation, in-flight jobs are given drainTimeout to finish before
// returning. Pass a drainTimeout of 0 to use the default (30s).
func (p *WorkerPool) Start(ctx context.Context) error {
	// Scratch files of a run that died before cleaning up.
	pipeline.SweepStaleScratch(staleScratchAge)
	drain := p.drainTimeout
	if drain == 0 {
		// Default must exceed any realistic server uptime. The previous
		// 30s default expired during normal operation, killing all
		// in-flight pipeline steps after 30s of uptime.
		drain = 365 * 24 * time.Hour
	}

	g, acquireCtx := errgroup.WithContext(ctx)

	// drainCtx: jobs started before shutdown get up to drain seconds to finish.
	// It is not tied to acquireCtx so cancelling acquireCtx does not abort them.
	// The timeout starts when Start is called; in practice jobs are short-lived
	// so the deadline is only reached on hangs.
	drainCtx, drainCancel := context.WithTimeout(context.Background(), drain)
	defer drainCancel()

	// Stale recovery goroutine — stops acquiring when ctx is cancelled.
	g.Go(func() error { return p.recoverStaleLoop(acquireCtx) })

	// Worker goroutines — stop acquiring on ctx cancel but finish in-flight
	// jobs using drainCtx (bounded by drain timeout).
	for i := 0; i < p.workers; i++ {
		g.Go(func() error { return p.workerLoop(acquireCtx, drainCtx) })
	}

	return g.Wait()
}

func (p *WorkerPool) workerLoop(acquireCtx, jobCtx context.Context) error {
	for {
		select {
		case <-acquireCtx.Done():
			return nil
		default:
			if !p.runOne(acquireCtx, jobCtx) {
				select {
				case <-acquireCtx.Done():
					return nil
				case <-time.After(p.pollInterval):
				}
			}
		}
	}
}

// noRunnerNote is the log line of a migration job this pool cannot run.
const noRunnerNote = "this dpkms has no embedding model registry and runs no migrations; see its startup log"

// runOne claims the next due job and runs it, reporting false when none
// was due.
func (p *WorkerPool) runOne(acquireCtx, jobCtx context.Context) bool {
	job, err := p.queue.AcquireNext(acquireCtx)
	if err != nil || job == nil {
		return false
	}
	if h, ok := p.handlers[job.Type]; ok {
		if job.Error == noRunnerNote { // no longer true here
			if err := p.queue.Annotate(jobCtx, job.ID, ""); err != nil {
				slog.Warn("jobs: annotate migration job", "job", job.ID, "err", err)
			}
		}
		// Task jobs are long-running and resumable: they stop at
		// shutdown instead of holding the drain.
		p.runTask(acquireCtx, job, h)
		return true
	}
	if job.Type == migrate.JobType {
		// This pool has no migration runner: the job waits for one that
		// has, not failed on the ingest path.
		if err := p.queue.Defer(jobCtx, job.ID, job.Claim, time.Now().Add(time.Minute)); err != nil {
			slog.Warn("jobs: put back migration job", "job", job.ID, "err", err)
			return true
		}
		if job.Error != noRunnerNote { // said once, not every minute
			slog.Warn("jobs: embeddings migration waits: "+noRunnerNote, "job", job.ID)
			if err := p.queue.Annotate(jobCtx, job.ID, noRunnerNote); err != nil {
				slog.Warn("jobs: annotate migration job", "job", job.ID, "err", err)
			}
		}
		return true
	}
	// Use jobCtx so in-flight work is not cancelled immediately on
	// shutdown — serve.go cancels jobCtx after drain timeout.
	p.processGuarded(jobCtx, job)
	return true
}

// runSteps executes all steps in a pipeline on draft, skipping any step that
// returns ErrDelegate and failing on any other error.
func (p *WorkerPool) runSteps(ctx context.Context, pipe *pipeline.Pipeline, draft *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	return pipeline.RunSteps(ctx, pipe, draft)
}

// jobObjectType is the object type an ingest job asks for, from its
// "ingest:<type>[:nofanout]" type. Blank means the pipeline decides:
// text and auto name no kind, and job kinds that are not object types
// ("ingest:feed_item", "ingest:github_release") are not seeded.
func jobObjectType(jobType string) string {
	rest, ok := strings.CutPrefix(jobType, "ingest:")
	if !ok {
		return ""
	}
	t, _, _ := strings.Cut(rest, ":")
	switch t {
	case taxonomy.TypeURL, taxonomy.TypeImage, taxonomy.TypeAudio, taxonomy.TypeVideo,
		taxonomy.TypeFeed, taxonomy.TypeDocument, taxonomy.TypeCode:
		return t
	}
	return ""
}

// seedType is the type a job's draft starts with: the job's own kind,
// else url for any url.* pipeline (everything it stores was fetched
// from a URL, whatever label the job or its source carries). Steps
// that set an explicit type, such as the repo mapper, still override.
func seedType(jobType, pipelineName string) string {
	if t := jobObjectType(jobType); t != "" {
		return t
	}
	if strings.HasPrefix(pipelineName, "url.") {
		return taxonomy.TypeURL
	}
	return ""
}

// processWithHops runs the initial pipeline and follows any hop requests
// (draft.Metadata["next_pipeline"]) up to maxHops total runs, then externalizes
// binary content to the blob store.
func (p *WorkerPool) processWithHops(ctx context.Context, job *storage.Job) (*storage.KnowledgeObject, error) {
	seal := sealRequested(job)
	if seal {
		// Everything the run hashes is keyed: the content hash and the
		// key of text the pipeline externalizes. Without the key the
		// attempt fails, to be retried; it never falls back to a plain
		// hash of the plaintext.
		key, err := p.sealHashKey(ctx)
		if err != nil {
			return nil, fmt.Errorf("encrypt capture draft: %w", err)
		}
		ctx = storageutil.WithSealHashKey(ctx, key)
	}
	draft, err := runDraft(ctx, p.pipelines, p.store.Blobs(), job, p.maxHops)
	if err != nil {
		return nil, err
	}
	// Binary content cannot live in the row (a TEXT column), whether or
	// not the pipeline externalizes: it goes to the blob store here.
	draft, err = steps.ExternalizeBinary(ctx, p.store.Blobs(), draft)
	if err != nil {
		return nil, err
	}
	if seal {
		if err := p.sealDraft(ctx, draft, strings.TrimSpace(job.UserEncryptScope)); err != nil {
			return nil, fmt.Errorf("encrypt capture draft: %w", err)
		}
		if err := p.sealPageNotes(ctx, draft); err != nil {
			return nil, fmt.Errorf("encrypt capture draft: %w", err)
		}
	}
	return draft, nil
}

// sealPageNotes runs before draft, an encrypted capture, is stored: with
// the pool's sealer it seals the plain set note of each page the draft
// lands on (failing, to be retried, without the key); with none it
// refuses the draft, for good, when one of them holds a plain note with
// text (storage.RefusePlainPageNotes).
func (p *WorkerPool) sealPageNotes(ctx context.Context, draft *storage.KnowledgeObject) error {
	objs := []storage.KnowledgeObject{*draft}
	if p.sealNotes != nil {
		return p.sealNotes(ctx, objs)
	}
	if err := storage.RefusePlainPageNotes(ctx, p.store.PageNotes(), objs); err != nil {
		return pipeline.Permanent(err)
	}
	return nil
}

// resealPageNotes seals again, once draft is stored, the plain set note
// a concurrent writer stored on the page of draft, an encrypted capture,
// in between: the capture is stored, so a failure is logged.
func (p *WorkerPool) resealPageNotes(ctx context.Context, draft *storage.KnowledgeObject) {
	if !draft.Encrypted || p.sealNotes == nil {
		return
	}
	if err := p.sealNotes(ctx, []storage.KnowledgeObject{*draft}); err != nil {
		slog.Warn("jobs: seal the set note of an encrypted capture's page", "object", draft.ID, "err", err)
	}
}

// SetKeyProvider configures the KEK provider (and optional NL span locator)
// used when a job requests per-capture encryption.
func (p *WorkerPool) SetKeyProvider(kp keys.Provider, locator keys.SpanLocator) {
	p.keyProvider = kp
	p.encryptLocator = locator
	p.hashKeys = hashkey.New(p.store, kp)
}

// LoadSealHashKey unwraps the content hash key of encrypted captures (or
// creates it, on first use of the instance), so a failure shows at
// start. A failure is not kept: each encrypted capture tries again.
func (p *WorkerPool) LoadSealHashKey(ctx context.Context) error {
	_, err := p.sealHashKey(ctx)
	return err
}

func (p *WorkerPool) sealHashKey(ctx context.Context) ([]byte, error) {
	if p.hashKeys == nil {
		return nil, fmt.Errorf("content hash key: %w", keys.ErrUnavailable)
	}
	return p.hashKeys.Key(ctx)
}

func (p *WorkerPool) sealDraft(ctx context.Context, obj *storage.KnowledgeObject, scope string) error {
	if p.keyProvider == nil {
		return fmt.Errorf("worker key provider: %w", keys.ErrUnavailable)
	}
	plan := keys.ClassifyEncryptScope(scope)
	if obj.TextContent == "" && obj.RawContent != "" && !strings.HasPrefix(obj.RawContent, "blob://") {
		obj.TextContent = obj.RawContent
	}
	sealer := draftSealer{ctx: ctx, p: p.keyProvider, id: obj.ID, scope: scope, plan: plan, locator: p.encryptLocator}
	if err := sealer.sealBodies(obj); err != nil {
		return err
	}
	if err := sealer.sealSummaries(obj); err != nil {
		return err
	}
	if err := sealer.sealInboxNote(obj); err != nil {
		return err
	}
	// Metadata is not sealed: an anchor, which quotes the content, is
	// dropped rather than kept in clear (a submission is refused one).
	if _, ok := obj.Metadata[storage.MetadataAnchor]; ok {
		delete(obj.Metadata, storage.MetadataAnchor)
		slog.Warn("jobs: encrypt capture draft: anchor not stored: the capture is encrypted", "object", obj.ID)
	}
	// Nor are an element capture's selectors and headings (the service
	// already keeps none on an encrypted capture; this is the second line).
	if _, ok := obj.Metadata[storage.MetadataElements]; ok {
		delete(obj.Metadata, storage.MetadataElements)
		slog.Warn("jobs: encrypt capture draft: elements not stored: the capture is encrypted", "object", obj.ID)
	}
	obj.Encrypted = true
	obj.EncryptScope = scope
	return nil
}

type draftSealer struct {
	ctx     context.Context
	p       keys.Provider
	id      string
	scope   string
	plan    keys.EncryptScopePlan
	locator keys.SpanLocator
}

func (s draftSealer) hasSelective() bool {
	return len(s.plan.Patterns) > 0 || s.plan.NeedsLLM
}

func (s draftSealer) sealField(f, val string) (string, error) {
	return keys.SealFieldText(s.ctx, s.p, val, []byte("object:"+s.id+":"+f))
}

func (s draftSealer) sealSpans(f, val string) (string, error) {
	out, _, err := keys.SealSelectiveText(s.ctx, s.p, val, s.scope, []byte("object:"+s.id+":"+f+":span"), s.plan, s.locator)
	return out, err
}

func (s draftSealer) sealBodies(obj *storage.KnowledgeObject) error {
	var fn func(string, string) (string, error)
	switch {
	case s.plan.WholeContent || s.plan.RawContent:
		fn = s.sealField
	case s.hasSelective():
		fn = s.sealSpans
	default:
		return nil
	}
	var err error
	if obj.RawContent, err = fn("raw_content", obj.RawContent); err != nil {
		return err
	}
	obj.TextContent, err = fn("text_content", obj.TextContent)
	return err
}

func (s draftSealer) sealSummaries(obj *storage.KnowledgeObject) error {
	var fn func(string, string) (string, error)
	switch {
	case s.plan.WholeContent || s.plan.Summaries:
		fn = s.sealField
	case !s.plan.RawContent && s.hasSelective():
		fn = s.sealSpans
	default:
		return nil
	}
	for i, sum := range obj.Summaries {
		enc, err := fn("summaries", sum)
		if err != nil {
			return err
		}
		obj.Summaries[i] = enc
	}
	return nil
}

func (s draftSealer) sealInboxNote(obj *storage.KnowledgeObject) error {
	var fn func(string, string) (string, error)
	switch {
	case s.plan.WholeContent || s.plan.InboxNote:
		fn = s.sealField
	case !s.plan.RawContent && obj.InboxNote != "" && s.hasSelective():
		fn = s.sealSpans
	default:
		return nil
	}
	enc, err := fn("inbox_note", obj.InboxNote)
	if err != nil {
		return err
	}
	obj.InboxNote = enc
	return nil
}

// errExecutorCannotSeal refuses a capture asked to be encrypted when a
// PipelineExecutor is installed: that path neither keys the hashes it
// takes nor seals the draft, so the capture would be stored in clear.
var errExecutorCannotSeal = errors.New("encrypted captures cannot run on the configured job executor; " +
	"run them with the in-process executor (jobs.executor unset)")

// sealRequested reports whether job asks for its capture to be encrypted.
func sealRequested(job *storage.Job) bool {
	return job.UserEncrypt || strings.TrimSpace(job.UserEncryptScope) != ""
}

// runStage1 runs job's pipeline: through the installed PipelineExecutor
// when there is one, in process otherwise. A capture to be encrypted is
// refused for good on the executor path (errExecutorCannotSeal), before
// anything runs or is stored.
func (p *WorkerPool) runStage1(ctx context.Context, job *storage.Job) (*storage.KnowledgeObject, error) {
	if p.executor == nil {
		return p.processWithHops(ctx, job)
	}
	if sealRequested(job) {
		return nil, pipeline.Permanent(errExecutorCannotSeal)
	}
	return p.executeWithExecutor(ctx, job)
}

// executeWithExecutor runs Stage 1 through the installed PipelineExecutor,
// keeping binary originals in the host blob store before execution and
// externalizing any remaining binary content afterward. It never runs a
// capture to be encrypted (runStage1 refuses it), so nothing it stores is
// sealed: the original is keyed by the plain SHA-256 of its bytes.
func (p *WorkerPool) executeWithExecutor(ctx context.Context, job *storage.Job) (*storage.KnowledgeObject, error) {
	var (
		orig        blob.Original
		origContent string
		hasOrig     bool
	)
	if content, err := jobContent(job); err == nil && blobref.NeedsBlob(content) {
		o, err := blob.PutOriginal(ctx, p.store.Blobs(), nil, content, sniffContentType(content), originalFileName(job.Source))
		if err != nil {
			return nil, err
		}
		orig, origContent, hasOrig = o, content, true
	}
	draft, err := p.executor.Execute(ctx, job)
	if err != nil {
		return nil, err
	}
	// The host decides the signature: an executor (a pod) may run a
	// registry that differs from this one.
	draft.DerivationSig = p.pipelineSignature(job.Pipeline)
	if hasOrig {
		if err := blob.AttachOriginal(draft, orig, origContent); err != nil {
			return nil, err
		}
	}
	return steps.ExternalizeBinary(ctx, p.store.Blobs(), draft)
}

func sniffContentType(content string) string {
	head := content
	if len(head) > 512 { // all http.DetectContentType reads
		head = head[:512]
	}
	return strings.TrimSpace(strings.SplitN(http.DetectContentType([]byte(head)), ";", 2)[0])
}

// keepOriginal stores content, the original media bytes, in blobs (when
// non-nil) and records it on draft (blob.AttachOriginal). The original
// of a capture to be sealed (ctx carries storageutil.WithSealHashKey) is
// keyed by the keyed hash of its bytes and records no plain SHA-256.
func keepOriginal(ctx context.Context, blobs storage.BlobStore, draft *storage.KnowledgeObject, content string) error {
	hashKey := storageutil.SealHashKey(ctx)
	if blobs == nil {
		return blob.AttachOriginal(draft, blob.DescribeOriginal(hashKey, content, sniffContentType(content), originalFileName(draft.Source)), "")
	}
	o, err := blob.PutOriginal(ctx, blobs, hashKey, content, sniffContentType(content), originalFileName(draft.Source))
	if err != nil {
		return err
	}
	return blob.AttachOriginal(draft, o, content)
}

// isDriveSource reports whether source starts with a Windows drive
// path (C:\dir, C:/dir), which url.Parse would take for a scheme.
func isDriveSource(source string) bool {
	if len(source) < 3 || source[1] != ':' || (source[2] != '\\' && source[2] != '/') {
		return false
	}
	c := source[0] | 0x20
	return c >= 'a' && c <= 'z'
}

// maxFileNameLen caps an original's file_name, in bytes.
const maxFileNameLen = 255

// originalFileName is the display name of an original: the last path
// segment of source, with control and format characters removed and the
// length capped. A source counts as a path only when it holds a
// separator, or is a file: URL, a URL with a host, or a watcher source
// (watch:<mode>:<relpath>); labels (cli, stdin, v1.2, user@example.com),
// other schemes (mailto:, ambient:) and sources ending in a separator
// give "". Source is never opened as a path.
func originalFileName(source string) string {
	path, ok := sourcePath(source)
	if !ok {
		return ""
	}
	path = strings.Map(func(r rune) rune {
		if r < 0x20 || (r >= 0x7f && r <= 0x9f) || unicode.Is(unicode.Cf, r) {
			return -1 // C0, DEL, C1, bidi overrides and other format characters
		}
		return r
	}, path)
	return lastSegment(path)
}

// sourcePath is the path part of source, and whether source names a path
// at all (see originalFileName for what counts).
func sourcePath(source string) (string, bool) {
	if rest, ok := strings.CutPrefix(source, "watch:"); ok {
		// the watcher's "watch:<mode>:<relpath>": a relative path, a
		// bare name included
		if _, rel, found := strings.Cut(rest, ":"); found {
			source = "/" + rel
		}
	}
	if !isDriveSource(source) {
		if u, err := url.Parse(source); err == nil && u.Scheme != "" {
			if u.Scheme != "file" && u.Host == "" {
				return "", false
			}
			source = u.Path
		}
	}
	return source, strings.ContainsAny(source, `/\`)
}

// lastSegment is the final path segment of path, capped at maxFileNameLen
// bytes without splitting a rune; "" for a path that ends in a separator
// or in "." or "..".
func lastSegment(path string) string {
	if strings.HasSuffix(path, "/") || strings.HasSuffix(path, `\`) {
		return ""
	}
	segs := strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '\\' })
	if len(segs) == 0 {
		return ""
	}
	name := segs[len(segs)-1]
	if name == "." || name == ".." {
		return ""
	}
	if len(name) > maxFileNameLen {
		name = name[:maxFileNameLen]
		for !utf8.ValidString(name) { // do not leave half a rune
			name = name[:len(name)-1]
		}
	}
	return name
}

// jobContent is the content job carries: its payload, decoded under the
// job's payload encoding.
func jobContent(job *storage.Job) (string, error) {
	switch job.PayloadEncoding {
	case "":
		return job.Payload, nil
	case storage.PayloadBase64:
	default:
		return "", fmt.Errorf("job payload encoding %q is not supported", job.PayloadEncoding)
	}
	b, err := base64.StdEncoding.DecodeString(job.Payload)
	if err != nil {
		return "", fmt.Errorf("job payload is not valid base64: %w", err)
	}
	return string(b), nil
}

// processGuarded runs process; a panic in a step or the store fails the job
// instead of killing the daemon with the job left running.
func (p *WorkerPool) processGuarded(ctx context.Context, job *storage.Job) {
	defer func() {
		if r := recover(); r != nil {
			err := panicFailure(job, r, "pipeline panicked: "+job.Pipeline)
			p.failPanicked(context.WithoutCancel(ctx), job, err.Error())
		}
	}()
	p.process(ctx, job)
}

// failPanicked fails a job whose run panicked, but only while it still runs
// under this worker's claim: a job settled before the panic keeps its state.
func (p *WorkerPool) failPanicked(ctx context.Context, job *storage.Job, reason string) {
	switch err := p.queue.FailClaimed(ctx, job.ID, job.Claim, reason); {
	case err == nil:
		p.logPanic("job.failed event", job.ID, func() { p.emitFailed(ctx, job.ID, reason) })
	case errors.Is(err, storage.ErrClaimLost):
		slog.Warn("jobs: panicked job already settled or no longer held; left as is", "job", job.ID)
	default:
		slog.Warn("jobs: mark panicked job failed", "job", job.ID, "err", err)
	}
}

// reinforceByContentHash settles job against the object already stored
// under draft's content hash (in draft's profile), and reports true when
// it reinforced that object (or a failed lookup settled the job). It
// reports false, with the job untouched but for the hash, when no object
// the submitter sees holds the hash.
//
// An object the submitter cannot see is no match: the submission must
// not reach it, nor may its outcome tell the submitter it exists. The
// hash stays with it, and the draft takes the derived hash
// (storageutil.HeldContentHash) instead, looked up the same way: a
// repeat of the content then reinforces the submitter's own object,
// exactly as a repeat of content no one holds does. After HeldHashHops
// hidden holders the draft takes no hash, as a body replacement does.
func (p *WorkerPool) reinforceByContentHash(ctx context.Context, job *storage.Job, draft *storage.KnowledgeObject, durationMs int64) bool {
	for range storageutil.HeldHashHops {
		existing, err := p.store.Objects().GetByContentHash(ctx, draft.ContentHash, draft.ProfileID)
		if err != nil || existing == nil {
			return false
		}
		hidden, settled := p.hiddenFromSubmitter(ctx, job, existing.ID)
		if settled {
			return true
		}
		if !hidden {
			p.reinforceExisting(ctx, job, draft, durationMs)
			return true
		}
		draft.ContentHash = storageutil.HeldContentHash(draft.ContentHash)
	}
	draft.ContentHash = ""
	return false
}

func (p *WorkerPool) process(ctx context.Context, job *storage.Job) {
	if p.breakers != nil {
		g := p.breakers.NewRun()
		defer g.Release()
		if p.deferForProviders(ctx, job, g) {
			return
		}
		ctx = providers.WithRunGuard(ctx, g)
	}
	start := time.Now()

	if p.settledBeforePipeline(ctx, job, start) {
		return
	}

	draft, err := p.runStage1(ctx, job)
	if err != nil {
		var perm *pipeline.PermanentError
		if errors.As(err, &perm) {
			slog.Debug("jobs: permanent error, skipping retry", "job", job.ID, "err", err)
			p.markFailed(ctx, job.ID, err.Error())
			return
		}
		p.retryOrFailAfter(ctx, job, job.Claim, err.Error(), p.providerWait(ctx))
		return
	}

	draft.UpdatedAt = time.Now()

	durationMs := time.Since(start).Milliseconds()

	// A source key names one source: a stored object under it takes this
	// submission as an update, whatever the fetched content hashes to.
	// It is checked before the content hash, so a submission that carries
	// a key never lands on another object by a hash match.
	if p.updateBySourceKey(ctx, job, draft, durationMs) {
		return
	}

	// Dedup stays inside the draft's profile (ADR-080 §4): the same
	// content under another profile becomes its own object.
	if p.reinforceByContentHash(ctx, job, draft, durationMs) {
		return
	}

	// The staged item list is the worker's to consume, not part of the
	// stored object: take it off the draft before the row is checked and
	// written, so an item the row no longer stores cannot refuse it.
	staged, md, err := storageutil.TakeStagedItems(draft.Metadata)
	if err != nil {
		p.markFailed(ctx, job.ID, fmt.Sprintf("fan-out: %s", err), draft.ID)
		return
	}
	draft.Metadata = md

	storage.DropInvalidTags(draft)
	if p.refuseNonText(ctx, job, draft, writeCreate) {
		return
	}

	if dupOf, drop := suppressedDuplicate(draft); drop {
		// duplicates.policy drop: the near-duplicate is not stored. The job
		// answers with the existing object's ID, as analyze does for an
		// exact duplicate.
		slog.Info("jobs: near-duplicate dropped, not stored", "job", job.ID, "duplicate_of", dupOf)
		p.markCompleted(ctx, job, dupOf, durationMs)
		return
	}

	draft.ReinforcementCount = 1

	ingestCtx, ingestEv := p.announceIngested(ctx, draft, durationMs)
	if err := p.store.Objects().Create(ingestCtx, draft); err != nil {
		// Unique constraint race: another worker inserted the same hash
		// (in the same profile) concurrently.
		if errors.Is(err, storage.ErrAlreadyExists) {
			p.settleCreateRace(ctx, job, draft, durationMs)
			return
		}
		p.markFailed(ctx, job.ID, fmt.Sprintf("store: %s", err), draft.ID)
		return
	}
	p.resealPageNotes(ctx, draft)
	// A delete or sweep of the same blob key may have deleted the blob
	// the externalize step put before this row landed: put it back. If
	// that fails, the retry runs the pipeline again, which puts it.
	if err := blob.Ensure(ctx, p.store.Blobs(), draft); err != nil {
		p.retryOrFail(ctx, job, fmt.Sprintf("store: %s", err), draft.ID)
		return
	}
	p.putVectors(ctx, draft.ID, draft)

	// Write the mention edges (ADR-049): one per entity, named by
	// storage.MentionTarget as every mention-edge writer names it, each
	// carrying the entity_mention node of draft.Graph that holds its
	// mention and the field it came from. The store keeps an edge an
	// earlier run stored for the pair. Any edge write failure fails the
	// job; the object has already been persisted but no edges exist yet,
	// so the job is retryable and a subsequent run will re-create the
	// object (content-hash dedup) and re-attempt edge writes.
	if err := p.writeMentionEdges(ctx, draft); err != nil {
		p.markFailed(ctx, job.ID, err.Error(), draft.ID)
		return
	}

	durationMs = time.Since(start).Milliseconds()
	p.publishAfter(ctx, ingestEv)

	// Fan out per-item jobs if the pipeline staged items for enqueueing.
	// An item that could not be enqueued fails the container job: it
	// must not complete with items silently missing.
	if err := p.fanOutItems(ctx, job.AdmissionScope, staged); err != nil {
		p.markFailed(ctx, job.ID, err.Error(), draft.ID)
		return
	}
	p.markCompleted(ctx, job, draft.ID, durationMs)

	// Post-ingest fan-out enrichment (bidirectional edges, audit log).
	if p.fanOut != nil && !strings.HasSuffix(job.Type, ":nofanout") {
		p.logPanic("fan-out enrichment", job.ID, func() {
			if err := p.fanOut(ctx, draft.ID); err != nil {
				slog.Warn("jobs: fan-out enrichment failed", "object", draft.ID, "err", err)
			}
		})
	}
}

// reinforceExisting settles job as a content-hash reinforce of the object
// already stored under draft's hash: the count and the draft's tags and
// mentions are merged, and the caller's note and data replace the stored
// ones.
func (p *WorkerPool) reinforceExisting(ctx context.Context, job *storage.Job, draft *storage.KnowledgeObject, durationMs int64) {
	storage.DropInvalidTags(draft)
	if p.refuseNonText(ctx, job, draft, writeReinforce) {
		return
	}
	existingID, err := p.store.Objects().Reinforce(ctx, draft.ContentHash, draft)
	if err != nil {
		// Reinforce errors are storage contention (SQLITE_BUSY) or a row
		// deleted since the lookup; both can succeed on a later attempt.
		p.retryOrFail(ctx, job, fmt.Sprintf("reinforce: %s", err), existingID)
		return
	}
	p.putVectors(ctx, existingID, draft)
	// The caller's note and data on a re-submission replace the stored
	// ones: reinforcing alone would keep the first capture's.
	p.applySubmission(ctx, job, existingID)
	p.markCompleted(ctx, job, existingID, durationMs)
}

// settleCreateRace settles job after its create lost to a concurrent
// insert of the same content hash or source key. A winner the submitter
// cannot be shown is neither reinforced nor the answer (raceWinnerUnseen).
func (p *WorkerPool) settleCreateRace(ctx context.Context, job *storage.Job, draft *storage.KnowledgeObject, durationMs int64) {
	// Another worker stored this source key first: this is its update.
	if p.updateBySourceKey(ctx, job, draft, durationMs) {
		return
	}
	if p.raceWinnerUnseen(ctx, job, draft) {
		return
	}
	existingID, rerr := p.reinforceAfterRace(ctx, draft)
	if rerr != nil {
		p.markFailed(ctx, job.ID, fmt.Sprintf("reinforce after race: %s", rerr), draft.ID)
		return
	}
	p.putVectors(ctx, existingID, draft)
	p.markCompleted(ctx, job, existingID, durationMs)
}

// raceWinnerUnseen settles job as a retry, and reports true, unless the
// object that won draft's content hash is proven visible to the
// submitter. A winner hidden from it is what reinforceByContentHash would
// have found had it been stored then: the job's next run follows the
// held-hash chain past it. A winner that could not be looked up (a
// failed read, or none found yet) may be hidden too: it is never
// reinforced on the submitter's behalf nor given as its answer; the next
// run finds it, or not, as a first run does. The retry's error names no
// object, so the submitter learns nothing of the winner. A draft with no
// content hash lost on its source key to a winner its keyed lookup did
// not find yet: there is no hash to prove a winner by, so it is retried
// too, and its next run's keyed lookup settles it as a first run does. A
// job with no principal sees every object: its winner is left to the
// reinforce (reinforceAfterRace waits for one not yet readable).
func (p *WorkerPool) raceWinnerUnseen(ctx context.Context, job *storage.Job, draft *storage.KnowledgeObject) bool {
	if job.UserPrincipal == "" {
		return false
	}
	if draft.ContentHash == "" {
		p.retryOrFail(ctx, job, raceLostReason)
		return true
	}
	winner, err := p.store.Objects().GetByContentHash(ctx, draft.ContentHash, draft.ProfileID)
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		slog.Warn("jobs: create race: look up the winner", "job", job.ID, "err", err)
	}
	if err != nil || winner == nil {
		p.retryOrFail(ctx, job, raceLostReason)
		return true
	}
	hidden, settled := p.hiddenFromSubmitter(ctx, job, winner.ID)
	if settled {
		return true
	}
	if hidden {
		p.retryOrFail(ctx, job, raceLostReason)
	}
	return hidden
}

// raceLostReason is the retry reason of a create race the submitter cannot
// be shown the winner of.
const raceLostReason = "store: a concurrent capture stored the same content first"

// submission is what the job's caller attached to the capture.
func submission(job *storage.Job) storageutil.Submission {
	return storageutil.Submission{
		Note:      job.UserNote,
		Data:      job.UserData,
		Hints:     parseUserHints(job.UserHints),
		Mentions:  parseUserMentions(job.UserMentions),
		SittingID: job.UserSittingID,
		Anchor:    job.UserAnchor,
		Elements:  job.UserElements,
		Stance:    storage.StancePtr(job.UserStance),
		By:        job.UserPrincipal,
	}
}

// writeKind is what a job is about to write, which decides the fields the
// text check covers.
type writeKind int

const (
	// writeCreate stores a new object: every draft field.
	writeCreate writeKind = iota
	// writeReinforce bumps a stored object and merges the draft's tags and
	// mentions.
	writeReinforce
	// writeSourceKeyUpdate writes only the submission onto the stored
	// object; the draft is not stored.
	writeSourceKeyUpdate
)

// Defense in depth: the store refuses NUL and invalid UTF-8 in text columns
// and JSON with a driver error, so a step that let either through fails the
// job before any write. A create checks every draft field the store
// writes; a reinforce the ones it writes; an update by source key none of
// the draft. Every write also checks the caller's submission (note, data,
// hints, mentions), which all of them store.
//
// refuseNonText fails job permanently, by field, when what kind is about
// to write holds NUL or invalid UTF-8, and reports whether it did.
func (p *WorkerPool) refuseNonText(ctx context.Context, job *storage.Job, draft *storage.KnowledgeObject, kind writeKind) bool {
	var field string
	switch kind {
	case writeReinforce:
		field = pipeline.ReinforceNonTextField(draft)
	case writeCreate:
		field = pipeline.NonTextField(draft, false, true)
	}
	if field == "" {
		sub := submission(job)
		field = pipeline.SubmissionNonTextField(sub.Note, sub.Data, sub.Hints, sub.Mentions)
	}
	if field == "" {
		return false
	}
	p.markFailed(ctx, job.ID, fmt.Sprintf("%s holds NUL or invalid UTF-8: refusing to store", field))
	return true
}

// updateBySourceKey settles job as an update of the object the submitting
// profile stored under key (a key in another profile is another source), when there is one, and reports whether it did. A failed lookup
// settles the job as a retry or failure and reports true.
func (p *WorkerPool) updateBySourceKey(ctx context.Context, job *storage.Job, draft *storage.KnowledgeObject, durationMs int64) bool {
	key := draft.SourceKey
	if key == "" {
		return false
	}
	sctx, st, stored, settled := p.keyedLookup(ctx, job, key, draft.ProfileID)
	if settled {
		return true
	}
	if stored == nil {
		return false
	}
	if p.refuseNonText(ctx, job, draft, writeSourceKeyUpdate) {
		return true
	}
	if isPageStub(stored) && p.fillStub(sctx, st, job, stored, draft, durationMs) {
		return true
	}
	p.updateStored(sctx, st, job, stored, durationMs)
	return true
}

// isPageStub reports whether obj is a stub page object: one a selection
// or element capture created for its URL, with no body yet.
func isPageStub(obj *storage.KnowledgeObject) bool {
	stub, _ := obj.Metadata[storage.MetadataPageStub].(bool)
	return stub
}

// fillStub settles job, whose pipeline fetched its content (a page
// capture with no content, keyed on the stub's URL), by writing draft
// onto stub in place: the stub's ID, creation time and links stay, the
// body and everything derived from it are the draft's, the stub mark is
// gone, the submission is applied and the object reinforced. A content
// hash another object holds is not taken: the filled stub stores none,
// as a body replacement does. It reports whether it settled the job;
// false (a draft that stages items) leaves the stub to updateStored. The
// row is written only while the stub is unchanged since it was loaded,
// through st, as the submitting principal sees the store. A restricted
// principal's stub is the rendered copy, which the scoped store refuses
// to write back: the stub row is loaded unscoped, keeps every field its
// owner controls (keepOwnerFields), and is written through the unscoped
// store with its own change_seq; a fill that would change the row's
// sealing is refused for good (errFillChangesSealing).
func (p *WorkerPool) fillStub(ctx context.Context, st storage.StorageDriver, job *storage.Job, stub, draft *storage.KnowledgeObject, durationMs int64) bool {
	staged, md, err := storageutil.TakeStagedItems(draft.Metadata)
	if err != nil || len(staged) > 0 {
		return false
	}
	stub, objs, err := p.stubRow(ctx, st, stub)
	if err != nil {
		p.retryOrFail(ctx, job, fmt.Sprintf("fill stub page object: %s", err), stub.ID)
		return true
	}
	draft.Metadata = md
	storage.DropInvalidTags(draft)
	submission(job).Apply(draft)
	if restrictedViewer(ctx) {
		if stub.Encrypted != draft.Encrypted || stub.EncryptScope != draft.EncryptScope {
			p.markFailed(ctx, job.ID, pipeline.Permanent(errFillChangesSealing).Error(), stub.ID)
			return true
		}
		keepOwnerFields(draft, stub)
	}
	delete(draft.Metadata, storage.MetadataPageStub)
	draft.ID = stub.ID
	draft.CreatedAt = stub.CreatedAt
	draft.ReinforcementCount = stub.ReinforcementCount + 1
	now := time.Now()
	draft.LastReinforcedAt = &now
	draft.UpdatedAt = now
	if draft.ContentHash != "" {
		other, err := p.store.Objects().GetByContentHash(ctx, draft.ContentHash, draft.ProfileID)
		if err != nil {
			p.retryOrFail(ctx, job, fmt.Sprintf("fill stub page object: check content hash: %s", err), stub.ID)
			return true
		}
		if other != nil && other.ID != stub.ID {
			draft.ContentHash = ""
		}
	}
	uctx, upEv := p.announceUpdated(ctx, draft, []string{"raw_content", "text_content", "content_hash", "metadata", "pipeline"})
	if err := objs.UpdateUnchanged(uctx, draft, stub.ChangeSeq); err != nil {
		p.retryOrFail(ctx, job, fmt.Sprintf("fill stub page object: %s", err), stub.ID)
		return true
	}
	if err := blob.Ensure(ctx, p.store.Blobs(), draft); err != nil {
		p.retryOrFail(ctx, job, fmt.Sprintf("fill stub page object: %s", err), draft.ID)
		return true
	}
	p.putVectors(ctx, draft.ID, draft)
	if err := p.writeMentionEdges(ctx, draft); err != nil {
		p.markFailed(ctx, job.ID, err.Error(), draft.ID)
		return true
	}
	p.publishAfter(ctx, upEv)
	p.markCompleted(ctx, job, draft.ID, durationMs)
	if p.fanOut != nil && !strings.HasSuffix(job.Type, ":nofanout") {
		p.logPanic("fan-out enrichment", job.ID, func() {
			if err := p.fanOut(ctx, draft.ID); err != nil {
				slog.Warn("jobs: fan-out enrichment failed", "object", draft.ID, "err", err)
			}
		})
	}
	return true
}

// errFillChangesSealing refuses a restricted principal's fill of a stub
// whose sealing differs from the draft's: the owner's choice is kept, and
// keeping it would mean sealing or opening the body under it.
var errFillChangesSealing = errors.New("fill stub page object: the capture's encryption differs from the page object's; " +
	"only its owner can change that")

// keepOwnerFields carries onto draft, a restricted principal's fill of
// row, every field of row its owner controls: what a rendered copy never
// shows (expiry and its scope, session, reminder, registry influences,
// note), the status, and what the owner set on it (stance and its
// history, highlight, attachments). The owner's tags and mentions stay,
// and the draft's are added to them, as a restricted repeat adds its
// hints. The body and everything derived from it stay the draft's.
//
// Classes are the union of the owner's and the draft's: the draft's are
// what the class rules assign to the new body, and a class only ever
// narrows who may see the object, so dropping either side would let the
// filled body past an exclude_classes policy or a deny_classes ceiling.
//
// Metadata is the owner's keys with the draft's laid over them
// (ownerMetadata).
func keepOwnerFields(draft, row *storage.KnowledgeObject) {
	added := storageutil.Submission{Hints: draft.Tags, Mentions: draft.Mentions}
	draft.Tags, draft.Mentions = row.Tags, row.Mentions
	added.Apply(draft)
	draft.InboxNote = row.InboxNote
	draft.Status = row.Status
	draft.Classes = storage.NormalizeClasses(append(slices.Clone(row.Classes), draft.Classes...))
	draft.Metadata = ownerMetadata(row.Metadata, draft.Metadata)
	draft.ExpiresAt, draft.ExpiryScope = row.ExpiresAt, row.ExpiryScope
	draft.SessionID = row.SessionID
	draft.RemindAt, draft.RemindedAt = row.RemindAt, row.RemindedAt
	draft.RegistryInfluences = row.RegistryInfluences
	draft.Stance, draft.StanceHistory = row.Stance, row.StanceHistory
	draft.HighlightColor = row.HighlightColor
	draft.AttachmentIDs = row.AttachmentIDs
}

// ownerMetadata is the metadata of a restricted principal's fill of a
// stub: every key of the stub row's metadata (owner) the draft does not
// carry stays, and every key the draft carries is the draft's. The
// draft's keys are the fill's own: what the pipeline derived from the new
// body (it describes that body, which the fill replaces), and the data,
// sitting, anchor and elements the filler submitted, which replace the
// stored ones as a restricted repeat's submission does. A stub has no
// body, so none of its keys describes one the fill replaces. The stub
// mark is fillStub's to drop.
func ownerMetadata(owner, draft map[string]any) map[string]any {
	if len(owner) == 0 {
		return draft
	}
	out := maps.Clone(owner)
	maps.Copy(out, draft)
	return out
}

// stubRow is the stub row fillStub writes and the store it writes it
// through: stub itself through st for an unrestricted principal; for a
// restricted one, whose stub is the rendered copy, the row read unscoped
// and the unscoped store.
func (p *WorkerPool) stubRow(ctx context.Context, st storage.StorageDriver, stub *storage.KnowledgeObject) (*storage.KnowledgeObject, storage.ObjectStore, error) {
	if !restrictedViewer(ctx) {
		return stub, st.Objects(), nil
	}
	row, err := p.store.Objects().Get(ctx, stub.ID)
	if err != nil {
		return stub, nil, fmt.Errorf("load stub row: %w", err)
	}
	return row, p.store.Objects(), nil
}

// settledBeforePipeline settles job when it must not reach its pipeline,
// and reports whether it did. A principal's job on a pool with no job
// scope is refused first: keyedLookup and every later lookup on its
// behalf would otherwise run on the pool's store, unscoped.
func (p *WorkerPool) settledBeforePipeline(ctx context.Context, job *storage.Job, start time.Time) bool {
	if p.refusedWithoutJobScope(ctx, job) {
		return true
	}
	// A job queued before its pipeline was archived must not run it:
	// archived pipelines are retained but disabled.
	if p.pipelineArchived(ctx, job.Pipeline) {
		p.markFailed(ctx, job.ID, fmt.Sprintf("pipeline %q is archived", job.Pipeline))
		return true
	}
	// A re-submission that carries its body under a stored source key is
	// settled on the stored object before any pipeline runs.
	return p.settleKeyedBody(ctx, job, start)
}

// settleKeyedBody settles job, an ingest re-submission under a stored
// source key whose content is not binary, on the stored object, and
// reports whether it did. replaceBody decides from the pipeline: one that
// derives the object from the content it is given replaces a body that
// differs and re-derives the object from it, and the same body (or an
// encrypted one, never replaced) takes the submission, applied by
// replaceBody; no pipeline runs for the job either way. A pipeline that fetches its content (a URL, a
// feed, whatever the job type said), stages a container's items (an
// export, a mailbox, a batch) or reads the source file is no body
// replacement: it does nothing, the pipeline runs and updateBySourceKey
// settles the job, as without a replaceBody.
func (p *WorkerPool) settleKeyedBody(ctx context.Context, job *storage.Job, start time.Time) bool {
	if p.replaceBody == nil || job.UserSourceKey == "" || !isIngest(job.Type) {
		return false
	}
	content, err := jobContent(job)
	if err != nil || blobref.NeedsBlob(content) {
		return false
	}
	sctx, _, stored, settled := p.keyedLookup(ctx, job, job.UserSourceKey, job.UserProfile)
	if settled {
		return true
	}
	if stored == nil {
		return false
	}
	if p.refuseNonText(ctx, job, nil, writeSourceKeyUpdate) {
		return true
	}
	out, err := p.replaceBody(sctx, stored.ID, storageutil.BodyReplacement{
		Content:     content,
		Pipeline:    job.Pipeline,
		Encrypt:     job.UserEncrypt || strings.TrimSpace(job.UserEncryptScope) != "",
		Submission:  submission(job),
		Ambient:     job.UserAmbient,
		NoFanOut:    strings.HasSuffix(job.Type, ":nofanout"),
		ExpiresAt:   job.UserExpiresAt,
		ExpiryScope: job.UserExpiryScope,
	})
	var perm *pipeline.PermanentError
	switch {
	case errors.As(err, &perm):
		p.markFailed(ctx, job.ID, err.Error(), stored.ID)
	case err != nil:
		p.retryOrFail(ctx, job, fmt.Sprintf("replace body: %s", err), stored.ID)
	case out == storageutil.NotABody:
		return false
	default:
		// BodyReplaced, or BodyKept with the submission applied by
		// replaceBody to the row it loaded: a snapshot of this worker's
		// would undo a write that landed since.
		p.markCompleted(ctx, job, stored.ID, time.Since(start).Milliseconds())
	}
	return true
}

// isIngest reports whether jobType names an ingest job.
func isIngest(jobType string) bool {
	kind, _, ok := strings.Cut(jobType, ":")
	return ok && kind == "ingest"
}

// updateStored settles job as an update of stored, the object its source
// key names: the caller's note, data, hints and mentions are applied, the
// object is reinforced, and the job answers with its ID. The body is not
// touched: a re-submission whose body differs is settleKeyedBody's (a
// locator or binary re-submission keeps the stored body and the
// pipeline's output). stored is the object as st, the store the
// submitting principal sees (keyedLookup), released it; a restricted
// principal's copy is rendered (masked text, hidden fields left out, no
// owner note, no sealing fields or content hash), so the submission is
// applied to the stored row, read unscoped, and that row is written.
func (p *WorkerPool) updateStored(ctx context.Context, st storage.StorageDriver, job *storage.Job, stored *storage.KnowledgeObject, durationMs int64) {
	objs := st.Objects()
	if restrictedViewer(ctx) {
		row, err := p.store.Objects().Get(ctx, stored.ID)
		if err != nil {
			p.retryOrFail(ctx, job, fmt.Sprintf("update by source key: load stored row: %s", err), stored.ID)
			return
		}
		stored, objs = row, p.store.Objects()
	}
	sub := submission(job)
	fields, err := ownerNote(ctx, sub).ApplySealed(ctx, stored, p.noteKeys())
	if err != nil {
		p.retryOrFail(ctx, job, fmt.Sprintf("update by source key: %s", err), stored.ID)
		return
	}
	now := time.Now()
	stored.ReinforcementCount++
	stored.LastReinforcedAt = &now
	stored.UpdatedAt = now
	uctx, upEv := p.announceUpdated(ctx, stored, fields)
	if err := objs.Update(uctx, stored); err != nil {
		p.retryOrFail(ctx, job, fmt.Sprintf("update by source key: %s", err), stored.ID)
		return
	}
	p.writeSubmissionEdges(ctx, stored, job)
	p.publishAfter(ctx, upEv)
	p.applyStance(ctx, st.Objects(), sub, stored.ID)
	p.markCompleted(ctx, job, stored.ID, durationMs)
}

// applyReinforcedStance applies the submission's stance to the object a
// content-hash reinforce settled on, through the store as the submitting
// principal sees it (jobScope): a restricted submitter's stance is
// refused there, as on a keyed update.
func (p *WorkerPool) applyReinforcedStance(ctx context.Context, job *storage.Job, sub storageutil.Submission, id string) {
	if sub.Stance == nil {
		return
	}
	sctx, objs := ctx, p.store.Objects()
	if p.jobScope != nil && job.UserPrincipal != "" {
		c, st, err := p.jobScope(ctx, job)
		if err != nil {
			slog.Warn("jobs: apply submission: stance: resolve submitting principal", "object", id, "err", err)
			return
		}
		sctx, objs = c, st.Objects()
	}
	p.applyStance(sctx, objs, sub, id)
}

// applyStance sets the submission's stance on object id through objs.
// Failures are logged, as for the rest of a re-submission applied after
// its write: the object is stored and the job must not fail for it. A
// restricted submitter's stance is refused by its store (owner-private).
func (p *WorkerPool) applyStance(ctx context.Context, objs storage.ObjectStore, sub storageutil.Submission, id string) {
	if err := sub.ApplyStance(ctx, objs, id, time.Now()); err != nil {
		slog.Warn("jobs: apply submission: stance", "object", id, "err", err)
	}
}

// applySubmission applies the job's note, data, hints, mentions,
// sitting, anchor, element parts and stance to the stored object id after
// a content-hash reinforce: the note sealed on an encrypted object, and
// left out when a restricted principal submitted the job (ownerNote).
// Failures are logged: the reinforce already succeeded and the job must
// not fail for it.
func (p *WorkerPool) applySubmission(ctx context.Context, job *storage.Job, id string) {
	sub := submission(job)
	p.applyReinforcedStance(ctx, job, sub, id)
	if sub.Note == "" && len(sub.Data) == 0 && sub.SittingID == "" && sub.Anchor.IsZero() && len(sub.Elements) == 0 {
		return
	}
	stored, err := p.store.Objects().Get(ctx, id)
	if err != nil || stored == nil {
		slog.Warn("jobs: apply submission: load object", "object", id, "err", err)
		return
	}
	if sub.Note != "" && p.restrictedSubmitter(ctx, job) {
		sub.Note = ""
	}
	fields, err := sub.ApplySealed(ctx, stored, p.noteKeys())
	if err != nil {
		slog.Warn("jobs: apply submission", "object", id, "err", err)
		return
	}
	if len(fields) == 0 {
		return
	}
	stored.UpdatedAt = time.Now()
	uctx, upEv := p.announceUpdated(ctx, stored, fields)
	if err := p.store.Objects().Update(uctx, stored); err != nil {
		slog.Warn("jobs: apply submission: update object", "object", id, "err", err)
		return
	}
	p.publishAfter(ctx, upEv)
}

// ownerNote is sub as the caller of ctx (the job's scope) writes it onto
// a stored object: without its note when the caller is a restricted
// principal. The note on a stored object is the owner's (owner-private,
// never rendered to another principal), and a restricted caller's never
// replaces it.
func ownerNote(ctx context.Context, sub storageutil.Submission) storageutil.Submission {
	if restrictedViewer(ctx) {
		sub.Note = ""
	}
	return sub
}

// restrictedViewer reports whether ctx carries a restricted viewer.
func restrictedViewer(ctx context.Context) bool {
	v, ok := sharing.FromContext(ctx)
	return ok && !v.IsUnrestricted()
}

// restrictedSubmitter reports whether job was submitted by a restricted
// principal, as its scope (jobScope) resolves it. A scope that cannot be
// resolved counts as restricted: the job's note is then left out rather
// than written over the owner's.
func (p *WorkerPool) restrictedSubmitter(ctx context.Context, job *storage.Job) bool {
	if p.jobScope == nil || job.UserPrincipal == "" {
		return false
	}
	sctx, _, err := p.jobScope(ctx, job)
	if err != nil {
		slog.Warn("jobs: apply submission: note: resolve submitting principal", "job", job.ID, "err", err)
		return true
	}
	return restrictedViewer(sctx)
}

// noteKeys are the keys a note on an encrypted object is sealed with.
func (p *WorkerPool) noteKeys() storageutil.NoteKeys {
	return storageutil.NoteKeys{Provider: p.keyProvider, Locator: p.encryptLocator}
}

// writeMentionEdges writes the entity rows and the mention edges of the
// stored draft's mentions. The store keeps an edge already there.
func (p *WorkerPool) writeMentionEdges(ctx context.Context, draft *storage.KnowledgeObject) error {
	edges := storage.MentionEdges(draft, draft.Mentions, false, time.Now())
	if _, err := storage.WriteMentionEdges(ctx, p.store.Entities(), p.store.Edges(), draft.Mentions, edges, time.Now().UTC()); err != nil {
		return fmt.Errorf("edge write: mentions: %w", err)
	}
	return nil
}

// writeSubmissionEdges writes the mention edges for the mentions the job
// carries onto stored. The store keeps an edge already there.
func (p *WorkerPool) writeSubmissionEdges(ctx context.Context, stored *storage.KnowledgeObject, job *storage.Job) {
	targets := parseUserMentions(job.UserMentions)
	if len(targets) == 0 {
		return
	}
	edges := storage.MentionEdges(stored, targets, false, time.Now())
	if _, err := storage.WriteMentionEdges(ctx, p.store.Entities(), p.store.Edges(), targets, edges, time.Now().UTC()); err != nil {
		slog.Warn("jobs: update by source key: mention edges", "object", stored.ID, "err", err)
	}
}

// announceUpdated attaches the object.updated after event for the
// object store to write in the update's transaction.
func (p *WorkerPool) announceUpdated(ctx context.Context, obj *storage.KnowledgeObject, fields []string) (context.Context, *storage.OutboxEvent) {
	return events.Announce(ctx, events.TopicObjectUpdated, SourceWorkerPool, events.OriginJob, "", obj.ID, events.ObjectUpdatedPayload{
		ObjectID: obj.ID,
		Type:     obj.Type,
		Fields:   fields,
	})
}

// publishAfter sends the live copy of a committed after event.
func (p *WorkerPool) publishAfter(ctx context.Context, ev *storage.OutboxEvent) {
	if p.bus == nil || ev == nil {
		return
	}
	if err := events.Publish(ctx, p.bus, ev); err != nil {
		slog.Warn("jobs: failed to publish after event", "topic", ev.Topic, "err", err)
	}
}

// reinforceAfterRace reinforces the object another worker inserted with
// draft's content hash concurrently. That insert may not be visible yet (WAL
// delay), so a missing row is retried with short backoff before giving up.
func (p *WorkerPool) reinforceAfterRace(ctx context.Context, draft *storage.KnowledgeObject) (string, error) {
	backoffs := []time.Duration{50 * time.Millisecond, 100 * time.Millisecond, 200 * time.Millisecond}
	var existingID string
	var rerr error
	for i, delay := range backoffs {
		existingID, rerr = p.store.Objects().Reinforce(ctx, draft.ContentHash, draft)
		if rerr == nil {
			break
		}
		if !errors.Is(rerr, sql.ErrNoRows) {
			break
		}
		slog.Debug("jobs: reinforce after race retry",
			"attempt", i+1,
			"delay", delay,
			"hash", draft.ContentHash,
		)
		// Don't sleep after the last attempt.
		if i >= len(backoffs)-1 {
			break
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			rerr = ctx.Err()
		case <-timer.C:
		}
		if ctx.Err() != nil {
			rerr = ctx.Err()
			break
		}
	}
	return existingID, rerr
}

// suppressedDuplicate reports whether the dedup step marked draft
// suppress_output (policy drop), with the existing object it duplicates.
// A mark without a duplicate_of has no object to answer with, so the draft
// is stored.
func suppressedDuplicate(draft *storage.KnowledgeObject) (duplicateOf string, suppressed bool) {
	suppressed, _ = draft.Metadata["suppress_output"].(bool)
	duplicateOf, _ = draft.Metadata["duplicate_of"].(string)
	return duplicateOf, suppressed && duplicateOf != ""
}

// putVectors persists the embedding step's per-model vectors for the stored
// object (a new object's ID, or the reinforced one's). Vectors are additive:
// a failed call or Put never fails the job; the object is queued to be
// embedded again for the models it is left without.
func (p *WorkerPool) putVectors(ctx context.Context, objectID string, draft *storage.KnowledgeObject) {
	var stored error
	if len(draft.Vectors) > 0 {
		if stored = p.store.Embeddings().Put(ctx, objectID, draft.Vectors); stored != nil {
			slog.Warn("jobs: embeddings not stored; ingest continues", "object", objectID, "err", stored)
		}
	}
	// A pool without a migration runner could not run the repair.
	if p.handlers[migrate.JobType] != nil {
		migrate.QueueRepair(ctx, p.store.Jobs(), objectID, draft, stored)
	}
}

// pipelineArchived reports whether name is a stored pipeline that is
// archived. A pipeline in the registry (built-in) is never archived.
func (p *WorkerPool) pipelineArchived(ctx context.Context, name string) bool {
	if name == "" || p.store == nil {
		return false
	}
	if _, err := p.pipelines.Get(name); err == nil {
		return false
	}
	pl, err := p.store.Pipelines().Get(ctx, name)
	return err == nil && pl != nil && pl.Archived
}

// retryOrFail requeues a job after a transient error, failing it once
// its retries are exhausted. The retry waits a delay drawn from the
// pool's backoff policy for the job's retry count (full jitter over
// min(5 s·2^n, 5 min) by default), so a failing provider does not burn
// the retries in seconds.
func (p *WorkerPool) retryOrFail(ctx context.Context, job *storage.Job, msg string, resultIDs ...string) {
	p.retryOrFailClaim(ctx, job, job.Claim, msg, resultIDs...)
}

// retryOrFailClaim is retryOrFail for a job held under claim (a task
// job's claim can move while it runs).
func (p *WorkerPool) retryOrFailClaim(ctx context.Context, job *storage.Job, claim, msg string, resultIDs ...string) {
	p.retryOrFailAfter(ctx, job, claim, msg, time.Time{}, resultIDs...)
}

// retryOrFailAfter is retryOrFailClaim with a floor on the retry time:
// the job waits until the later of its backoff delay and notBefore.
func (p *WorkerPool) retryOrFailAfter(ctx context.Context, job *storage.Job, claim, msg string, notBefore time.Time, resultIDs ...string) {
	jobID := job.ID
	runAfter := p.queue.Now().Add(p.backoff.Delay(job.RetryCount))
	if notBefore.After(runAfter) {
		runAfter = notBefore
	}
	err := p.queue.RequeueAt(ctx, jobID, claim, runAfter)
	switch {
	case err == nil:
	case errors.Is(err, storage.ErrClaimLost):
		// Cancelled, or requeued and claimed by another worker (lease
		// expired): the job is not this worker's to settle.
		slog.Warn("jobs: not requeueing a job this worker no longer holds", "job", jobID)
	default:
		p.markFailed(ctx, jobID, msg, resultIDs...)
	}
}

// markCompleted settles jobID as completed with resultID and publishes
// job.completed. A store that rejects the write leaves the job running
// until stale recovery re-runs it, so the rejection is logged.
//
// Every completion goes through here, so the amendment in-window
// resubmits left on the job is applied to resultID on every path
// (completeJob): a new draft, a keyed update, a reinforce of the object
// holding the content, a dropped duplicate.
func (p *WorkerPool) markCompleted(ctx context.Context, job *storage.Job, resultID string, durationMs int64) {
	p.linkPartOf(ctx, job, resultID)
	if err := p.completeJob(ctx, job, resultID); err != nil {
		slog.Warn("jobs: mark completed", "job", job.ID, "err", err)
	}
	p.noteDegraded(ctx, job)
	p.logPanic("job.completed event", job.ID, func() { p.emitCompleted(ctx, job.ID, durationMs) })
}

// completeAttempts bounds how often completeJob applies an amendment
// that moved on under it before it completes the job anyway.
const completeAttempts = 3

// completeJob settles job as completed with resultID. The job's
// amendment (what in-window resubmits added: notes and hints) is applied
// to resultID first, and the completion lands only while the amendment
// is still the one applied, blanking it in the same write; an amendment
// that moved on meanwhile is applied again, up to completeAttempts
// times, after which the job completes with the amendment left on it
// (the next resubmit applies it, the dedup sweep clears it). An
// amendment is dropped, never applied, when the result ended up sealed
// (amendmentSealed): it is counted, and a warning names the job, the
// object and the reason, never the content.
func (p *WorkerPool) completeJob(ctx context.Context, job *storage.Job, resultID string) error {
	dropped := false
	for attempt := 1; ; attempt++ {
		a, seq, err := p.queue.Amendment(ctx, job.ID)
		if err != nil {
			return err
		}
		if !a.IsZero() && resultID != "" {
			reason := p.amendmentSealed(ctx, job, resultID)
			if reason == "" {
				reason = p.applyAmendment(ctx, resultID, a)
			}
			if reason != "" {
				if !dropped {
					dropped = true
					p.amendmentsDropped.Add(1)
					slog.Warn("jobs: resubmit amendment dropped", "job", job.ID, "object", resultID, "reason", reason)
					if p.observer != nil {
						p.observer.AmendmentDropped(job)
					}
				}
			}
		}
		ok, err := p.queue.CompleteAmended(ctx, job.ID, resultID, seq)
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
		if attempt == completeAttempts {
			return p.queue.Complete(ctx, job.ID, resultID)
		}
	}
}

// Why amendmentSealed refuses an amendment: the result is sealed
// (encrypted, or asked to be), or it cannot be read.
const (
	amendmentRefusedSealed     = "sealed"
	amendmentRefusedUnreadable = "unreadable"
)

// amendmentSealed is why an amendment must not be applied to resultID
// (amendmentRefusedSealed or amendmentRefusedUnreadable), "" when it may: the job asked for encryption, or the result, the
// object its source key names or the one it is part of is encrypted.
// A result that cannot be read is not written to either.
func (p *WorkerPool) amendmentSealed(ctx context.Context, job *storage.Job, resultID string) string {
	if job.UserEncrypt || strings.TrimSpace(job.UserEncryptScope) != "" {
		return amendmentRefusedSealed
	}
	objs := p.store.Objects()
	obj, err := objs.Get(ctx, resultID)
	if err != nil {
		return amendmentRefusedUnreadable
	}
	if obj.Encrypted {
		return amendmentRefusedSealed
	}
	if job.UserSourceKey != "" {
		if o, err := objs.GetBySourceKey(ctx, job.UserSourceKey, job.UserProfile); err == nil && o != nil && o.Encrypted {
			return amendmentRefusedSealed
		}
	}
	if job.UserPartOf != "" {
		if o, err := objs.Get(ctx, job.UserPartOf); err == nil && o.Encrypted {
			return amendmentRefusedSealed
		}
	}
	return ""
}

// applyAmendment appends a's notes to object id's note as blocks and
// adds its hints as user tags, on the object as loaded, read again
// when another write landed first. The object is checked for a seal on
// every load: the write lands only on the row as loaded, so one sealed
// since amendmentSealed looked is never written; it returns
// amendmentRefusedSealed then, "" otherwise. A failure is logged: the
// result is stored and the job does not fail for it.
func (p *WorkerPool) applyAmendment(ctx context.Context, id string, a storage.JobAmendment) string {
	for attempt := 1; attempt <= completeAttempts; attempt++ {
		obj, err := p.store.Objects().Get(ctx, id)
		if err != nil {
			slog.Warn("jobs: resubmit amendment: load object", "object", id, "err", err)
			return ""
		}
		if obj.Encrypted {
			return amendmentRefusedSealed
		}
		var fields []string
		note, added := storageutil.AppendNoteBlocks(obj.InboxNote, a.Notes...)
		if len(added) > 0 {
			obj.InboxNote = note
			fields = append(fields, "inbox_note")
		}
		if tags := storage.MergeTags(obj.Tags, parseUserHints(a.Hints)); len(tags) > len(obj.Tags) {
			obj.Tags = tags
			fields = append(fields, "tags")
		}
		if len(fields) == 0 {
			return ""
		}
		obj.UpdatedAt = time.Now()
		uctx, upEv := p.announceUpdated(ctx, obj, fields)
		err = p.store.Objects().UpdateUnchanged(uctx, obj, obj.ChangeSeq)
		if errors.Is(err, storage.ErrObjectChanged) {
			continue
		}
		if err != nil {
			slog.Warn("jobs: resubmit amendment: update object", "object", id, "err", err)
			return ""
		}
		p.publishAfter(ctx, upEv)
		return ""
	}
	slog.Warn("jobs: resubmit amendment: object kept changing; not applied", "object", id)
	return ""
}

// linkPartOf links resultID to the object the job names, with the
// inverse back, before the job is settled, so a client that sees it
// completed sees the link: an item job's list (Job.UserListOf) contains
// it and it is contained-in the list; any other job's object
// (Job.UserPartOf) has it as a part and it is part-of the object. Only an
// item job puts its result into a list: a UserPartOf that is a list, or a
// UserListOf that is not, links nothing. The link is written only while
// the submitting principal still sees that object: access lost since the
// enqueue leaves the result unlinked. A result that is the object itself
// (a page capture that updated the page it is attached to) links nothing.
// A failure is logged: the result is stored and the job does not fail
// for its link.
func (p *WorkerPool) linkPartOf(ctx context.Context, job *storage.Job, resultID string) {
	parent, item := job.UserPartOf, false
	if job.UserListOf != "" {
		parent, item = job.UserListOf, true
	}
	if parent == "" || resultID == "" || resultID == parent {
		return
	}
	sctx, st := ctx, p.store
	if p.jobScope != nil && job.UserPrincipal != "" {
		var err error
		if sctx, st, err = p.jobScope(ctx, job); err != nil {
			slog.Warn("jobs: part-of link: resolve submitting principal", "job", job.ID, "err", err)
			return
		}
	}
	whole, err := st.Objects().Get(sctx, parent)
	if err != nil {
		slog.Warn("jobs: part-of link: object not visible to the submitting principal; not linked", "job", job.ID, "object", parent, "err", err)
		return
	}
	up, down := graph.LinkPartOf, graph.LinkHasPart
	if item {
		up, down = graph.LinkContainedIn, graph.LinkContains
	}
	if item != (whole.Type == taxonomy.TypeList) {
		slog.Warn("jobs: part-of link: only an item job joins a list; not linked", "job", job.ID, "object", parent, "item_job", item)
		return
	}
	now := time.Now().UTC()
	edge := func(from string, typ graph.LinkType, to string) *storage.Edge {
		return &storage.Edge{
			ID: uuid.NewString(), FromType: storage.EdgeEndpointObject, FromID: from,
			ToType: storage.EdgeEndpointObject, ToID: to, EdgeType: string(typ), Weight: 1, CreatedAt: now,
		}
	}
	if _, err := p.store.Edges().CreateMissing(ctx, []*storage.Edge{
		edge(resultID, up, parent),
		edge(parent, down, resultID),
	}); err != nil {
		slog.Warn("jobs: part-of link", "job", job.ID, "object", resultID, "part_of", parent, "err", err)
	}
}

// logPanic runs fn, which follows the job's settlement: a panic in it is
// logged with its stack and goes no further, so it cannot unsettle the job.
func (p *WorkerPool) logPanic(what, jobID string, fn func()) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("jobs: panic after the job settled; ignored", "job", jobID, "step", what, "panic", fmt.Sprint(r), "stack", string(debug.Stack()))
		}
	}()
	fn()
}

// markFailed settles jobID as failed with reason and publishes job.failed,
// logging a store that rejects the write.
func (p *WorkerPool) markFailed(ctx context.Context, jobID, reason string, objectID ...string) {
	if err := p.queue.Fail(ctx, jobID, reason); err != nil {
		slog.Warn("jobs: mark failed", "job", jobID, "err", err)
	}
	p.emitFailed(ctx, jobID, reason, objectID...)
}

// fanOutItems enqueues one per-item job for each staged item, each
// recorded under scope, the admission scope of the job that staged them,
// so the items count toward that caller's pending share. An item that
// cannot be enqueued is not dropped: the rest are still enqueued, and the
// error says how many were lost so the caller fails the job instead of
// completing it.
func (p *WorkerPool) fanOutItems(ctx context.Context, scope string, items []map[string]any) error {
	if len(items) == 0 {
		return nil
	}
	var failed int
	var firstErr error
	now := time.Now().Truncate(time.Second)
	for _, item := range items {
		content, _ := item["content"].(string)
		link, _ := item["link"].(string)
		if content == "" {
			content = link
		}
		if content == "" {
			continue
		}
		source, _ := item["source"].(string)
		// An item names its own source (a feed's link, a record's
		// field): one labelled as an access authority record is not
		// enqueued, so no item stores itself as the authority's.
		if err := storage.RefuseAuthorityLabel(ctx, storage.LabelField{Name: "source", Value: source}); err != nil {
			slog.Warn("jobs: fanOut item refused", "err", err)
			continue
		}
		itemPipeline, _ := item["pipeline"].(string)
		if itemPipeline == "" {
			itemPipeline = "feed.ingest"
		}
		payload, encoding := Payload(content)
		job := &storage.Job{
			ID:              uuid.New().String(),
			Type:            "ingest:feed_item",
			Status:          storage.JobPending,
			Payload:         payload,
			PayloadEncoding: encoding,
			Pipeline:        itemPipeline,
			Source:          source,
			MaxRetries:      p.maxRetries,
			CreatedAt:       now,
			UpdatedAt:       now,
			AdmissionScope:  scope,
		}
		if err := p.queue.Enqueue(ctx, job); err != nil {
			slog.Warn("jobs: fanOut enqueue failed", "source", source, "err", err)
			failed++
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if p.bus != nil {
			_ = p.bus.Publish(ctx, kitbus.NewEvent(TopicJobEnqueued, SourceWorkerPoolFanOut, job))
		}
	}
	if failed > 0 {
		return fmt.Errorf("fan-out: %d of %d item jobs not enqueued: %w", failed, len(items), firstErr)
	}
	return nil
}

func (p *WorkerPool) emitCompleted(ctx context.Context, jobID string, durationMs int64) {
	if p.bus == nil {
		return
	}
	ev := kitbus.NewEvent(TopicJobCompleted, SourceWorkerPool, events.JobCompletedPayload{
		JobID:       jobID,
		ObjectCount: 1,
		DurationMs:  durationMs,
	})
	if pubErr := p.bus.Publish(ctx, ev); pubErr != nil {
		slog.Warn("jobs: failed to publish job.completed event", "job", jobID, "err", pubErr)
	}
}

func (p *WorkerPool) emitFailed(ctx context.Context, jobID, reason string, objectID ...string) {
	if p.bus == nil {
		return
	}
	payload := events.JobFailedPayload{
		JobID: jobID,
		Error: reason,
	}
	if len(objectID) > 0 {
		payload.ObjectID = objectID[0]
	}
	ev := kitbus.NewEvent(TopicJobFailed, SourceWorkerPool, payload)
	if pubErr := p.bus.Publish(ctx, ev); pubErr != nil {
		slog.Warn("jobs: failed to publish job.failed event", "job", jobID, "err", pubErr)
	}
}

// announceIngested attaches the object.ingested after event for the
// object store to write in the create's transaction.
func (p *WorkerPool) announceIngested(ctx context.Context, draft *storage.KnowledgeObject, durationMs int64) (context.Context, *storage.OutboxEvent) {
	tags := make([]string, len(draft.Tags))
	for i, t := range draft.Tags {
		tags[i] = t.Label
	}
	return events.Announce(ctx, TopicObjectIngested, SourceWorkerPool, events.OriginJob, "", draft.ID, events.ObjectIngestedPayload{
		ObjectID:   draft.ID,
		Type:       draft.Type,
		Source:     draft.Source,
		SourceKey:  draft.SourceKey,
		Pipeline:   draft.Pipeline,
		Tags:       tags,
		ProfileID:  draft.ProfileID,
		DurationMs: durationMs,
		Authors:    ingestedAuthors(draft.Metadata),
	})
}

// ingestedAuthors reads the authors a fetch step stamped into the draft
// metadata, as stamped (typed) or as stored (decoded JSON).
func ingestedAuthors(meta map[string]any) []events.ObjectAuthor {
	raw, ok := meta[storage.MetadataAuthors]
	if !ok {
		return nil
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var out []events.ObjectAuthor
	if json.Unmarshal(b, &out) != nil {
		return nil
	}
	return out
}

func (p *WorkerPool) recoverStaleLoop(ctx context.Context) error {
	ticker := time.NewTicker(p.recoverEvery)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if _, err := p.queue.RecoverStale(ctx, int64(p.staleTimeout.Seconds())); err != nil {
				slog.Warn("jobs: recover stale", "err", err)
			}
		}
	}
}

// pipelineSignature is the derivation signature of the named pipeline in
// this pool's registry; empty when it is unknown or unsigned.
func (p *WorkerPool) pipelineSignature(name string) string {
	pipe, err := p.pipelines.Get(name)
	if err != nil {
		return ""
	}
	return pipe.Signature
}

// providerNeeds reports which breaker-guarded providers pipe calls: the
// LLM when a step declares the llm resource with a usable provider (a
// step without one degrades to heuristics and calls nothing), the
// embedder when a step declares the embedding resource.
func providerNeeds(ctx context.Context, pipe *pipeline.Pipeline) (llm, embedder bool) {
	if pipe == nil {
		return false, false
	}
	for _, step := range pipe.Steps {
		for _, r := range step.Contract().Resources {
			switch r {
			case pipeline.ResourceEmbedding:
				embedder = true
			case pipeline.ResourceLLM:
				if ps, ok := pipeline.AsProviderStep(step); ok {
					for _, u := range ps.ProviderUses(ctx) {
						if u.Resource == pipeline.ResourceLLM && u.Usable {
							llm = true
						}
					}
					continue
				}
				llm = true
			}
		}
	}
	return llm, embedder
}

// UnavailableProvider reports whether a run of pipelineName may not start
// now for its providers: a breaker of a provider the pipeline needs is
// open, or half-open with its probe out. provider names the breaker
// (the one free last when several are out) and until is when every
// needed provider may be tried again. An unknown pipeline, or nil
// breakers, is never held back.
func UnavailableProvider(ctx context.Context, pipes pipeline.Registry, b *providers.Breakers, pipelineName string) (provider string, until time.Time, unavailable bool) {
	if b == nil {
		return "", time.Time{}, false
	}
	pipe, err := pipes.Get(pipelineName)
	if err != nil {
		return "", time.Time{}, false
	}
	needLLM, needEmbed := providerNeeds(ctx, pipe)
	check := func(need bool, pb *providers.ProviderBreaker) {
		if !need {
			return
		}
		if u, ok := pb.Ready(); !ok {
			unavailable = true
			if provider == "" || u.After(until) {
				provider, until = pb.Name(), u
			}
		}
	}
	check(needLLM, b.LLM())
	check(needEmbed, b.Embedder())
	return provider, until, unavailable
}

// reserveProviders is UnavailableProvider for a run about to start under
// g. When every provider the pipeline needs may be tried, the probe of
// each half-open breaker among them is kept for g: one run probes, and
// the runs starting alongside wait for its outcome instead of starting
// and having their calls refused (they would complete degraded). When
// any may not, nothing stays reserved and until is when all may.
func reserveProviders(ctx context.Context, pipes pipeline.Registry, b *providers.Breakers, g *providers.RunGuard, pipelineName string) (until time.Time, unavailable bool) {
	pipe, err := pipes.Get(pipelineName)
	if err != nil {
		return time.Time{}, false
	}
	needLLM, needEmbed := providerNeeds(ctx, pipe)
	for _, n := range []struct {
		need bool
		pb   *providers.ProviderBreaker
	}{{needLLM, b.LLM()}, {needEmbed, b.Embedder()}} {
		if !n.need {
			continue
		}
		if u, ok := g.Reserve(n.pb); !ok {
			unavailable = true
			if u.After(until) {
				until = u
			}
		}
	}
	if unavailable {
		g.Release()
	}
	return until, unavailable
}

// deferForProviders puts job back to pending, without spending a retry,
// when a provider its pipeline needs is unavailable: its breaker is open
// (the job waits for the cooldown) or half-open with its probe out or
// kept for another run. The job has made no paid call yet, so waiting
// costs nothing. A job that may start holds the probe of each half-open
// breaker it needs (reserveProviders). It reports whether the job was
// put off.
func (p *WorkerPool) deferForProviders(ctx context.Context, job *storage.Job, g *providers.RunGuard) bool {
	until, wait := reserveProviders(ctx, p.pipelines, p.breakers, g, job.Pipeline)
	if !wait {
		return false
	}
	switch err := p.queue.Defer(ctx, job.ID, job.Claim, until); {
	case err == nil:
		p.deferredAtStart.Add(1)
		if p.observer != nil {
			p.observer.RunDeferred(job)
		}
		slog.Info("jobs: provider unavailable; run put off", "job", job.ID, "until", until)
	case errors.Is(err, storage.ErrClaimLost):
		slog.Warn("jobs: not deferring a job this worker no longer holds", "job", job.ID)
	default:
		slog.Warn("jobs: defer job", "job", job.ID, "err", err)
	}
	return true
}

// providerWait is the earliest a run that just failed may be retried for
// its providers: the latest Retry-After a provider answered it with
// (capped at providers.MaxProviderRetryAfter) and, when an embedder call
// in it failed or was refused and the embedder breaker is open, the time
// that breaker lets a probe through; zero when neither applies.
func (p *WorkerPool) providerWait(ctx context.Context) time.Time {
	g := providers.RunGuardFrom(ctx)
	if g == nil || p.breakers == nil {
		return time.Time{}
	}
	wait := g.RetryNotBefore()
	if g.EmbedderFailed() {
		if until := p.breakers.Embedder().Snapshot().OpenUntil; until.After(wait) {
			wait = until
		}
	}
	return wait
}

// noteDegraded marks a completed run degraded when any of its LLM calls
// failed or was refused: it is counted and the job's log says so. The
// missing enrichment is not redone automatically.
func (p *WorkerPool) noteDegraded(ctx context.Context, job *storage.Job) {
	g := providers.RunGuardFrom(ctx)
	if g == nil || g.LLMTrouble() == 0 {
		return
	}
	p.degradedRuns.Add(1)
	if p.observer != nil {
		p.observer.RunDegraded(job)
	}
	line := fmt.Sprintf("llm unavailable: %d calls refused or failed; enrichment incomplete", g.LLMTrouble())
	if err := p.queue.Annotate(ctx, job.ID, line); err != nil {
		slog.Warn("jobs: note degraded run", "job", job.ID, "err", err)
	}
}
