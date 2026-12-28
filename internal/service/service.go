// Package service holds the business operations behind dpkms's REST and
// gRPC servers and ctxt's local commands: analyze and capture, search,
// inbox, links, batches, backup and restore, and re-analysis.
package service

import (
	"cmp"
	"context"
	"encoding/csv"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	kitbus "hop.top/kit/go/runtime/bus"

	"github.com/google/uuid"

	"hop.top/kit/go/runtime/domain"

	"github.com/ideacrafterslabs/ctxt/internal/admission"
	"github.com/ideacrafterslabs/ctxt/internal/composition"
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/events"
	"github.com/ideacrafterslabs/ctxt/internal/expiry"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/keys"
	"github.com/ideacrafterslabs/ctxt/internal/keys/hashkey"
	"github.com/ideacrafterslabs/ctxt/internal/mentions"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	pipesteps "github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/projection"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/ranking"
	registrysync "github.com/ideacrafterslabs/ctxt/internal/registry"
	"github.com/ideacrafterslabs/ctxt/internal/retrieval"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/steps"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
	"github.com/ideacrafterslabs/ctxt/internal/tagfilter"
	"github.com/ideacrafterslabs/ctxt/internal/taglabel"
	"github.com/ideacrafterslabs/ctxt/pkg/taxonomy"
)

// Service coordinates all business operations.
type Service struct {
	// store is the unscoped driver. Nothing reads it directly: request
	// paths go through Store(ctx), which scopes it to the caller's
	// viewer, and the constructor hands it to the components that run
	// as the system (step discovery and install, the pipeline domain
	// service).
	store     storage.StorageDriver
	Queue     *jobs.Queue
	Pipes     pipeline.Registry
	Search    *search.Engine
	Discovery *steps.StepDiscovery
	// Installer installs and removes steps under steps.path.
	Installer *steps.Installer
	Bus       kitbus.Bus
	Cfg       config.Config

	// pipelineSvc delegates pipeline CRUD to kit/runtime/domain so
	// pre_validated / pre_persisted veto seams fire on every
	// lifecycle op. The service is unexported because the public API
	// surface (CreatePipeline / DeletePipeline / ArchivePipeline /
	// UnarchivePipeline) routes through it internally — callers keep
	// the same method shapes.
	pipelineSvc *domain.Service[storage.Pipeline]

	// policyPub is the domain.EventPublisher attached to pipelineSvc.
	// nil in tests and outside dpkms serve; non-nil when the daemon
	// has wired kit/runtime/policy on the bus.
	policyPub domain.EventPublisher
	// authority holds the access state an external authority provisions
	// (record-level entries); nil when the instance takes none.
	authority sharing.Holder

	// registryTokens is where stored registry tokens are read from
	// (WithRegistryTokens); registryAuth applies them to every request
	// to a configured registry. Both nil: registry requests go
	// unauthenticated.
	registryTokens registrysync.TokenSource
	registryAuth   *registrysync.Credentials

	// viewers resolves each non-owner principal's viewer from the
	// store's sharing registry (ADR-080 §4); the transports call it
	// after authentication. nil without a store.
	viewers *sharing.Resolver

	// expiryAt is where the last expiry sweep stopped short;
	// expiryExamineMax overrides DefaultExpiryExamineMax.
	expiryAt         expiryPosition
	expiryExamineMax int
	// sweepOwed: the last expiry run's placeholder sweep failed; the next
	// run sweeps even with nothing expired.
	sweepOwed atomic.Bool

	// expiryLocator optionally resolves free-form natural-language
	// expiry_scope instructions when deterministic rules do not match.
	expiryLocator expiry.SpanLocator
	// partialExpiry allows an expiry scope (AllowPartialExpiry); off.
	partialExpiry bool
	// keyProvider and encryptLocator implement opt-in per-capture / per-watch
	// encryption (whole content or natural-language scope).
	keyProvider    keys.Provider
	encryptLocator keys.SpanLocator
	// hashKeys hands out the content hash key an encrypted raw capture's
	// hash is keyed with (sealHashKey); nil without a key provider.
	hashKeys *hashkey.Keyer
	// contentProvider is the model `ctxt content` generates with; the
	// zero value has none (named types then list, prompts fail).
	contentProvider providers.ContentProvider
	// suggestModel is the model suggestions ask for new tags and
	// mentions (WithSuggestModel); nil or the stub: existing values only.
	suggestModel providers.LLMProvider
	// suggestModelHosted reports that suggestModel sends text to a
	// third party: asked only with providers.suggest.allow_hosted.
	suggestModelHosted bool
	// suggestEmbedder reports the embedder related and seen-before
	// would use on a draft (WithSuggestEmbedder).
	suggestEmbedder SuggestEmbedder
	// suggestModelTimeout bounds one suggestion model call; zero is
	// defaultSuggestModelTimeout.
	suggestModelTimeout time.Duration
	// configSnapshot hands out the running instance's current config
	// (WithConfigSnapshot); profile reads take it once per call. nil
	// reads Cfg.
	configSnapshot func() *config.Config
	// startDefault is the default profile the operator chose at start
	// (WithStartDefaultProfile); nil leaves it to the config.
	startDefault *string
	// profileWriter writes the instance's profile definitions
	// (WithProfileWriter); nil refuses every served profile write.
	profileWriter *config.ProfileWriter

	// admission is the submission admission state (admission.go), made
	// on first use.
	admission *admitter
	admitOnce sync.Once

	// sources are the running server's breakers and worker counts
	// (SetRuntimeSources); nil outside a running server.
	sourcesMu sync.Mutex
	sources   *runtimeSources
}

func utcTimePtr(t *time.Time) *time.Time {
	if t == nil || t.IsZero() {
		return nil
	}
	u := t.UTC()
	return &u
}

// Option configures a Service at construction time. Existing call
// sites that pass only a config value keep working (the variadic
// cfg arg is preserved); new behaviors (policy publisher, etc.) ride
// in via Option closures.
type Option func(*Service)

// WithAuthorityAccess gives the service the access state an external
// authority provisions (internal/bosaccess): the viewers it resolves then
// carry the record-level reads the state allows at the moment of each
// request, for principals bound to an address at the authority.
func WithAuthorityAccess(h sharing.Holder) Option {
	return func(s *Service) { s.authority = h }
}

// WithPolicyPublisher attaches a domain.EventPublisher to the
// internal domain.Service[Pipeline] so policy.Engine can veto
// kit.runtime.entity.pre_persisted events. The daemon constructs the
// publisher from internal/policy.Init.
func WithPolicyPublisher(p domain.EventPublisher) Option {
	return func(s *Service) { s.policyPub = p }
}

// WithReservedStepNames refuses step installs under names reserved
// reports (the built-in steps: builtins.IsStepName).
func WithReservedStepNames(reserved func(string) bool) Option {
	return func(s *Service) { s.Installer.Reserved = reserved }
}

// WithRegistryTokens makes every request to a configured registry
// (manifest fetch, entity sync, entitlements, entity pull, step download,
// bookmark search) carry that registry's stored token per its auth
// config. ctxt passes the OS keychain store.
func WithRegistryTokens(tokens registrysync.TokenSource) Option {
	return func(s *Service) { s.registryTokens = tokens }
}

// New creates a new service instance.
func New(store storage.StorageDriver, queue *jobs.Queue, pipes pipeline.Registry, engine *search.Engine, stepsPath string, bus kitbus.Bus, cfg ...config.Config) *Service {
	return NewWithOptions(store, queue, pipes, engine, stepsPath, bus, nil, cfg...)
}

// NewWithOptions is the explicit constructor used by callers that need
// to wire optional behaviors (e.g. policy publisher). Existing callers
// of New continue to work unchanged.
func NewWithOptions(store storage.StorageDriver, queue *jobs.Queue, pipes pipeline.Registry, engine *search.Engine, stepsPath string, bus kitbus.Bus, opts []Option, cfg ...config.Config) *Service {
	discovery := steps.NewStepDiscovery(store)

	if bus == nil {
		bus = kitbus.New()
	}

	var c config.Config
	if len(cfg) > 0 {
		c = cfg[0]
	} else {
		// no config given: built-in search defaults (history recording on)
		c.Search = config.DefaultSearchConfig()
	}

	s := &Service{
		store:     store,
		Queue:     queue,
		Pipes:     pipes,
		Search:    engine,
		Discovery: discovery,
		Installer: &steps.Installer{Dir: stepsPath, Store: store, Discovery: discovery},
		Bus:       bus,
		Cfg:       c,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	if s.registryTokens != nil {
		s.registryAuth = registrysync.NewCredentials(c.Registries, s.registryTokens)
		discovery.WithCredentials(s.registryAuth)
	}
	if store != nil {
		s.pipelineSvc = newPipelineService(store.Pipelines(), s.policyPub, s.validatePipelineCreate)
		s.viewers = sharing.NewResolver(store.Sharing()).WithRegistry(store.Auth())
		if s.authority != nil {
			s.viewers.WithRecords(sharing.AuthorityRecords{Holder: s.authority, Identities: store.Auth().Identities()})
		}
	}
	return s
}

// Viewers is the resolver the transports give each authenticated
// principal its viewer through: the owner is unrestricted, anyone else
// gets the viewer compiled from its grants over this service's store.
// nil for a service with no store, which resolves every non-owner to
// the zero viewer.
func (s *Service) Viewers() *sharing.Resolver { return s.viewers }

// Store returns the storage driver as the caller of ctx may see it:
// the driver itself for an unrestricted viewer; for a restricted one a
// driver whose reads answer through the viewer's predicate (hidden
// rows are absent, owner-only stores refuse) and whose every released
// object is rendered (ADR-080 §5) and recorded in the request's ledger
// (§8) before a handler can touch it; and a driver whose every read
// fails closed for a context no transport attached a viewer to, which
// is a transport bug and stays loud (§4). Every read the service
// performs on a caller's behalf goes through it; callers that act as
// the system (pipeline, jobs, housekeeping, the CLI at the owner's
// terminal) attach sharing.Unrestricted to their context, and say so.
func (s *Service) Store(ctx context.Context) storage.StorageDriver {
	return sharing.Scoped(ctx, s.store, s.provenance, sharing.WithPreviewBytes(s.previewBytes()))
}

// Outbox is the instance's event outbox (ADR-075 §4), or nil when the
// driver has none. It reads the unscoped store: callers filter per
// viewer themselves.
func (s *Service) Outbox() storage.OutboxStore {
	if p, ok := s.store.(interface{ Outbox() storage.OutboxStore }); ok {
		return p.Outbox()
	}
	return nil
}

// announce attaches the after event of an object mutation to ctx, for
// the object store to write in the mutation's transaction, and returns
// it for publish. The actor is the request's principal.
func (s *Service) announce(ctx context.Context, topic kitbus.Topic, source, objectID string, payload any) (context.Context, *storage.OutboxEvent) {
	actor := ""
	if v, ok := sharing.FromContext(ctx); ok {
		actor = v.PrincipalID()
	}
	return events.Announce(ctx, topic, source, events.OriginAPI, actor, objectID, payload)
}

// publish sends the live copy of a committed after event.
func (s *Service) publish(ctx context.Context, ev *storage.OutboxEvent) {
	_ = events.Publish(ctx, s.Bus, ev)
}

// provenance adapts the pipeline registry to the render layer: the
// step contracts of the pipeline named name, with or without its @vN
// suffix, so the derived rule can tell what each stored field was
// computed from.
func (s *Service) provenance(name string) ([]sharing.StepContract, bool) {
	if s.Pipes == nil || name == "" {
		return nil, false
	}
	p, err := s.Pipes.Get(name)
	if err != nil {
		if base, _, ok := strings.Cut(name, "@"); !ok || base == name {
			return nil, false
		} else if p, err = s.Pipes.Get(base); err != nil {
			return nil, false
		}
	}
	steps := make([]sharing.StepContract, 0, len(p.Steps))
	for _, st := range p.Steps {
		c := st.Contract()
		steps = append(steps, sharing.StepContract{Name: st.Name(), Requires: c.Requires, Produces: c.Produces})
	}
	return steps, true
}

// viewer is the viewer attached to ctx as storage sees it: nil when
// none was attached, so every read refuses.
func (s *Service) viewer(ctx context.Context) storage.Viewer {
	v, ok := sharing.FromContext(ctx)
	if !ok {
		return nil
	}
	return v
}

// ErrPipelineNotFound is returned by Analyze/Enqueue when the resolved
// pipeline name does not exist in the registry. Callers (HTTP handler,
// CLI) surface this as a 422 / non-zero exit rather than silently
// dropping the job. Previously a job was enqueued referencing a
// non-existent pipeline name (e.g. when --type document picked up the
// fallback "text.short" or any other path) — the worker would then fail
// to dispatch silently and the data would be lost without any signal to
// the operator. Failing loudly at enqueue time keeps the queue honest.
var ErrPipelineNotFound = errors.New("pipeline not found")

// ErrPipelineArchived is returned by Analyze/Enqueue when the resolved
// pipeline exists but is archived. Archived pipelines are retained but
// disabled (US-0105); callers surface this as 409 Conflict.
var ErrPipelineArchived = errors.New("pipeline is archived")

// ErrPipelineContentConflict is returned by Analyze when the request
// supplies its content (AnalyzeRequest.SuppliedContent) and names a
// pipeline that fetches the source, which would replace that content
// with what the server fetched. Callers surface it as 422.
var ErrPipelineContentConflict = errors.New("pipeline fetches the source but content was supplied")

// pipelineFetches reports whether the named pipeline fetches its content
// from outside the store: a url.* pipeline, or one with a network step.
func (s *Service) pipelineFetches(ctx context.Context, name string) bool {
	if strings.HasPrefix(name, "url.") {
		return true
	}
	if p, err := s.Pipes.Get(name); err == nil {
		for _, st := range p.Steps {
			if IsNetworkStep(st.Name()) {
				return true
			}
		}
		return false
	}
	if s.store == nil {
		return false
	}
	p, err := s.Store(ctx).Pipelines().Get(ctx, name)
	if err != nil || p == nil {
		return false
	}
	for _, st := range p.Steps {
		if IsNetworkStep(st.Name) {
			return true
		}
	}
	return false
}

// pipelineArchived reports whether name resolves to an archived
// store-backed pipeline. Registry built-ins are never archived, so a
// registry hit short-circuits to false.
func (s *Service) pipelineArchived(ctx context.Context, name string) bool {
	if name == "" || s.store == nil {
		return false
	}
	if _, err := s.Pipes.Get(name); err == nil {
		return false
	}
	p, err := s.Store(ctx).Pipelines().Get(ctx, name)
	return err == nil && p != nil && p.Archived
}

// pipelineExists reports whether a pipeline name resolves. Pipelines live
// in two places: the in-memory registry (built-ins, registered at
// startup) and the pipelines store (user-created via CreatePipeline,
// which persists only — it never mutates the registry). A check against
// the registry alone rejects every user-created pipeline, so both
// sources must be consulted for the answer to be correct.
func (s *Service) pipelineExists(ctx context.Context, name string) bool {
	if name == "" {
		return false
	}
	if _, err := s.Pipes.Get(name); err == nil {
		return true
	}
	if s.store == nil {
		return false
	}
	p, err := s.Store(ctx).Pipelines().Get(ctx, name)
	return err == nil && p != nil
}

// pipelineNotFoundError is the ErrPipelineNotFound error for op. For a
// built-in pipeline left unregistered it names the missing provider
// role(s) and how to install them.
func (s *Service) pipelineNotFoundError(op, contentType, pipelineName string) error {
	if reason, ok := pipeline.UnavailableReason(s.Pipes, pipelineName); ok {
		return fmt.Errorf("%s: %w: type=%q pipeline=%q: %s", op, ErrPipelineNotFound, contentType, pipelineName, reason)
	}
	return fmt.Errorf("%s: %w: type=%q pipeline=%q (no pipeline registered for this content type)",
		op, ErrPipelineNotFound, contentType, pipelineName)
}

// AnalyzeResult is what an analyze submission settled as: a job the
// worker runs, or an object stored or kept without one.
type AnalyzeResult struct {
	// JobID is the enqueued job; "" when the submission enqueued none.
	JobID string `json:"job_id,omitempty"`
	// ObjectID is the object the submission settled on without a job: the
	// raw path's stored or updated object, or the existing object a
	// dropped duplicate resolved to. "" when a job was enqueued.
	ObjectID string `json:"object_id,omitempty"`
	// Replayed is true when the submission's idempotency key resolved to
	// a job an earlier submission enqueued: nothing new was enqueued.
	Replayed bool `json:"-"`
	// Deduplicated is "content" when an identical request from the same
	// caller within the dedup window answered: JobID is that request's
	// job, DuplicateAgeS its age, and nothing was enqueued.
	Deduplicated  string `json:"deduplicated,omitempty"`
	DuplicateAgeS int    `json:"duplicate_age_s,omitempty"`
	// Status is "failed" when a resend marked NoReplay resolved to a
	// failed job, and "failed" or "cancelled" when a dedup answer's job
	// ended so: JobID is that job, answered as it is, and Rerun is
	// false. "" otherwise.
	Status string `json:"status,omitempty"`
	// Rerun is set, to false, with Status: the job was not re-run.
	Rerun *bool `json:"replayed,omitempty"`
	// Resubmit is ResubmitUpdated when the request was merged into an
	// earlier capture of the caller in the dedup window (see
	// mergeResubmit): JobID is that capture's job, ObjectID its object
	// when the job had completed, DuplicateAgeS its age, and nothing was
	// enqueued. Updated lists the capture's fields the merge changed
	// (raw_content, inbox_note, tags); empty when it brought nothing new.
	Resubmit string   `json:"resubmit,omitempty"`
	Updated  []string `json:"updated,omitempty"`
}

// keyHit is the answer to a submission whose idempotency key resolved
// to job id: replayed, or, for a NoReplay resend of a failed job, that
// job as it is.
func keyHit(id string, failedKept bool) AnalyzeResult {
	if failedKept {
		rerun := false
		return AnalyzeResult{JobID: id, Replayed: true, Status: string(storage.JobFailed), Rerun: &rerun}
	}
	return AnalyzeResult{JobID: id, Replayed: true}
}

// ID is the job ID, or the object ID when no job was enqueued.
func (r AnalyzeResult) ID() string {
	if r.JobID != "" {
		return r.JobID
	}
	return r.ObjectID
}

// Analyze is AnalyzeSubmission's ID: the job ID, or the object ID when
// the submission settled without a job (see AnalyzeResult.ID). A caller
// that must tell the two apart, to poll the job, uses AnalyzeSubmission.
func (s *Service) Analyze(ctx context.Context, req AnalyzeRequest) (string, error) {
	res, err := s.AnalyzeSubmission(ctx, req)
	return res.ID(), err
}

// analyzeHook, when set, sees every request AnalyzeSubmission receives,
// before anything else; a test sets it (SetAnalyzeHook) to record what a
// transport handed the service.
var analyzeHook func(AnalyzeRequest)

// AnalyzeSubmission enqueues a content analysis job and returns its ID.
// When req.Raw is true, skips AI enrichment and stores the object
// immediately with Status "raw": no job exists, the result carries the
// object ID. A duplicate the policy drops likewise resolves to the
// existing object's ID without a job.
//
// When the resolved pipeline does not exist in the registry, it returns
// an error wrapping ErrPipelineNotFound rather than enqueueing a job that
// the worker would silently fail to dispatch. The raw path is exempt
// because it bypasses the pipeline entirely and persists the object
// directly.
func (s *Service) AnalyzeSubmission(ctx context.Context, req AnalyzeRequest) (AnalyzeResult, error) {
	t, err := s.admitLookup(ctx, pathAnalyze)
	if err != nil {
		return AnalyzeResult{}, fmt.Errorf("analyze: %w", err)
	}
	return s.analyzeAdmitted(ctx, t, req)
}

// SubmitAnalyze is the transports' analyze entry (POST /analyze, gRPC
// Analyze): AnalyzeSubmission with content dedup (kind analyze) on. The
// key is computed after the lookup token is taken.
func (s *Service) SubmitAnalyze(ctx context.Context, req AnalyzeRequest) (AnalyzeResult, error) {
	t, err := s.admitLookup(ctx, pathAnalyze)
	if err != nil {
		return AnalyzeResult{}, fmt.Errorf("analyze: %w", err)
	}
	if key, ok := dedupKeyAnalyze(dedupKindAnalyze, req); ok {
		req.dedupKey = key
		req.resubmitKey, _ = resubmitKeyAnalyze(req)
	}
	return s.analyzeAdmitted(ctx, t, req)
}

// analyzeAdmitted is AnalyzeSubmission under a ticket an entry already
// took: the entries that admit before their own checks, and those whose
// one ticket covers many submissions (a batch, a sync of every feed).
func (s *Service) analyzeAdmitted(ctx context.Context, t admitTicket, req AnalyzeRequest) (AnalyzeResult, error) {
	if analyzeHook != nil {
		analyzeHook(req)
	}
	req, llmTimeout, err := s.prepareSubmission(ctx, req)
	if err != nil {
		return AnalyzeResult{}, fmt.Errorf("analyze: %w", err)
	}
	now := s.admit().clock().Truncate(time.Second)
	detectedType, jobSource := analyzeTarget(req)

	// Raw mode: bypass pipeline entirely; persist as-is.
	if req.Raw {
		id, err := s.analyzeRaw(ctx, req, detectedType, jobSource, now)
		if err != nil {
			return AnalyzeResult{}, err
		}
		return AnalyzeResult{ObjectID: id}, nil
	}

	// A replayed submission (same client-generated idempotency key) must
	// resolve to the job the first attempt enqueued — a response lost in
	// transit after the enqueue would otherwise duplicate the payload. A
	// failed job is re-run under the same key instead, unless the
	// request is an automatic resend (NoReplay).
	if jobID, hit, kept, err := s.dedupeOnIdempotencyKey(ctx, t, req.IdempotencyKey, req.NoReplay); err != nil {
		return AnalyzeResult{}, fmt.Errorf("analyze: %w", err)
	} else if hit {
		return keyHit(jobID, kept), nil
	}

	// Content dedup, after the idempotency key: an identical request in
	// the window answers with its job. The lock is held until the new
	// job is enqueued.
	// A request with the same content as an earlier capture in the
	// window, which key v1 missed, may be merged into it
	// (mergeResubmit).
	dd, err := s.contentDedup(ctx, req.dedupKey, req.resubmitKey, now)
	if err != nil {
		return AnalyzeResult{}, fmt.Errorf("analyze: %w", err)
	}
	defer dd.release()
	if dd.prev != nil {
		if res, merged, err := s.mergeResubmit(ctx, req, dd, now); err != nil {
			return AnalyzeResult{}, fmt.Errorf("analyze: %w", err)
		} else if merged {
			return res, nil
		}
	}
	if dd.hit != nil {
		return *dd.hit, nil
	}

	pipelineName, err := s.resolveAnalyzePipeline(ctx, req, jobSource)
	if err != nil {
		return AnalyzeResult{}, err
	}

	req, err = s.captureForTarget(ctx, req)
	if err != nil {
		return AnalyzeResult{}, err
	}

	if objectID, settled, err := s.settleOnStored(ctx, req, jobSource); err != nil {
		return AnalyzeResult{}, err
	} else if settled {
		return AnalyzeResult{ObjectID: objectID}, nil
	}

	wantEncrypt, encryptScope, err := s.resolveAnalyzeEncryption(req)
	if err != nil {
		return AnalyzeResult{}, err
	}

	partOf, err := s.capturePartOf(ctx, req)
	if err != nil {
		return AnalyzeResult{}, fmt.Errorf("analyze: %w", err)
	}

	payload, encoding := jobs.Payload(req.Content)
	principal, identity := submittingPrincipal(ctx)
	job := &storage.Job{
		ID:               uuid.New().String(),
		Type:             ingestJobType(detectedType, req.NoFanout),
		Status:           storage.JobPending,
		Payload:          payload,
		PayloadEncoding:  encoding,
		Pipeline:         pipelineName,
		Source:           jobSource,
		MaxRetries:       3,
		CreatedAt:        now,
		UpdatedAt:        now,
		UserMentions:     req.Mentions,               // forwarded to draft.Mentions in worker.
		UserHints:        req.Hints,                  // forwarded to draft.Tags (Source:"user") in worker.
		UserProfile:      req.Profile,                // forwarded to draft.ProfileID in worker.
		UserNote:         req.Note,                   // forwarded to draft.InboxNote in worker.
		UserStance:       storage.Stance(req.Stance), // validated above; forwarded to draft.Stance in worker.
		UserData:         req.Data,                   // forwarded to draft.Metadata["data"] in worker.
		UserSourceKey:    req.SourceKey,              // forwarded to draft.SourceKey in worker.
		UserExpiresAt:    utcTimePtr(req.ExpiresAt),
		UserExpiryScope:  strings.TrimSpace(req.ExpiryScope),
		UserEncrypt:      wantEncrypt,
		UserEncryptScope: encryptScope,
		UserAmbient:      req.ambientContext(), // forwarded to draft metadata + SessionID in worker.
		UserPrincipal:    principal,            // the worker's keyed lookup and update run as it.
		UserIdentity:     identity,
		UserLLMTimeout:   storage.CallTimeout(llmTimeout), // validated above; the worker bounds each model call with it.
		IdempotencyKey:   req.IdempotencyKey,
		UserPartOf:       partOf,        // the worker links the result part-of it.
		UserListOf:       req.listOf,    // an item capture's list: the worker links the result into it.
		UserSittingID:    req.SittingID, // forwarded to draft.Metadata["sitting_id"] in worker.
		UserAnchor:       req.Anchor,    // forwarded to draft.Metadata["anchor"] in worker.
		UserElements:     req.Elements,  // forwarded to draft.Metadata["elements"] in worker; none when encrypting.
		DedupKey:         dd.stored,
		ResubmitKey:      dd.resubmit,
	}
	return s.enqueueAnalyzeJob(ctx, t, req, job)
}

// ingestJobType is the job type an analyze submission of detectedType
// enqueues; noFanout marks a job whose result starts no follow-up work.
func ingestJobType(detectedType string, noFanout bool) string {
	if noFanout {
		return "ingest:" + detectedType + ":nofanout"
	}
	return "ingest:" + detectedType
}

// enqueueAnalyzeJob enqueues job for req under t and announces it. A
// refusal at the gate is returned as is; an insert that lost the race
// against a concurrent replay of the same idempotency key answers with
// the job that won.
func (s *Service) enqueueAnalyzeJob(ctx context.Context, t admitTicket, req AnalyzeRequest, job *storage.Job) (AnalyzeResult, error) {
	if err := s.enqueueAdmitted(ctx, t, job); err != nil {
		if admission.Refused(err) {
			return AnalyzeResult{}, fmt.Errorf("analyze: %w", err)
		}
		// Lost the insert race against a concurrent replay: the partial
		// unique index on the key rejected this row, so the surviving job
		// is the answer.
		if jobID, hit, kept, lerr := s.dedupeOnIdempotencyKey(ctx, t, req.IdempotencyKey, req.NoReplay); lerr == nil && hit {
			return keyHit(jobID, kept), nil
		}
		return AnalyzeResult{}, err
	}
	_ = s.Bus.Publish(ctx, kitbus.NewEvent(events.TopicJobEnqueued, "service.analyze", job))
	return AnalyzeResult{JobID: job.ID}, nil
}

// prepareSubmission checks req before anything is looked up or stored:
// limits and the LLM timeout (returned), content decoding, the stance a
// restricted principal may not set, a source erased for good. The
// idempotency key is scoped to the submitting principal.
func (s *Service) prepareSubmission(ctx context.Context, req AnalyzeRequest) (AnalyzeRequest, time.Duration, error) {
	llmTimeout, err := s.validateSubmission(req)
	if err != nil {
		return req, 0, err
	}
	if err := s.refusePartialExpiry(req.ExpiryScope); err != nil {
		return req, 0, err
	}
	req, err = decodeContent(req)
	if err != nil {
		return req, 0, err
	}
	if err := refuseSubmissionLabel(ctx, req); err != nil {
		return req, 0, err
	}
	if err := refuseRestrictedStance(ctx, req.Stance != ""); err != nil {
		return req, 0, err
	}
	if err := s.refuseErasedSource(ctx, req.SourceKey); err != nil {
		return req, 0, err
	}
	req.IdempotencyKey = idempotencyKeyOf(ctx, req.IdempotencyKey)
	return req, llmTimeout, nil
}

// refuseErasedSource refuses a source key erased with a tombstone, before
// the submission writes anything on its way to the job (an item's list).
// The stores refuse it too: this is the early answer, not the guard.
func (s *Service) refuseErasedSource(ctx context.Context, sourceKey string) error {
	tombs := s.store.Tombstones()
	if sourceKey == "" || tombs == nil {
		return nil
	}
	erased, err := tombs.Exists(ctx, sourceKey)
	if err != nil {
		return fmt.Errorf("check erased source: %w", err)
	}
	if erased {
		return storage.ErrSourceErased
	}
	return nil
}

// analyzeTarget is the content type and source req is ingested as. Text
// that is a URL is promoted to type url, sourced at the URL; supplied
// content stays text under its source whatever it holds.
func analyzeTarget(req AnalyzeRequest) (detectedType, jobSource string) {
	detectedType = req.Type
	if detectedType == taxonomy.TypeText && isHTTPURL(req.Content) && !req.SuppliedContent {
		detectedType = taxonomy.TypeURL
	}
	jobSource = req.Source
	if detectedType == taxonomy.TypeURL && !req.SuppliedContent {
		jobSource = strings.TrimSpace(req.Content)
	}
	return detectedType, jobSource
}

// settleOnStored settles req on an object already stored, with no job:
// a keyed repeat, or a duplicate the policy drops. It returns the
// object's ID and true when it did; the error is ready to return.
func (s *Service) settleOnStored(ctx context.Context, req AnalyzeRequest, jobSource string) (string, bool, error) {
	// A capture that sends the content an object it sees already holds
	// under its source key costs no job, whatever the duplicates policy:
	// what it carries is applied to that object here.
	if existing, err := s.keyedRepeat(ctx, req, jobSource); err != nil {
		return "", false, fmt.Errorf("analyze: %w", err)
	} else if existing != nil {
		if err := s.applyRepeat(ctx, req, existing, req.submission(ctx), true); err != nil {
			return "", false, fmt.Errorf("analyze: %w", err)
		}
		return existing.ID, true, nil
	}

	// Duplicate detection (exact match only at analyze time; embeddings not yet computed).
	// A submission that carries a source key, a note or data is an update
	// of what is stored, never a duplicate to drop: the worker applies it.
	// A capture's link, sitting and element parts do not stop the drop:
	// they are applied to the stored object here, with no job.
	// An encrypted capture is no duplicate either: the exact match is
	// on the plain hash, which only a plaintext object holds, and the
	// request to encrypt is honored with an object of its own. (The
	// worker merges encrypted duplicates through their keyed hash.)
	if req.Force || req.updatesStored() || req.Encrypt || strings.TrimSpace(req.EncryptScope) != "" {
		return "", false, nil
	}
	existing, drop, err := s.analyzeDuplicate(ctx, req, jobSource)
	if err != nil || !drop {
		return "", false, err
	}
	// An element capture's parts are applied too: the dropped repeat
	// replaces the stored object's parts, as the worker's repeat would.
	if err := s.applyRepeat(ctx, req, existing, storageutil.Submission{SittingID: req.SittingID, Elements: req.Elements}, false); err != nil {
		return "", false, fmt.Errorf("analyze: %w", err)
	}
	return existing.ID, true, nil
}

func (s *Service) resolveAnalyzePipeline(ctx context.Context, req AnalyzeRequest, jobSource string) (string, error) {
	pipelineName := req.Pipeline
	if pipelineName == "" {
		pipelineName = s.detectAnalyzePipeline(ctx, req, jobSource)
	}
	if !s.pipelineExists(ctx, pipelineName) {
		return "", s.pipelineNotFoundError("analyze", req.Type, pipelineName)
	}
	if s.pipelineArchived(ctx, pipelineName) {
		return "", fmt.Errorf("analyze: %w: pipeline=%q", ErrPipelineArchived, pipelineName)
	}
	if req.SuppliedContent && s.pipelineFetches(ctx, pipelineName) {
		return "", fmt.Errorf("analyze: %w: pipeline=%q", ErrPipelineContentConflict, pipelineName)
	}
	return pipelineName, nil
}

// detectAnalyzePipeline routes a request that named no pipeline. Supplied
// content routes by the content alone, the source never consulted; should
// a configured content rule still pick a pipeline that fetches, the
// built-in text pipeline for its length is used instead.
func (s *Service) detectAnalyzePipeline(ctx context.Context, req AnalyzeRequest, jobSource string) string {
	if !req.SuppliedContent {
		return s.detectPipeline(jobSource, req.Type, req.Content)
	}
	name := s.Pipes.Detect(pipeline.DetectInput{ContentType: taxonomy.TypeText, Content: req.Content})
	if s.pipelineFetches(ctx, name) {
		if len(req.Content) < 500 {
			return pipeline.TextShort
		}
		return pipeline.TextLong
	}
	return name
}

func (s *Service) resolveAnalyzeEncryption(req AnalyzeRequest) (bool, string, error) {
	scope := strings.TrimSpace(req.EncryptScope)
	want := req.Encrypt || scope != ""
	if want && s.keyProvider == nil {
		return false, "", fmt.Errorf("analyze: per-capture encryption requested but %w", keys.ErrUnavailable)
	}
	return want, scope, nil
}

// analyzeRaw persists req's content as a raw object, bypassing the
// pipeline, and returns the object ID.
func (s *Service) analyzeRaw(ctx context.Context, req AnalyzeRequest, detectedType, jobSource string, now time.Time) (string, error) {
	obj := &storage.KnowledgeObject{
		ID:         uuid.New().String(),
		Type:       detectedType,
		RawContent: req.Content,
		Source:     jobSource,
		SourceKey:  req.SourceKey,
		Status:     "raw",
		CreatedAt:  now,
		UpdatedAt:  now,
		Mentions:   mentions.ParseSlice(req.Mentions),
		// caller-asserted hints become Tag{Source:"user"} on the
		// raw path too, so capture-with-hints partitioning works without
		// the pipeline running.
		Tags: userHintsToTags(req.Hints),
		// caller-asserted profile and note flow directly onto
		// the KnowledgeObject so partitioning + audit-note capture
		// work even on the raw path (no pipeline to plumb through).
		ProfileID:   req.Profile,
		InboxNote:   req.Note,
		Stance:      storage.StancePtr(storage.Stance(req.Stance)), // validated by AnalyzeSubmission
		ExpiresAt:   utcTimePtr(req.ExpiresAt),
		ExpiryScope: strings.TrimSpace(req.ExpiryScope),
	}
	if len(req.Data) > 0 {
		obj.Metadata = map[string]any{storageutil.MetadataDataKey: req.Data}
	}
	storageutil.ApplyAmbient(obj, req.ambientContext())
	// A raw submission under a stored source key updates that object.
	if req.SourceKey != "" {
		stored, err := s.Store(ctx).Objects().GetBySourceKey(ctx, req.SourceKey, req.Profile)
		if err != nil {
			return "", fmt.Errorf("analyze raw: source key lookup: %w", err)
		}
		if stored != nil {
			return s.updateRawBySourceKey(ctx, stored, req)
		}
	}
	encryptScope := strings.TrimSpace(req.EncryptScope)
	seal := req.Encrypt || encryptScope != ""
	if !seal {
		// A hash an object hidden from the caller holds is not taken: the
		// unique index would refuse the capture and tell the caller of
		// it. The capture takes the next hash of the held chain, as the
		// worker's does (heldHashChain); a repeat of content the caller's
		// own object holds is refused as before.
		hash, _, err := s.heldHashChain(ctx, storageutil.ContentHash(req.Content, jobSource), req.Profile)
		if err != nil {
			return "", fmt.Errorf("analyze raw: %w", err)
		}
		obj.ContentHash = hash
	}
	if seal {
		// Everything the capture hashes is keyed, as on the worker path:
		// the content hash, and the blob key of the content it
		// externalizes, binary bytes included (ExternalizeBinary takes the
		// keyed hash from ctx; metadata.blob_key and the ref name it).
		// Without the key the request fails; it never falls back to a
		// plain hash of the plaintext.
		key, err := s.sealHashKey(ctx)
		if err != nil {
			return "", fmt.Errorf("analyze raw: encrypt capture: %w", err)
		}
		ctx = storageutil.WithSealHashKey(ctx, key)
		// A keyed hash another object of the profile holds is not taken:
		// the unique index would refuse the capture. An encrypted twin the
		// caller sees is recorded; past one it cannot see the capture
		// takes the next hash of the held chain, naming nothing
		// (assignCaptureHash).
		if err := s.assignCaptureHash(ctx, obj, storageutil.KeyedContentHash(key, req.Content, jobSource)); err != nil {
			return "", fmt.Errorf("analyze raw: %w", err)
		}
	}
	// Binary content cannot live in the row (a TEXT column): it goes to
	// the blob store whatever its size, the row keeps the ref.
	if _, err := pipesteps.ExternalizeBinary(ctx, s.Store(ctx).Blobs(), obj); err != nil {
		return "", fmt.Errorf("analyze raw: %w", err)
	}
	if seal {
		if err := EncryptObject(ctx, s.keyProvider, obj, encryptScope, s.encryptLocator); err != nil {
			return "", fmt.Errorf("analyze raw: %w", err)
		}
	}
	// An encrypted capture's page keeps no plain set note: it is sealed
	// before the capture is stored, or the capture fails.
	if err := s.SealPageNotesFor(ctx, []storage.KnowledgeObject{*obj}); err != nil {
		return "", fmt.Errorf("analyze raw: %w", err)
	}
	cctx, rawEv := s.announce(ctx, events.TopicObjectRawStored, "service.analyze", obj.ID, obj)
	if err := s.Store(cctx).Objects().Create(cctx, obj); err != nil {
		return "", fmt.Errorf("analyze raw: store: %w", err)
	}
	// Again once stored: a note a concurrent writer stored plain in
	// between is sealed too. The object is stored, so everything that
	// follows the store runs whatever this meets, and the capture is
	// answered stored (as a federation push is). A note left plain is
	// sealed by the owner's next read or set of it: the page has an
	// encrypted capture now. The log names no page.
	s.lateSealPageNotes(ctx, "analyze raw", obj)
	if err := blob.Ensure(ctx, s.Store(cctx).Blobs(), obj); err != nil {
		return "", fmt.Errorf("analyze raw: store: %w", err)
	}
	// caller-asserted mentions become thin entity rows + mention
	// edges even on the raw path so partitioning by @client/@project
	// works without the pipeline running.
	if err := s.writeUserMentionEdges(ctx, obj); err != nil {
		return "", fmt.Errorf("analyze raw: user mentions: %w", err)
	}
	s.publish(ctx, rawEv)
	return obj.ID, nil
}

// lateSealPageNotes seals the set note of a stored encrypted capture's
// page once more, after the store. A failure does not fail the capture:
// it is logged with the object and the key error's code, never the page
// or the error text, and the note is left for the owner's next read or
// set to seal.
func (s *Service) lateSealPageNotes(ctx context.Context, op string, obj *storage.KnowledgeObject) {
	if err := s.SealPageNotesFor(ctx, []storage.KnowledgeObject{*obj}); err != nil {
		code := keys.Code(err)
		slog.Warn(op+": the capture is stored; a set note on its page is left for the owner's next read to seal", "object_id", obj.ID, "code", code)
		slog.Debug(op+": late seal", "object_id", obj.ID, "err", err)
	}
}

// updateRawBySourceKey applies a raw submission to the object its source
// key names. Content that differs from the stored content replaces the
// body without analysis (ReplaceBody, Raw). Otherwise the note, data,
// hints and mentions are applied, as the worker applies them to a
// pipeline submission.
func (s *Service) updateRawBySourceKey(ctx context.Context, stored *storage.KnowledgeObject, req AnalyzeRequest) (string, error) {
	sub := storageutil.Submission{
		Note:     req.Note,
		Data:     req.Data,
		Hints:    userHintsToTags(req.Hints),
		Mentions: mentions.ParseSlice(req.Mentions),
		Stance:   storage.StancePtr(storage.Stance(req.Stance)),
		By:       actingPrincipal(ctx),
	}
	_, err := s.ReplaceBody(ctx, stored.ID, storageutil.BodyReplacement{
		Content:     req.Content,
		Raw:         true,
		Encrypt:     req.Encrypt || strings.TrimSpace(req.EncryptScope) != "",
		Submission:  sub,
		Ambient:     req.ambientContext(),
		ExpiresAt:   req.ExpiresAt,
		ExpiryScope: req.ExpiryScope,
	})
	if err != nil {
		return "", fmt.Errorf("analyze raw: %w", err)
	}
	// Replaced, or kept with the submission applied: the same answer.
	return stored.ID, nil
}

// analyzeDuplicate runs Analyze's exact-match duplicate check. drop
// reports that the duplicates policy drops the submission, whose answer
// is then existing, the stored object; otherwise Analyze goes on and
// enqueues it.
func (s *Service) analyzeDuplicate(ctx context.Context, req AnalyzeRequest, jobSource string) (existing *storage.KnowledgeObject, drop bool, err error) {
	hashForDedup := req.KnownHash
	if hashForDedup == "" && s.Cfg.Duplicates.CheckExact {
		hashForDedup = storageutil.ContentHash(req.Content, jobSource)
	}
	dup, err := s.checkDuplicates(ctx, hashForDedup, req.SourceKey, req.Profile, storage.VectorQuery{}, s.Cfg.Duplicates)
	if err != nil {
		return nil, false, fmt.Errorf("analyze: duplicate check: %w", err)
	}
	if dup != nil {
		s.logDedupDecision(ctx, dup, s.Cfg.Duplicates.Policy)
		switch s.Cfg.Duplicates.Policy {
		case "drop":
			return dup.Existing, true, nil
		case "warn":
			fmt.Fprintf(os.Stderr, "warning: duplicate detected (%s): existing object %s\n",
				dup.Kind, dup.Existing.ID)
		case "keep":
			// Fall through silently.
		}
	}
	return nil, false, nil
}

// userHintsToTags converts caller-asserted hint strings to the
// Tag form KnowledgeObject.Tags expects, with Source:"user" so the
// auto-tagger merge step can identify and preserve them. Each string
// resolves by the tag rule (taglabel.Split; the request was checked by
// validateHints): one element may hold several tags, and blank ones store
// nothing.
func userHintsToTags(hints []string) []storage.Tag {
	labels := taglabel.Split(hints)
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

// writeUserMentionEdges persists thin entity rows and the object → entity
// mentions edges for the caller-asserted mentions on obj. Mirrors the
// entity_resolver pipeline step but runs at analyze-time so even Raw-mode
// captures land partitioning data. Idempotent: thin upsert on entities,
// and the store keeps a mentions edge already there for the pair. The
// edges name each entity by storage.MentionTarget, as every mention-edge
// writer does. The raw path runs no pipeline, so obj.Graph holds no
// entity_mention node and each edge's provenance is the mentions field
// alone.
func (s *Service) writeUserMentionEdges(ctx context.Context, obj *storage.KnowledgeObject) error {
	if obj == nil || len(obj.Mentions) == 0 || obj.ID == "" {
		return nil
	}
	now := time.Now().UTC()
	edges := storage.MentionEdges(obj, obj.Mentions, false, now)
	if _, err := storage.WriteMentionEdges(ctx, s.Store(ctx).Entities(), s.Store(ctx).Edges(), obj.Mentions, edges, now); err != nil {
		return fmt.Errorf("user mentions: %w", err)
	}
	return nil
}

// PersistMentionEdges persists thin entity rows and the missing mention
// edges for obj's mentions, each edge with the provenance obj.Graph holds
// for its mention: for a step that adds mentions to a stored object.
func (s *Service) PersistMentionEdges(ctx context.Context, obj *storage.KnowledgeObject) error {
	return s.writeUserMentionEdges(ctx, obj)
}

// GetObject retrieves a knowledge object by ID.
// Externalized content comes back whole (see resolveContent).
func (s *Service) GetObject(ctx context.Context, id string) (*storage.KnowledgeObject, error) {
	// A restricted viewer's content is read, and masked, inside the
	// scoped read: nothing below may add stored content to what it
	// returns. resolveContent is for the owner, whose read is unrendered.
	obj, err := s.Store(ctx).Objects().Get(sharing.WithWholeContent(ctx), id)
	if err != nil {
		return nil, err
	}
	if err := s.resolveContent(ctx, obj); err != nil {
		return nil, err
	}
	if obj.Encrypted {
		if err := s.DecryptObject(ctx, obj); err != nil {
			return nil, err
		}
	}
	// Owner-private: a restricted viewer's store refuses it, and the
	// viewer's read has none.
	obj.StanceHistory, err = s.Store(ctx).Objects().StanceHistory(ctx, id)
	if errors.Is(err, storage.ErrRestrictedViewer) {
		obj.StanceHistory, err = nil, nil
	}
	if err != nil {
		return nil, err
	}
	return obj, nil
}

// ListObjects lists knowledge objects matching the filter. Externalized
// content comes back as a preview (see previewContent).
func (s *Service) ListObjects(ctx context.Context, filter storage.ObjectFilter) ([]*storage.KnowledgeObject, int, error) {
	objs, total, err := s.Store(ctx).Objects().List(ctx, filter)
	if filter.SortsByStance() && errors.Is(err, storage.ErrRestrictedViewer) {
		return nil, 0, fmt.Errorf("%w: the stance is owner-private; only the owner sorts by it", ErrOwnerOnlySort)
	}
	if err != nil {
		return nil, 0, err
	}
	if err := s.previewContent(ctx, objs); err != nil {
		return nil, 0, err
	}
	return objs, total, nil
}

// FacetCounts returns metadata type counts for objects matching the filter.
// The result maps metadata type values to their occurrence count.
func (s *Service) FacetCounts(ctx context.Context, filter storage.ObjectFilter) (map[string]int, error) {
	// Fetch all matching objects (no limit for faceting).
	facetFilter := filter
	facetFilter.Limit = 0
	facetFilter.Offset = 0
	objects, _, err := s.Store(ctx).Objects().List(ctx, facetFilter)
	if err != nil {
		return nil, err
	}
	counts := make(map[string]int)
	for _, obj := range objects {
		if obj.Metadata == nil {
			counts["(none)"]++
			continue
		}
		t, _ := obj.Metadata["type"].(string)
		if t == "" {
			t = "(none)"
		}
		counts[t]++
	}
	return counts, nil
}

// ErrOwnerOnlySort is a list sorted by the stance asked for by a
// restricted viewer: the order would rank the rows it sees by the
// owner-private stance. Nothing is listed.
var ErrOwnerOnlySort = errors.New("owner-only sort")

// StanceFacets returns, for each stance, the number of objects matching
// filter that hold it, every stance named (0 when none holds it). The
// stance is owner-private: only the owner holds one (a restricted
// principal never writes it, federation never carries it), so the counts
// are of the caller's own objects, and a restricted viewer, whose store
// refuses the count, gets nil: no stance facet at all.
func (s *Service) StanceFacets(ctx context.Context, filter storage.ObjectFilter) (map[string]int, error) {
	counts, err := s.Store(ctx).Objects().StanceCounts(ctx, filter)
	if errors.Is(err, storage.ErrRestrictedViewer) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("stance facets: %w", err)
	}
	out := make(map[string]int, len(storage.Stances))
	for _, st := range storage.Stances {
		out[string(st)] = counts[st]
	}
	return out, nil
}

// TagCounts returns the tag labels starting with prefix (ignoring case;
// empty matches all) and the number of active objects carrying each,
// most objects first, at most limit of them. It reads through the
// viewer's store, so a restricted viewer counts only the objects it may
// see.
func (s *Service) TagCounts(ctx context.Context, prefix string, limit int) ([]storage.TagCount, error) {
	tags, err := s.Store(ctx).Objects().TagCounts(ctx, storage.TagQuery{Prefix: prefix, Limit: limit})
	if err != nil {
		return nil, err
	}
	if tags == nil {
		tags = []storage.TagCount{}
	}
	return tags, nil
}

// logOrphans logs each blob a write could not delete once nothing
// referred to it: its object is written, the blob is left behind.
func logOrphans(op, id string, orphans []blob.Orphan) {
	for _, o := range orphans {
		slog.Warn(op+": orphan blob left behind", "object", id, "blob", o.Key, "err", o.Err)
	}
}

// UpdateObject updates a knowledge object.
// Content above storage.blob.threshold is stored externalized, and a
// list preview is stored as the ref it was read from (see storable).
// The blob of content the update replaced is deleted unless another
// object refers to it (see blob.UpdateObject).
func (s *Service) UpdateObject(ctx context.Context, obj *storage.KnowledgeObject) error {
	row, err := s.storable(ctx, obj)
	if err != nil {
		return err
	}
	uctx, ev := s.announce(ctx, events.TopicObjectUpdated, "service.objects", obj.ID, events.ObjectUpdatedPayload{
		ObjectID: obj.ID,
		Type:     obj.Type,
	})
	orphans, err := blob.UpdateObject(uctx, s.Store(ctx), row)
	if err != nil {
		return err
	}
	logOrphans("update object", obj.ID, orphans)
	s.publish(ctx, ev)
	return nil
}

// UpdateObjectUnchanged is UpdateObject written only while the stored
// row's change_seq is still changeSeq: storage.ErrObjectChanged
// otherwise, and nothing is written.
func (s *Service) UpdateObjectUnchanged(ctx context.Context, obj *storage.KnowledgeObject, changeSeq int64) error {
	row, err := s.storable(ctx, obj)
	if err != nil {
		return err
	}
	uctx, ev := s.announce(ctx, events.TopicObjectUpdated, "service.objects", obj.ID, events.ObjectUpdatedPayload{
		ObjectID: obj.ID,
		Type:     obj.Type,
	})
	orphans, err := blob.UpdateObjectUnchanged(uctx, s.Store(ctx), row, changeSeq)
	if err != nil {
		return err
	}
	logOrphans("update object", obj.ID, orphans)
	s.publish(ctx, ev)
	return nil
}

// DeleteObject deletes a knowledge object, its edges and the blob its
// content is externalized to (see blob.DeleteObject). A blob that could
// not be deleted is logged as an orphan; the object is gone either way.
// The entity pages it fed drop it as a source (see DeleteObjectOrphans).
func (s *Service) DeleteObject(ctx context.Context, id string) error {
	orphans, err := s.DeleteObjectOrphans(ctx, id)
	logOrphans("delete object", id, orphans)
	return err
}

// DeleteObjectOrphans is DeleteObject returning the orphan blobs instead
// of logging them. Deleting an authority record is a change: only a
// context acting for the access authority deletes one, and any other
// caller is refused (refuseAuthorityRecordByID) before its holds are
// read, hold or no hold, with an authority bound or not. A hold on the
// object or on an entity page it fed refuses the delete before anything
// is deleted. Once the object is gone,
// a page that cannot be rewritten is logged and the other pages are still
// retracted: the delete itself has succeeded.
func (s *Service) DeleteObjectOrphans(ctx context.Context, id string) ([]blob.Orphan, error) {
	if err := s.refuseAuthorityRecordByID(ctx, id); err != nil {
		return nil, err
	}
	pages, err := s.pagesFedBy(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := checkClosureHolds(ctx, s.Store(ctx).Holds(), nil, pages); err != nil {
		return nil, err
	}
	dctx, ev := s.announce(ctx, events.TopicObjectDeleted, "service.objects", id, events.ObjectDeletedPayload{ObjectID: id})
	orphans, err := blob.DeleteObject(dctx, s.Store(ctx), id)
	if err != nil {
		return nil, err
	}
	s.publish(ctx, ev)
	s.retractFromPages(ctx, id, pages)
	return orphans, nil
}

// SearchObjects executes an RSQL query and returns matching objects.
// A focus profile is a lens and never narrows the query. The query runs
// as the caller's viewer: over its scoped store, with the cross-object
// operators compiled on both sides of their edges (ADR-080 §7).
func (s *Service) SearchObjects(ctx context.Context, query string, limit, offset int) ([]*storage.KnowledgeObject, int, error) {
	objs, total, err := s.Search.SearchAs(ctx, s.viewer(ctx), s.Store(ctx).Objects(), query, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	if err := s.previewContent(ctx, objs); err != nil {
		return nil, 0, err
	}
	return objs, total, nil
}

// GetJob retrieves a job by ID.
func (s *Service) GetJob(ctx context.Context, id string) (*storage.Job, error) {
	return s.Store(ctx).Jobs().Get(ctx, id)
}

// ListJobs lists jobs matching the filter.
func (s *Service) ListJobs(ctx context.Context, filter storage.JobFilter) ([]*storage.Job, int, error) {
	return s.Store(ctx).Jobs().List(ctx, filter)
}

// RetryJob retries a failed job, once admitted.
func (s *Service) RetryJob(ctx context.Context, id string) error {
	t, err := s.admitLookup(ctx, pathRetry)
	if err != nil {
		return err
	}
	_, err = s.rerunAdmitted(ctx, t, id, rerunRetry)
	return err
}

// GetEntity retrieves an entity by slug. A stored slug matches exactly
// first, dots and all; a miss falls back to slug read as a mention
// (@namespace.name, as the CLI shows entities, or a ctxt://entity/ URI),
// whose row key is the namespace/name slug, as EntityBacklinks reads it.
func (s *Service) GetEntity(ctx context.Context, slug string) (*storage.Entity, error) {
	e, err := s.Store(ctx).Entities().Get(ctx, slug)
	if err == nil || !errors.Is(err, storage.ErrNotFound) {
		return e, err
	}
	u, ok := mentions.Parse(slug)
	if !ok {
		return e, err
	}
	key := storage.MentionSlug(u)
	if key == "" || key == slug {
		return e, err
	}
	return s.Store(ctx).Entities().Get(ctx, key)
}

// ResolveEntity returns the entity whose slug, else one of whose
// aliases, equals mention exactly. A miss wraps storage.ErrNotFound.
func (s *Service) ResolveEntity(ctx context.Context, mention string) (*storage.Entity, error) {
	return s.Store(ctx).Entities().Resolve(ctx, mention)
}

// ListEntities lists entities matching the filter.
func (s *Service) ListEntities(ctx context.Context, filter storage.EntityFilter) ([]*storage.Entity, error) {
	return s.Store(ctx).Entities().List(ctx, filter)
}

// ListVisibleEntities lists the entities matching filter whose namespace
// visible accepts. The restriction runs in the store ahead of
// filter.Limit and filter.Offset, so a page is filled from the visible
// entities alone and walking the offsets visits each of them exactly
// once. visible is asked once per candidate namespace: filter.Namespaces
// when set, else every namespace the store holds. A nil visible lists
// exactly like ListEntities.
func (s *Service) ListVisibleEntities(ctx context.Context, filter storage.EntityFilter, visible func(namespace string) bool) ([]*storage.Entity, error) {
	if visible == nil {
		return s.ListEntities(ctx, filter)
	}
	es := s.Store(ctx).Entities()
	candidates := filter.Namespaces
	if len(candidates) == 0 {
		var err error
		if candidates, err = es.Namespaces(ctx); err != nil {
			return nil, fmt.Errorf("list entities: %w", err)
		}
	}
	allowed := make([]string, 0, len(candidates))
	for _, ns := range candidates {
		if visible(ns) {
			allowed = append(allowed, ns)
		}
	}
	if len(allowed) == 0 {
		// An empty EntityFilter.Namespaces means no restriction, so
		// nothing visible must not reach the store.
		return nil, nil
	}
	filter.Namespaces = allowed
	return es.List(ctx, filter)
}

// RelatedObjects returns objects related to objectID by traversing shared
// mention-target edges up to depth hops (capped at 3). Results are limited to
// limit items (0 = default of 10). The seed object is never included.
func (s *Service) RelatedObjects(ctx context.Context, objectID string, depth, limit int) ([]*storage.KnowledgeObject, error) {
	if limit <= 0 {
		limit = 10
	}
	ids, err := s.Store(ctx).Edges().RelatedObjectIDs(ctx, objectID, depth, limit)
	if err != nil {
		return nil, fmt.Errorf("related objects: %w", err)
	}

	objs := make([]*storage.KnowledgeObject, 0, len(ids))
	for _, id := range ids {
		obj, err := s.Store(ctx).Objects().Get(ctx, id)
		if err != nil {
			continue // skip missing/deleted objects
		}
		objs = append(objs, obj)
	}
	if err := s.previewContent(ctx, objs); err != nil {
		return nil, err
	}
	return objs, nil
}

// EntityBacklinks returns objects that mention the given entity.
// slug may be in @namespace.id mention format or ctxt:// URI format.
func (s *Service) EntityBacklinks(ctx context.Context, slug string) ([]*storage.KnowledgeObject, error) {
	// Normalize slug to the edge storage format (ctxt:// URI string).
	if u, ok := mentions.Parse(slug); ok {
		slug = u.String()
	}
	edges, err := s.Store(ctx).Edges().ListTo(ctx, "entity", slug)
	if err != nil {
		return nil, err
	}

	var objs []*storage.KnowledgeObject
	for _, edge := range edges {
		if edge.FromType == nodeObject {
			obj, err := s.Store(ctx).Objects().Get(ctx, edge.FromID)
			if err != nil {
				continue
			}
			objs = append(objs, obj)
		}
	}
	if err := s.previewContent(ctx, objs); err != nil {
		return nil, err
	}
	return objs, nil
}

// CreatePipeline persists a new pipeline through domain.Service so
// the kit pre_validated / pre_persisted veto seams fire before the
// repo write. Validation (Name non-empty) runs in the pipelineValidator
// slot between the two pre-events. Steps may be empty — per-step
// validation lives in pipeline.ValidateComposability at execution time,
// not in the domain.Service path.
func (s *Service) CreatePipeline(ctx context.Context, req CreatePipelineRequest) (string, error) {
	now := time.Now().Truncate(time.Second)

	steps, err := s.parsePipelineSteps(req.Steps)
	if err != nil {
		return "", fmt.Errorf("parse steps: %w", err)
	}

	// Policy rules see the installed steps a pipeline names, to gate them
	// beyond the scope check.
	if installed := s.installedSteps(steps); len(installed) > 0 {
		ctx = withPolicyAttr(ctx, "installed_steps", installed)
	}

	pipeline := &storage.Pipeline{
		ID:          uuid.New().String(),
		Name:        req.Name,
		Description: req.Description,
		Steps:       steps,
		IsBuiltIn:   false,
		Archived:    false,
		Sandbox:     req.Sandbox,
		CreatedAt:   now,
		UpdatedAt:   now,
	}

	if s.pipelineSvc != nil {
		// Validation runs inside the domain service, after the policy veto.
		if err := s.pipelineSvc.Create(ctx, pipeline); err != nil {
			return "", fmt.Errorf("create pipeline: %w", err)
		}
	} else {
		if err := s.validatePipelineCreate(ctx, pipeline); err != nil {
			return "", fmt.Errorf("create pipeline: %w", err)
		}
		if err := s.Store(ctx).Pipelines().Create(ctx, pipeline); err != nil {
			return "", fmt.Errorf("create pipeline: %w", err)
		}
	}

	return pipeline.ID, nil
}

func (s *Service) GetPipeline(ctx context.Context, name string) (*storage.Pipeline, error) {
	return s.Store(ctx).Pipelines().Get(ctx, name)
}

func (s *Service) ListPipelines(ctx context.Context, filter storage.PipelineFilter) ([]*storage.Pipeline, int, error) {
	return s.Store(ctx).Pipelines().List(ctx, filter)
}

// DeletePipeline removes a custom pipeline. Built-in protection runs
// inline before the service call so the protection error shape stays
// stable for the HTTP layer's "PROTECTED" substring match. The
// pre-existence Get keeps NotFound errors surfacing the same way the
// legacy path did (storage Delete is a no-op when the row is missing).
func (s *Service) DeletePipeline(ctx context.Context, name string) error {
	if pipeline.IsBuiltin(s.Pipes, name) {
		return fmt.Errorf("PROTECTED: cannot delete built-in pipeline")
	}

	if _, err := s.Store(ctx).Pipelines().Get(ctx, name); err != nil {
		return err
	}

	if s.pipelineSvc != nil {
		return s.pipelineSvc.Delete(ctx, name)
	}
	return s.Store(ctx).Pipelines().Delete(ctx, name)
}

// ArchivePipeline flips the Archived flag and persists via domain.Service.Update
// so pre-events fire on the post-flip entity. The pre-flip status check
// (already-archived) stays inline since the validator runs after the
// flip and can't infer prior state.
func (s *Service) ArchivePipeline(ctx context.Context, name string) error {
	if s.pipelineSvc == nil {
		return s.Store(ctx).Pipelines().Archive(ctx, name)
	}
	p, err := s.Store(ctx).Pipelines().Get(ctx, name)
	if err != nil {
		return err
	}
	if p == nil {
		return fmt.Errorf("pipeline %q not found", name)
	}
	if p.Archived {
		return nil
	}
	p.Archived = true
	p.UpdatedAt = time.Now().Truncate(time.Second)
	opCtx := withPolicyAction(domain.WithSubOp(ctx, "archive"), "archive")
	if err := s.pipelineSvc.Update(opCtx, p); err != nil {
		return fmt.Errorf("archive pipeline: %w", err)
	}
	return nil
}

// UnarchivePipeline is the inverse of ArchivePipeline: same lifecycle
// (load → flip Archived → domain.Service.Update) so pre-events fire
// symmetrically.
func (s *Service) UnarchivePipeline(ctx context.Context, name string) error {
	if s.pipelineSvc == nil {
		return s.Store(ctx).Pipelines().Unarchive(ctx, name)
	}
	p, err := s.Store(ctx).Pipelines().Get(ctx, name)
	if err != nil {
		return err
	}
	if p == nil {
		return fmt.Errorf("pipeline %q not found", name)
	}
	if !p.Archived {
		return nil
	}
	p.Archived = false
	p.UpdatedAt = time.Now().Truncate(time.Second)
	opCtx := withPolicyAction(domain.WithSubOp(ctx, "unarchive"), "unarchive")
	if err := s.pipelineSvc.Update(opCtx, p); err != nil {
		return fmt.Errorf("unarchive pipeline: %w", err)
	}
	return nil
}

// idempotencyKeyOf is the key a submission dedupes and is stored under:
// key itself, or "" for a restricted caller whose principal is unresolved.
// Such callers share one recorded principal, so a key of theirs would
// match one another's jobs; they get no replay dedupe instead.
func idempotencyKeyOf(ctx context.Context, key string) string {
	if principal, _ := submittingPrincipal(ctx); principal == storage.JobPrincipalUnresolved {
		return ""
	}
	return key
}

// dedupeOnIdempotencyKey resolves a client-generated idempotency key to the
// job the caller's own principal submitted with it, re-running it when it
// failed (rerunFailed). hit reports whether a job was found; the empty key
// never matches (keyless submissions keep minting fresh jobs). With
// noReplay (a client's automatic resend) a failed job is not re-run:
// failedKept reports it, and the job is answered as it is.
//
// Jobs are owner-only (ADR-080 §6), so the scoped store refuses a
// restricted caller's job reads. The lookup reads the unscoped store
// instead, bounded to the submitting principal the job records: a caller
// only ever resolves to a job it submitted, and another principal's use of
// the same key is neither matched nor revealed (keys are unique per
// principal, not across them).
func (s *Service) dedupeOnIdempotencyKey(ctx context.Context, t admitTicket, key string, noReplay bool) (jobID string, hit, failedKept bool, err error) {
	if key == "" {
		return "", false, false, nil
	}
	principal, _ := submittingPrincipal(ctx)
	existing, err := s.store.Jobs().GetByIdempotencyKey(ctx, principal, key)
	if err != nil {
		return "", false, false, fmt.Errorf("idempotency lookup: %w", err)
	}
	if existing == nil {
		return "", false, false, nil
	}
	if existing.Status == storage.JobFailed {
		if noReplay {
			return existing.ID, true, true, nil
		}
		if err := s.rerunFailed(ctx, t, existing.ID); err != nil {
			return "", false, false, err
		}
	}
	return existing.ID, true, false, nil
}

// rerunFailed re-runs the failed job a replayed key resolved to (ADR-092
// rule 27: a capture never runs twice to completion; a replay of a failed
// job re-runs it). The store moves it failed -> pending in one
// conditional update, so of concurrent replays only one re-enqueues it
// and announces the enqueue; the others, like a replay of a pending,
// running or completed job, answer the job as it is. A re-run that fails
// again may be replayed again. Same unscoped store as the lookup: the job
// is the caller's own. The re-run is admitted as new work under the
// submission's ticket; refused, the job stays failed. While a provider
// the job needs is unavailable the replay is refused first
// (*admission.ProviderUnavailableError): re-running it now would only
// fail again.
func (s *Service) rerunFailed(ctx context.Context, t admitTicket, id string) error {
	if err := s.providersReadyFor(ctx, id); err != nil {
		return err
	}
	moved, err := s.rerunAdmitted(ctx, t, id, rerunReplay)
	if err != nil {
		if admission.Refused(err) {
			return err
		}
		return fmt.Errorf("idempotency replay: %w", err)
	}
	if !moved {
		return nil
	}
	if job, err := s.store.Jobs().Get(ctx, id); err == nil && job != nil {
		slog.Info("idempotency replay re-runs failed job", "job", id, "replay_count", job.ReplayCount)
		_ = s.Bus.Publish(ctx, kitbus.NewEvent(events.TopicJobEnqueued, "service.replay", job))
	}
	return nil
}

// Enqueue is EnqueueSubmission's job ID.
func (s *Service) Enqueue(ctx context.Context, req AnalyzeRequest) (string, error) {
	res, err := s.EnqueueSubmission(ctx, req)
	return res.JobID, err
}

// EnqueueSubmission enqueues req as a pipeline job: POST
// /pipelines/enqueue, dpkms pipeline enqueue and the ctxt import
// commands. It is admitted at its entry; an identical request in the
// dedup window (kind enqueue) answers with that request's job.
func (s *Service) EnqueueSubmission(ctx context.Context, req AnalyzeRequest) (AnalyzeResult, error) {
	t, err := s.admitLookup(ctx, pathEnqueue)
	if err != nil {
		return AnalyzeResult{}, fmt.Errorf("enqueue: %w", err)
	}
	if key, ok := dedupKeyAnalyze(dedupKindEnqueue, req); ok {
		req.dedupKey = key
	}
	llmTimeout, err := s.validateSubmission(req)
	if err != nil {
		return AnalyzeResult{}, fmt.Errorf("enqueue: %w", err)
	}
	req, err = decodeContent(req)
	if err != nil {
		return AnalyzeResult{}, fmt.Errorf("enqueue: %w", err)
	}
	if err := refuseSubmissionLabel(ctx, req); err != nil {
		return AnalyzeResult{}, fmt.Errorf("enqueue: %w", err)
	}
	if err := refuseRestrictedStance(ctx, req.Stance != ""); err != nil {
		return AnalyzeResult{}, fmt.Errorf("enqueue: %w", err)
	}
	now := s.admit().clock().Truncate(time.Second)
	req.IdempotencyKey = idempotencyKeyOf(ctx, req.IdempotencyKey)

	// Same replay contract as Analyze: a key already enqueued wins.
	if jobID, hit, kept, err := s.dedupeOnIdempotencyKey(ctx, t, req.IdempotencyKey, req.NoReplay); err != nil {
		return AnalyzeResult{}, fmt.Errorf("enqueue: %w", err)
	} else if hit {
		return keyHit(jobID, kept), nil
	}

	// Import jobs carry no resubmit key: a request that differs from an
	// earlier one only in note or hints is a new job here.
	dd, err := s.contentDedup(ctx, req.dedupKey, "", now)
	if err != nil {
		return AnalyzeResult{}, fmt.Errorf("enqueue: %w", err)
	}
	defer dd.release()
	if dd.hit != nil {
		return *dd.hit, nil
	}

	pipelineName := req.Pipeline
	if pipelineName == "" {
		pipelineName = s.detectPipeline(req.Source, req.Type, req.Content)
	}

	// Same existence check as Analyze. See note above.
	if !s.pipelineExists(ctx, pipelineName) {
		return AnalyzeResult{}, s.pipelineNotFoundError("enqueue", req.Type, pipelineName)
	}
	if s.pipelineArchived(ctx, pipelineName) {
		return AnalyzeResult{}, fmt.Errorf("enqueue: %w: pipeline=%q", ErrPipelineArchived, pipelineName)
	}

	payload, encoding := jobs.Payload(req.Content)
	principal, identity := submittingPrincipal(ctx)
	job := &storage.Job{
		ID:              uuid.New().String(),
		Type:            "ingest:" + req.Type,
		Status:          storage.JobPending,
		Payload:         payload,
		PayloadEncoding: encoding,
		Pipeline:        pipelineName,
		Source:          req.Source,
		MaxRetries:      3,
		CreatedAt:       now,
		UpdatedAt:       now,
		IdempotencyKey:  req.IdempotencyKey,
		// The same caller-supplied fields Analyze forwards.
		UserMentions:   req.Mentions,
		UserHints:      req.Hints,
		UserProfile:    req.Profile,
		UserNote:       req.Note,
		UserStance:     storage.Stance(req.Stance),
		UserData:       req.Data,
		UserSourceKey:  req.SourceKey,
		UserAmbient:    req.ambientContext(),
		UserPrincipal:  principal,
		UserIdentity:   identity,
		UserLLMTimeout: storage.CallTimeout(llmTimeout),
		DedupKey:       dd.stored,
	}

	if err := s.enqueueAdmitted(ctx, t, job); err != nil {
		if admission.Refused(err) {
			return AnalyzeResult{}, fmt.Errorf("enqueue: %w", err)
		}
		// Lost the insert race against a concurrent replay; the surviving
		// job carrying this key is the answer.
		if jobID, hit, kept, lerr := s.dedupeOnIdempotencyKey(ctx, t, req.IdempotencyKey, req.NoReplay); lerr == nil && hit {
			return keyHit(jobID, kept), nil
		}
		return AnalyzeResult{}, err
	}
	_ = s.Bus.Publish(ctx, kitbus.NewEvent(events.TopicJobEnqueued, "service.analyze", job))
	return AnalyzeResult{JobID: job.ID}, nil
}

func (s *Service) ListSteps(ctx context.Context, source string) ([]*storage.RegisteredStep, int, error) {
	return s.Store(ctx).Steps().List(ctx, source)
}

func (s *Service) GetStep(ctx context.Context, name string) (*storage.RegisteredStep, error) {
	return s.Store(ctx).Steps().Get(ctx, name)
}

// StepInstallRequest is one step install: from a registry configured
// under registries (FromRegistry, its URL) or from a packaged local
// directory (Archive, as steps.PackDir builds it). Exactly one is set.
type StepInstallRequest struct {
	Name         string `json:"name"`
	FromRegistry string `json:"from_registry,omitempty"`
	Archive      []byte `json:"archive,omitempty"`
}

// ErrStepInUse is an uninstall of a step pipelines.overrides still inserts.
var ErrStepInUse = errors.New("step in use")

// InstallStep installs a step into steps.path and records it. A registry
// install is gated by the registry's trust_level and the archive digest
// its manifest declares (steps.Installer.InstallFromRegistry).
func (s *Service) InstallStep(ctx context.Context, req StepInstallRequest) (*storage.RegisteredStep, error) {
	switch {
	case req.FromRegistry != "" && len(req.Archive) > 0:
		return nil, fmt.Errorf("%w: give from_registry or archive, not both", steps.ErrInvalidStep)
	case req.FromRegistry != "":
		return s.Installer.InstallFromRegistry(ctx, req.Name, s.registryByURL(req.FromRegistry))
	case len(req.Archive) > 0:
		return s.Installer.InstallArchive(ctx, req.Name, req.Archive, "local", "")
	default:
		return nil, fmt.Errorf("%w: from_registry or archive is required", steps.ErrInvalidStep)
	}
}

// UninstallStep removes an installed step's files and record. A step
// that pipelines.overrides still inserts is refused: remove it from the
// config first, or the next dpkms serve start fails on it.
func (s *Service) UninstallStep(ctx context.Context, name string) error {
	var users []string
	for pipe, o := range s.Cfg.Pipelines.Overrides {
		for i, ins := range o.InsertSteps {
			if ins.Step == name {
				users = append(users, fmt.Sprintf("pipelines.overrides.%s.insert_steps[%d]", pipe, i))
			}
		}
	}
	if len(users) > 0 {
		sort.Strings(users)
		return fmt.Errorf("%w: %q is inserted by %s; remove it from dpkms.yaml first", ErrStepInUse, name, strings.Join(users, ", "))
	}
	return s.Installer.Uninstall(ctx, name)
}

// FetchRegistry fetches the registry manifest at url and caches it.
func (s *Service) FetchRegistry(ctx context.Context, url string) error {
	_, err := s.Discovery.FetchRegistryManifest(ctx, url)
	return err
}

// UpdateRegistry is a manual sync: it re-fetches the manifest at url,
// with the registry's stored token, and replaces the cached copy, so its
// Last Fetched time and ETag advance. Update reminders come from the
// background check (CheckRegistryUpdates), not from here.
func (s *Service) UpdateRegistry(ctx context.Context, url string) error {
	return s.FetchRegistry(ctx, url)
}

// RegistrySyncResult reports what SyncRegistry pulled.
type RegistrySyncResult struct {
	// EntitySync mirrors the fetched manifest's capabilities.entity_sync:
	// whether the registry advertises an entity index.
	EntitySync bool
	// RegistryEntityCounts is what became of the index's entities; all
	// zero when EntitySync is false.
	RegistryEntityCounts
}

// RegistryEntityCounts is what an entity index sync did with the
// entities a registry served.
type RegistryEntityCounts struct {
	// TrustLevel is the registry's effective trust_level: untrusted
	// when the config leaves it unset.
	TrustLevel config.RegistryTrustLevel `json:"trust_level"`
	// Upserted entities were written to the local entity store.
	Upserted int `json:"upserted"`
	// PendingApproval entities came from an untrusted registry and were
	// not written: they wait in the approval queue (ListPendingEntities).
	PendingApproval int `json:"pending_approval"`
	// Blocked entities came from a sandboxed registry, which never
	// writes to the local graph.
	Blocked int `json:"blocked"`
}

// SyncRegistry is `ctxt registry sync`: it re-fetches and caches the
// manifest at url, then, when that manifest advertises
// capabilities.entity_sync, syncs the registry's entity index
// (SyncRegistryEntities). A registry that serves steps only has no
// /entities/index, so it is never asked for one.
func (s *Service) SyncRegistry(ctx context.Context, url string) (RegistrySyncResult, error) {
	manifest, err := s.Discovery.FetchRegistryManifest(ctx, url)
	if err != nil {
		return RegistrySyncResult{}, err
	}
	if !manifest.Capabilities.EntitySync {
		return RegistrySyncResult{}, nil
	}
	counts, err := s.SyncRegistryEntities(ctx, url)
	if err != nil {
		return RegistrySyncResult{EntitySync: true}, err
	}
	return RegistrySyncResult{EntitySync: true, RegistryEntityCounts: counts}, nil
}

func (s *Service) ListRegistries(ctx context.Context) ([]*storage.RegistryCache, int, error) {
	return s.Store(ctx).Registries().List(ctx)
}

func (s *Service) RemoveRegistry(ctx context.Context, url string) error {
	return s.Store(ctx).Registries().Delete(ctx, url)
}

// RegistryDiffEntry describes a single would-be change from a registry sync.
type RegistryDiffEntry struct {
	Action   string // "add", "update", "remove"
	Kind     string // "entity", "taxonomy", "alias", "step"
	Name     string
	OldValue string // version or empty
	NewValue string // version or empty
}

// DiffRegistrySync fetches the remote manifest for url and diffs it against
// the locally cached manifest. Writes nothing to storage. Returns the list of
// would-be changes and a human-readable summary header.
func (s *Service) DiffRegistrySync(ctx context.Context, url string) ([]RegistryDiffEntry, error) {
	// Fetch remote without caching.
	remote, err := s.Discovery.FetchRemoteManifest(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("fetch remote manifest: %w", err)
	}

	// Load local cached manifest (may not exist yet).
	var localSteps map[string]string // name → version
	cache, err := s.Store(ctx).Registries().GetCachedManifest(ctx, url)
	if err == nil && cache != nil && cache.Manifest != nil {
		localSteps = make(map[string]string, len(cache.Manifest.Steps))
		for _, step := range cache.Manifest.Steps {
			localSteps[step.Name] = step.Version
		}
	} else {
		localSteps = make(map[string]string)
	}

	// Build remote steps index.
	remoteSteps := make(map[string]string, len(remote.Steps))
	for _, step := range remote.Steps {
		remoteSteps[step.Name] = step.Version
	}

	var diffs []RegistryDiffEntry

	// Additions and updates.
	for _, step := range remote.Steps {
		if localVer, exists := localSteps[step.Name]; !exists {
			diffs = append(diffs, RegistryDiffEntry{
				Action:   "add",
				Kind:     classifyStepKind(step.Name),
				Name:     step.Name,
				NewValue: step.Version,
			})
		} else if localVer != step.Version {
			diffs = append(diffs, RegistryDiffEntry{
				Action:   "update",
				Kind:     classifyStepKind(step.Name),
				Name:     step.Name,
				OldValue: localVer,
				NewValue: step.Version,
			})
		}
	}

	// Removals.
	for name, ver := range localSteps {
		if _, exists := remoteSteps[name]; !exists {
			diffs = append(diffs, RegistryDiffEntry{
				Action:   "remove",
				Kind:     classifyStepKind(name),
				Name:     name,
				OldValue: ver,
			})
		}
	}

	// Stable sort: action → kind → name.
	sort.Slice(diffs, func(i, j int) bool {
		if diffs[i].Action != diffs[j].Action {
			return diffs[i].Action < diffs[j].Action
		}
		if diffs[i].Kind != diffs[j].Kind {
			return diffs[i].Kind < diffs[j].Kind
		}
		return diffs[i].Name < diffs[j].Name
	})

	return diffs, nil
}

// classifyStepKind returns a human-readable category for a step name.
func classifyStepKind(name string) string {
	lower := strings.ToLower(name)
	switch {
	case strings.Contains(lower, "entity") || strings.Contains(lower, "entities"):
		return "entity"
	case strings.Contains(lower, "taxonomy") || strings.Contains(lower, "taxon"):
		return "taxonomy"
	case strings.Contains(lower, "alias"):
		return "alias"
	default:
		return "step"
	}
}

func (s *Service) ListReminders(ctx context.Context, activeOnly bool) ([]*storage.SystemReminder, int, error) {
	return s.Store(ctx).Reminders().List(ctx, activeOnly)
}

func (s *Service) DismissReminder(ctx context.Context, id string) error {
	return s.Store(ctx).Reminders().Dismiss(ctx, id)
}

// ─── Resurfacing queue ────────────────────────────────────────────────────────

// ListResurfacing returns top-N unseen resurfacing candidates for the given profile.
// Results are ordered by score descending.
func (s *Service) ListResurfacing(
	ctx context.Context, profileID string, limit int, minScore float64,
) ([]*storage.ResurfacingEntry, error) {
	return s.Store(ctx).Resurfacing().List(ctx, storage.ResurfacingFilter{
		ProfileID:  profileID,
		UnseenOnly: true,
		MinScore:   minScore,
		Limit:      limit,
	})
}

// MarkResurfaced marks an entry as shown to the user.
func (s *Service) MarkResurfaced(ctx context.Context, id string) error {
	return s.Store(ctx).Resurfacing().MarkSurfaced(ctx, id, time.Now())
}

// DismissResurfacing dismisses an entry so it no longer appears.
func (s *Service) DismissResurfacing(ctx context.Context, id string) error {
	return s.Store(ctx).Resurfacing().Dismiss(ctx, id, time.Now())
}

// FindByText searches knowledge objects using FTS5 full-text search.
func (s *Service) FindByText(ctx context.Context, query string, limit int) ([]*storage.KnowledgeObject, error) {
	return s.FindByTextFiltered(ctx, query, storage.ObjectFilter{Limit: limit})
}

// FindByTextFiltered is like FindByText but accepts a full ObjectFilter
// for metadata facet filtering. The raw query goes straight to the driver:
// each driver applies its own dialect's FTS quoting at the boundary
// (search.SanitizeFTSQueryFor), so no dialect's rules are baked in here.
func (s *Service) FindByTextFiltered(ctx context.Context, query string, filter storage.ObjectFilter) ([]*storage.KnowledgeObject, error) {
	objs, err := s.ftsTiered(ctx, query, filter)
	if err != nil {
		return nil, err
	}
	if err := s.previewContent(ctx, objs); err != nil {
		return nil, err
	}
	return objs, nil
}

// CancelJob cancels a pending or running job.
func (s *Service) CancelJob(ctx context.Context, id string) error {
	return s.Store(ctx).Jobs().Cancel(ctx, id)
}

// SyncRegistryEntities syncs entity index from a configured registry.
// Uses the registry's sync_mode (thin or full). Returns what became of
// the entities: written, or held back by the registry's trust_level.
// When the registry manifest declares an entitlement_url, the entitlement is
// fetched and stored before any sync occurs; ErrEntitlementRequired is returned
// if the registry denies access.
func (s *Service) SyncRegistryEntities(ctx context.Context, registryURL string) (RegistryEntityCounts, error) {
	var cfg config.RegistryConfig
	for _, r := range s.Cfg.Registries {
		if r.URL == registryURL {
			cfg = r
			break
		}
	}
	if cfg.URL == "" {
		cfg = config.RegistryConfig{URL: registryURL, SyncMode: config.RegistrySyncModeFull}
	}

	// Populate EntitlementURL from cached manifest if not already set.
	if cfg.EntitlementURL == "" {
		if cache, err := s.Store(ctx).Registries().GetCachedManifest(ctx, registryURL); err == nil &&
			cache != nil && cache.Manifest != nil && cache.Manifest.EntitlementURL != "" {
			cfg.EntitlementURL = cache.Manifest.EntitlementURL
		}
	}

	syncer := registrysync.New(s.Store(ctx).Entities()).
		WithEntitlements(s.Store(ctx).Entitlements()).
		WithRegistryStore(s.Store(ctx).Registries()).
		WithRequireSignatures(s.Cfg.RegistriesGlobal.RequireSignatures).
		WithCredentials(s.registryAuth).
		WithPendingQueue(s.Store(ctx).PendingEntities())
	result, err := syncer.Sync(ctx, cfg)
	if err != nil {
		return RegistryEntityCounts{}, fmt.Errorf("sync registry entities: %w", err)
	}
	return RegistryEntityCounts{
		TrustLevel:      cfg.EffectiveTrustLevel(),
		Upserted:        result.Upserted,
		PendingApproval: result.PendingApproval,
		Blocked:         result.Blocked,
	}, nil
}

// SyncAllRegistriesResult is the output of SyncAllRegistriesWithReconciliation.
type SyncAllRegistriesResult struct {
	// Merged is the total number of entities written after reconciliation.
	Merged int
	// Conflicts lists per-field disagreements across registries.
	Conflicts []registrysync.ConflictReport
	// OfflineRegistries lists registry URLs that were unreachable.
	OfflineRegistries []string
	// PendingApproval and Blocked total what the registries' trust_level
	// held back; Registries breaks them down per configured registry.
	PendingApproval int
	Blocked         int
	Registries      []ReconciledRegistryCounts
}

// ReconciledRegistryCounts is what a reconciling sync's trust gate did
// with one registry's entities. Upserted is absent: written entities
// are counted after reconciliation (Merged), not per registry.
type ReconciledRegistryCounts struct {
	Name            string                    `json:"name"`
	TrustLevel      config.RegistryTrustLevel `json:"trust_level"`
	PendingApproval int                       `json:"pending_approval"`
	Blocked         int                       `json:"blocked"`
}

// SyncAllRegistriesWithReconciliation syncs all configured registries, reconciles
// conflicting entity definitions using the given merge strategy, and returns a
// conflict report. Offline-first: unreachable registries are skipped; local cache
// is preserved.
//
// strategy: "last-write-wins" (default) or "trust-score".
// trustScores: optional map of registry URL → 0.0–1.0; only used with trust-score.
func (s *Service) SyncAllRegistriesWithReconciliation(
	ctx context.Context,
	strategy registrysync.MergeStrategy,
	trustScores map[string]float64,
) (*SyncAllRegistriesResult, error) {
	if len(s.Cfg.Registries) == 0 {
		return &SyncAllRegistriesResult{}, nil
	}
	if strategy == "" {
		strategy = registrysync.MergeLastWriteWins
	}

	syncer := registrysync.New(s.Store(ctx).Entities()).
		WithRegistryStore(s.Store(ctx).Registries()).
		WithRequireSignatures(s.Cfg.RegistriesGlobal.RequireSignatures).
		WithCredentials(s.registryAuth).
		WithPendingQueue(s.Store(ctx).PendingEntities())
	multi := registrysync.MultiSyncConfig{
		Registries:  s.Cfg.Registries,
		Strategy:    strategy,
		TrustScores: trustScores,
	}
	result, err := syncer.MultiSync(ctx, multi)
	if err != nil {
		return nil, fmt.Errorf("multi-registry sync: %w", err)
	}

	out := &SyncAllRegistriesResult{
		Merged:            result.Merged,
		Conflicts:         result.Conflicts,
		OfflineRegistries: result.OfflineRegistries,
		PendingApproval:   result.PendingApproval,
		Blocked:           result.Blocked,
	}
	for _, r := range result.PerRegistry {
		reg := s.registryByURL(r.RegistryURL)
		out.Registries = append(out.Registries, ReconciledRegistryCounts{
			Name:            reg.Name,
			TrustLevel:      reg.EffectiveTrustLevel(),
			PendingApproval: r.PendingApproval,
			Blocked:         r.Blocked,
		})
	}
	return out, nil
}

// registryByURL is the configured registry at url, or one with just
// that URL (and so untrusted) when none is configured.
func (s *Service) registryByURL(url string) config.RegistryConfig {
	for _, r := range s.Cfg.Registries {
		if r.URL == url {
			return r
		}
	}
	return config.RegistryConfig{URL: url}
}

// PullEntity promotes a thin entity to full by fetching its complete definition
// from its source registry. Returns ErrEntityDefinitionUnavailable if not thin.
func (s *Service) PullEntity(ctx context.Context, slug string) (*storage.Entity, error) {
	entity, err := s.Store(ctx).Entities().Get(ctx, slug)
	if err != nil {
		return nil, fmt.Errorf("get entity: %w", err)
	}

	if entity.ContentStatus == storage.ContentStatusFull {
		// Already full — nothing to do.
		return entity, nil
	}

	if entity.RegistryURL == "" {
		return nil, fmt.Errorf("entity %q has no registry_url; cannot pull", slug)
	}

	// Mark as pending so concurrent callers can detect an in-progress pull.
	if err := s.Store(ctx).Entities().SetContentStatus(ctx, slug, storage.ContentStatusPendingPull); err != nil {
		return nil, fmt.Errorf("set pending_pull: %w", err)
	}

	// Fetch full definition from registry.
	fullEntity, err := s.fetchRemoteEntityDefinition(ctx, entity.RegistryURL, slug)
	if err != nil {
		// Restore thin status on failure so the entity remains usable.
		_ = s.Store(ctx).Entities().SetContentStatus(ctx, slug, storage.ContentStatusThin)
		return nil, fmt.Errorf("fetch entity definition: %w", err)
	}

	fullEntity.Slug = entity.Slug
	fullEntity.VersionHash = entity.VersionHash
	fullEntity.RegistryURL = entity.RegistryURL
	fullEntity.ContentStatus = storage.ContentStatusFull
	fullEntity.CreatedAt = entity.CreatedAt
	fullEntity.UpdatedAt = time.Now().Truncate(time.Second)

	if err := s.Store(ctx).Entities().Upsert(ctx, fullEntity); err != nil {
		_ = s.Store(ctx).Entities().SetContentStatus(ctx, slug, storage.ContentStatusThin)
		return nil, fmt.Errorf("store full entity: %w", err)
	}

	return fullEntity, nil
}

// fetchRemoteEntityDefinition calls GET <registryURL>/entities/<slug> and decodes
// the full entity definition.
func (s *Service) fetchRemoteEntityDefinition(ctx context.Context, registryURL, slug string) (*storage.Entity, error) {
	url := registryURL + "/entities/" + slug
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")

	resp, err := s.registryAuth.Client(http.DefaultClient).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if err := s.registryAuth.CheckResponse(resp); err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, storage.ErrEntityDefinitionUnavailable
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("registry returned HTTP %d", resp.StatusCode)
	}

	var entity storage.Entity
	if err := json.NewDecoder(resp.Body).Decode(&entity); err != nil {
		return nil, fmt.Errorf("decode entity: %w", err)
	}
	return &entity, nil
}

// Compose generates a markdown composition from knowledge objects
// (composition.Compose).
func (s *Service) Compose(ctx context.Context, objects []*storage.KnowledgeObject, compositionType string) (string, error) {
	return composition.Compose(objects, compositionType), nil
}

// ComposeWithCitations generates a markdown composition with inline
// [ref:ID] citation markers and an appended reference table
// (composition.WithCitations).
func (s *Service) ComposeWithCitations(ctx context.Context, objects []*storage.KnowledgeObject, compositionType string) (*CompositionResult, error) {
	return composition.WithCitations(objects, compositionType), nil
}

// objectSnippet returns the best short text snippet for an object
// (composition.Snippet).
func objectSnippet(obj *storage.KnowledgeObject) string {
	return composition.Snippet(obj)
}

// SearchObjectsNodeAware runs an RSQL query and post-filters results by
// NodeAwareFilter constraints (NodeTypes / EdgeTypes). Storage does not yet
// expose native node-type filtering, so the filtering happens in-process.
// When filter is nil or empty, behaviour is identical to SearchObjects.
// The query runs as the caller's viewer, as SearchObjects does.
func (s *Service) SearchObjectsNodeAware(ctx context.Context, query string, limit, offset int, filter *storage.NodeAwareFilter) ([]*storage.KnowledgeObject, int, error) {
	// Fetch a wider candidate pool when node filtering is active so the final
	// page still has enough results after the in-process filter.
	fetchLimit := limit
	fetchOffset := offset
	nodeFilter := filter != nil && (len(filter.NodeTypes) > 0 || len(filter.EdgeTypes) > 0)
	if nodeFilter {
		// TODO: push NodeTypes/EdgeTypes into storage query when
		// storage exposes node-index filtering.
		fetchLimit = limit*10 + 200
		fetchOffset = 0
	}

	all, _, err := s.Search.SearchAs(ctx, s.viewer(ctx), s.Store(ctx).Objects(), query, fetchLimit, fetchOffset)
	if err != nil {
		return nil, 0, err
	}

	if !nodeFilter {
		if err := s.previewContent(ctx, all); err != nil {
			return nil, 0, err
		}
		return all, len(all), nil
	}

	nodeTypeSet := make(map[string]bool, len(filter.NodeTypes))
	for _, nt := range filter.NodeTypes {
		nodeTypeSet[nt] = true
	}
	edgeTypeSet := make(map[string]bool, len(filter.EdgeTypes))
	for _, et := range filter.EdgeTypes {
		edgeTypeSet[et] = true
	}

	var filtered []*storage.KnowledgeObject
	for _, obj := range all {
		if graphHasTypes(obj.Graph, nodeTypeSet, edgeTypeSet) {
			filtered = append(filtered, obj)
		}
	}

	total := len(filtered)
	// Apply original offset/limit to filtered results.
	if offset >= total {
		return nil, total, nil
	}
	end := offset + limit
	if end > total {
		end = total
	}
	page := filtered[offset:end]
	if err := s.previewContent(ctx, page); err != nil {
		return nil, 0, err
	}
	return page, total, nil
}

// graphHasTypes reports whether g has a node of one of nodeTypes and an
// edge of one of edgeTypes; an empty set matches any graph. A nil graph
// never matches.
func graphHasTypes(g *storage.ObjectGraph, nodeTypes, edgeTypes map[string]bool) bool {
	if g == nil {
		return false
	}
	if len(nodeTypes) > 0 && !slices.ContainsFunc(g.Nodes, func(n storage.GraphNode) bool { return nodeTypes[n.NodeType] }) {
		return false
	}
	if len(edgeTypes) > 0 && !slices.ContainsFunc(g.Edges, func(e storage.GraphEdge) bool { return edgeTypes[e.EdgeType] }) {
		return false
	}
	return true
}

// --- Feed methods ---

// CreateFeed creates a new feed subscription.
func (s *Service) CreateFeed(ctx context.Context, url, format string) (*storage.Feed, error) {
	feed := &storage.Feed{
		ID:        "feed_" + uuid.New().String()[:8],
		URL:       url,
		Format:    format,
		Status:    "active",
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	if err := s.Store(ctx).Feeds().Create(ctx, feed); err != nil {
		return nil, fmt.Errorf("create feed: %w", err)
	}
	return feed, nil
}

// ListFeeds returns all feed subscriptions matching the filter.
func (s *Service) ListFeeds(ctx context.Context, filter storage.FeedFilter) ([]*storage.Feed, error) {
	return s.Store(ctx).Feeds().List(ctx, filter)
}

// SyncFeed enqueues a feed.sync pipeline job to fetch and process feed items.
// Deduplication and item enqueueing are handled by the pipeline steps.
func (s *Service) SyncFeed(ctx context.Context, id string) (string, error) {
	t, err := s.admitLookup(ctx, pathFeedSync)
	if err != nil {
		return "", fmt.Errorf("sync feed: %w", err)
	}
	return s.syncFeedAdmitted(ctx, t, id)
}

// syncFeedAdmitted is SyncFeed under a ticket already taken.
func (s *Service) syncFeedAdmitted(ctx context.Context, t admitTicket, id string) (string, error) {
	feed, err := s.Store(ctx).Feeds().Get(ctx, id)
	if err != nil {
		return "", fmt.Errorf("feed not found: %w", err)
	}

	res, err := s.analyzeAdmitted(ctx, t, AnalyzeRequest{
		Content:  feed.URL,
		Type:     "url",
		Pipeline: "feed.sync",
		Source:   "feed:" + id,
	})
	if err != nil {
		return "", fmt.Errorf("sync feed: %w", err)
	}
	return res.ID(), nil
}

// SyncAllFeedsResult is what a sync of every active feed admitted.
type SyncAllFeedsResult struct {
	// JobIDs are the feed.sync jobs enqueued, in feed order; nil when
	// none was.
	JobIDs []string
	// NotAdmitted is how many feeds were not synced because admission
	// refused one; Refusal is that refusal (nil when every feed was
	// admitted).
	NotAdmitted int
	Refusal     error
}

// SyncAllFeeds enqueues sync jobs for all active feeds under one
// ticket. It stops at the first admission refusal: the result holds the
// jobs admitted so far, the feeds left and the refusal; when nothing was
// admitted the refusal is the error. Any other per-feed error skips that
// feed, so one broken feed does not stop the rest.
func (s *Service) SyncAllFeeds(ctx context.Context) (SyncAllFeedsResult, error) {
	t, err := s.admitLookup(ctx, pathFeedsAll)
	if err != nil {
		return SyncAllFeedsResult{}, fmt.Errorf("sync feeds: %w", err)
	}
	feeds, err := s.Store(ctx).Feeds().List(ctx, storage.FeedFilter{Status: "active"})
	if err != nil {
		return SyncAllFeedsResult{}, fmt.Errorf("list feeds: %w", err)
	}
	var res SyncAllFeedsResult
	for i, f := range feeds {
		jobID, err := s.syncFeedAdmitted(ctx, t, f.ID)
		if admission.Refused(err) {
			if len(res.JobIDs) == 0 {
				return SyncAllFeedsResult{}, err
			}
			res.NotAdmitted = len(feeds) - i
			res.Refusal = err
			return res, nil
		}
		if err != nil {
			continue
		}
		res.JobIDs = append(res.JobIDs, jobID)
	}
	return res, nil
}

// DeleteFeed removes a feed subscription.
func (s *Service) DeleteFeed(ctx context.Context, id string) error {
	if _, err := s.Store(ctx).Feeds().Get(ctx, id); err != nil {
		return fmt.Errorf("feed not found: %w", err)
	}
	return s.Store(ctx).Feeds().Delete(ctx, id)
}

// --- Batch import methods ---

const maxBatchRecords = 10000

// BatchResult is a batch import and how far admission let it go.
type BatchResult struct {
	*storage.Batch
	// NotAdmittedFrom is the row (0-based, among the input's non-blank
	// JSONL lines or CSV/TSV data rows) of the first record admission
	// refused; nil when every record was admitted. The rows from it on
	// are not enqueued and not failed: the caller sends them again after
	// Refusal's Retry-After.
	NotAdmittedFrom *int  `json:"not_admitted_from,omitempty"`
	Refusal         error `json:"-"`
}

// batchPartial is the status of a batch some of whose records were not
// enqueued: failed or not admitted.
const batchPartial = "partial"

// CreateBatch creates a new batch import operation and enqueues
// per-record jobs, admitting the records in order under one lookup
// token. It stops at the first record admission refuses: the batch is
// partial and the result says from which record to send again. When the
// first record is refused, nothing was admitted and the refusal is the
// error.
func (s *Service) CreateBatch(ctx context.Context, content, format string) (*BatchResult, error) {
	// Handle OPML specially: create feed subscriptions instead of knowledge objects.
	if format == "opml" {
		batch, err := s.createBatchFromOPML(ctx, content)
		if err != nil {
			return nil, err
		}
		return &BatchResult{Batch: batch}, nil
	}

	t, err := s.admitLookup(ctx, pathBatch)
	if err != nil {
		return nil, fmt.Errorf("import: %w", err)
	}
	records, rows, parseErrors := s.parseBatchRecords(content, format)
	if len(records)+len(parseErrors) > maxBatchRecords {
		return nil, fmt.Errorf("batch size %d exceeds limit of %d", len(records)+len(parseErrors), maxBatchRecords)
	}

	batch := &storage.Batch{
		ID:           "batch_" + uuid.New().String()[:8],
		Format:       format,
		TotalRecords: len(records) + len(parseErrors),
		Failed:       len(parseErrors),
		Errors:       parseErrors,
		Status:       "processing",
		CreatedAt:    time.Now(),
	}
	// The row is stored before any record is enqueued, so no job runs
	// outside a batch the caller can look up; its counts are written once
	// the records are settled. A batch refused at its first record is
	// answered with the refusal and its row removed.
	store := s.Store(ctx).Batches()
	if err := store.Create(ctx, batch); err != nil {
		return nil, fmt.Errorf("create batch: %w", err)
	}

	// Enqueue a job for each valid record.
	res := &BatchResult{Batch: batch}
	notAdmitted := 0
	var jobIDs []string
	for i, rec := range records {
		if rec.Content == "" {
			batch.Failed++
			batch.Errors = append(batch.Errors, storage.BatchError{Error: "missing content"})
			continue
		}
		ar, err := s.analyzeAdmitted(ctx, t, AnalyzeRequest{
			Content:  rec.Content,
			Type:     rec.Type,
			Pipeline: "batch.import",
			Source:   rec.Source,
		})
		if admission.Refused(err) {
			from := rows[i]
			res.NotAdmittedFrom, res.Refusal, notAdmitted = &from, err, len(records)-i
			break
		}
		if err != nil {
			batch.Failed++
			batch.Errors = append(batch.Errors, storage.BatchError{Error: err.Error()})
			continue
		}
		jobIDs = append(jobIDs, ar.ID())
	}
	if res.Refusal != nil && notAdmitted == len(records) {
		refused := fmt.Errorf("import: %w", res.Refusal)
		if err := store.Delete(ctx, batch.ID); err != nil {
			return nil, errors.Join(refused, fmt.Errorf("remove batch %s: %w", batch.ID, err))
		}
		return nil, refused
	}

	switch {
	case notAdmitted > 0:
		batch.Status = batchPartial
	case batch.Failed == 0:
		batch.Status = "completed"
	case batch.Failed < batch.TotalRecords:
		batch.Status = batchPartial
	default:
		batch.Status = "failed"
	}
	batch.Completed = batch.TotalRecords - batch.Failed - notAdmitted
	batch.UpdatedAt = time.Now()
	if err := store.Update(ctx, batch); err != nil {
		return nil, fmt.Errorf("batch %s: %d records enqueued; save its counts: %w", batch.ID, len(jobIDs), err)
	}
	for _, jobID := range jobIDs {
		_ = s.Store(ctx).Edges().Create(ctx, &storage.Edge{
			ID:        uuid.New().String(),
			FromType:  "batch",
			FromID:    batch.ID,
			ToType:    "job",
			ToID:      jobID,
			EdgeType:  "batch_contains",
			CreatedAt: time.Now(),
		})
	}
	return res, nil
}

// ImportFormatJSONL is the batch import format: one JSON ImportRecord per
// line. CreateBatch assumes it when no format is given.
const ImportFormatJSONL = "jsonl"

// parseBatchRecords parses JSONL, CSV, or TSV content into ImportRecords.
// parseBatchRecords parses content into records. rows[i] is record i's
// row: its 0-based index among the input's rows (non-blank JSONL lines,
// CSV/TSV data rows), counting rows that failed to parse, so a client
// can resend from a row.
func (s *Service) parseBatchRecords(content, format string) (records []storage.ImportRecord, rows []int, errs []storage.BatchError) {
	switch format {
	case ImportFormatJSONL, "":
		row := -1
		for i, line := range strings.Split(strings.TrimSpace(content), "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			row++
			var rec storage.ImportRecord
			if err := json.Unmarshal([]byte(line), &rec); err != nil {
				errs = append(errs, storage.BatchError{Line: i + 1, Error: err.Error()})
				continue
			}
			records = append(records, rec)
			rows = append(rows, row)
		}
	case "csv", "tsv":
		r := csv.NewReader(strings.NewReader(content))
		if format == "tsv" {
			r.Comma = '\t'
		}
		table, err := r.ReadAll()
		if err != nil {
			errs = append(errs, storage.BatchError{Line: 0, Error: err.Error()})
			return records, rows, errs
		}
		if len(table) < 2 {
			return records, rows, errs
		}
		header := table[0]
		colIdx := make(map[string]int)
		for i, h := range header {
			colIdx[strings.TrimSpace(strings.ToLower(h))] = i
		}
		for i, row := range table[1:] {
			rec := storage.ImportRecord{}
			if idx, ok := colIdx["content"]; ok && idx < len(row) {
				rec.Content = row[idx]
			}
			if idx, ok := colIdx["type"]; ok && idx < len(row) {
				rec.Type = row[idx]
			}
			if idx, ok := colIdx["source"]; ok && idx < len(row) {
				rec.Source = row[idx]
			}
			if rec.Content == "" {
				errs = append(errs, storage.BatchError{Line: i + 2, Error: "missing content"})
				continue
			}
			records = append(records, rec)
			rows = append(rows, i)
		}
	}
	return records, rows, errs
}

// opmlOutline is used for XML parsing of OPML files.
type opmlOutline struct {
	Type     string        `xml:"type,attr"`
	Text     string        `xml:"text,attr"`
	XMLUrl   string        `xml:"xmlUrl,attr"`
	Outlines []opmlOutline `xml:"outline"`
}

type opmlBody struct {
	Outlines []opmlOutline `xml:"outline"`
}

type opmlDoc struct {
	Body opmlBody `xml:"body"`
}

// createBatchFromOPML parses OPML and creates feed subscriptions.
func (s *Service) createBatchFromOPML(ctx context.Context, content string) (*storage.Batch, error) {
	var doc opmlDoc
	if err := xml.Unmarshal([]byte(content), &doc); err != nil {
		return nil, fmt.Errorf("invalid OPML: %w", err)
	}

	var feedURLs []string
	var collectFeeds func(outlines []opmlOutline)
	collectFeeds = func(outlines []opmlOutline) {
		for _, o := range outlines {
			if o.XMLUrl != "" {
				feedURLs = append(feedURLs, o.XMLUrl)
			}
			collectFeeds(o.Outlines)
		}
	}
	collectFeeds(doc.Body.Outlines)

	batch := &storage.Batch{
		ID:           "batch_" + uuid.New().String()[:8],
		Format:       "opml",
		TotalRecords: len(feedURLs),
		Status:       "processing",
		CreatedAt:    time.Now(),
		UpdatedAt:    time.Now(),
	}
	if err := s.Store(ctx).Batches().Create(ctx, batch); err != nil {
		return nil, fmt.Errorf("create batch: %w", err)
	}

	for _, url := range feedURLs {
		if _, err := s.CreateFeed(ctx, url, "rss"); err != nil {
			batch.Failed++
			batch.Errors = append(batch.Errors, storage.BatchError{Error: err.Error()})
		} else {
			batch.Completed++
		}
	}
	batch.Status = "completed"
	if batch.Failed > 0 {
		batch.Status = batchPartial
	}
	batch.UpdatedAt = time.Now()
	_ = s.Store(ctx).Batches().Update(ctx, batch)

	return batch, nil
}

// GetBatch retrieves a batch import operation by ID.
func (s *Service) GetBatch(ctx context.Context, id string) (*storage.Batch, error) {
	return s.Store(ctx).Batches().Get(ctx, id)
}

// --- Detector methods ---

// DetectorCreateRequest carries parameters for creating a detector.
type DetectorCreateRequest struct {
	Kind         storage.DetectorKind
	Name         string
	PipelineName string
	Pattern      string
	Priority     int
}

// CreateDetector creates a new pipeline detector.
func (s *Service) CreateDetector(ctx context.Context, req DetectorCreateRequest) (*storage.DetectorRecord, error) {
	if err := s.validateDetector(ctx, req); err != nil {
		return nil, fmt.Errorf("create detector: %w", err)
	}
	d := &storage.DetectorRecord{
		ID:           "det_" + uuid.New().String()[:8],
		Kind:         req.Kind,
		Name:         req.Name,
		PipelineName: req.PipelineName,
		Pattern:      req.Pattern,
		Priority:     req.Priority,
		Enabled:      true,
		CreatedAt:    time.Now(),
		UpdatedAt:    time.Now(),
	}
	if err := s.Store(ctx).Detectors().Create(ctx, d); err != nil {
		return nil, fmt.Errorf("create detector: %w", err)
	}
	return d, nil
}

// validateDetector refuses a detector that could never route: a kind
// other than extension and url_pattern, a pattern that does not build,
// or a target pipeline that does not resolve (built-in or stored) or is
// archived.
func (s *Service) validateDetector(ctx context.Context, req DetectorCreateRequest) error {
	if _, err := pipeline.DetectorFromRecord(&storage.DetectorRecord{Kind: req.Kind, Pattern: req.Pattern, PipelineName: req.PipelineName}); err != nil {
		return fmt.Errorf("%w: %w", domain.ErrValidation, err)
	}
	if !s.pipelineExists(ctx, req.PipelineName) {
		return fmt.Errorf("%w: pipeline %q does not exist (dpkms pipeline list)", domain.ErrValidation, req.PipelineName)
	}
	if s.pipelineArchived(ctx, req.PipelineName) {
		return fmt.Errorf("%w: pipeline %q is archived", domain.ErrValidation, req.PipelineName)
	}
	return nil
}

// ListDetectors returns all detectors matching the filter.
func (s *Service) ListDetectors(ctx context.Context, filter storage.DetectorFilter) ([]*storage.DetectorRecord, error) {
	detectors, _, err := s.Store(ctx).Detectors().List(ctx, filter)
	return detectors, err
}

// DeleteDetector removes a detector.
func (s *Service) DeleteDetector(ctx context.Context, id string) error {
	return s.Store(ctx).Detectors().Delete(ctx, id)
}

// EnableDetector enables a detector.
func (s *Service) EnableDetector(ctx context.Context, id string) error {
	return s.Store(ctx).Detectors().Enable(ctx, id)
}

// DisableDetector disables a detector.
func (s *Service) DisableDetector(ctx context.Context, id string) error {
	return s.Store(ctx).Detectors().Disable(ctx, id)
}

// --- Saved Search (US-0054) ---

// SavedSearchCreateRequest carries parameters for creating a saved search.
type SavedSearchCreateRequest struct {
	Name      string
	Query     string
	ProfileID string
	AlertOn   string
	Notify    string
}

// CreateSavedSearch persists a named saved search.
// Returns error if the name already exists (UNIQUE constraint).
func (s *Service) CreateSavedSearch(ctx context.Context, req SavedSearchCreateRequest) (*storage.SavedSearch, error) {
	now := time.Now().Truncate(time.Second)
	ss := &storage.SavedSearch{
		ID:        "ss_" + uuid.New().String()[:8],
		Name:      req.Name,
		Query:     req.Query,
		ProfileID: req.ProfileID,
		AlertOn:   req.AlertOn,
		Notify:    req.Notify,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := s.Store(ctx).SavedSearches().Create(ctx, ss); err != nil {
		return nil, fmt.Errorf("create saved search: %w", err)
	}
	return ss, nil
}

// GetSavedSearch returns a saved search by name, or nil if not found.
func (s *Service) GetSavedSearch(ctx context.Context, name string) (*storage.SavedSearch, error) {
	return s.Store(ctx).SavedSearches().GetByName(ctx, name)
}

// ListSavedSearches returns saved searches matching the filter.
func (s *Service) ListSavedSearches(ctx context.Context, filter storage.SavedSearchFilter) ([]*storage.SavedSearch, error) {
	return s.Store(ctx).SavedSearches().List(ctx, filter)
}

// UpdateSavedSearch persists field changes to an existing saved search.
func (s *Service) UpdateSavedSearch(ctx context.Context, ss *storage.SavedSearch) error {
	ss.UpdatedAt = time.Now().Truncate(time.Second)
	return s.Store(ctx).SavedSearches().Update(ctx, ss)
}

// DeleteSavedSearch removes a saved search by name.
func (s *Service) DeleteSavedSearch(ctx context.Context, name string) error {
	return s.Store(ctx).SavedSearches().Delete(ctx, name)
}

// --- Search History (US-0055) ---

// AppendSearchHistory records one search query execution as the
// caller's principal: the owner principal for the owner.
func (s *Service) AppendSearchHistory(ctx context.Context, query, profileID, strategies string, resultCount int) error {
	e := &storage.SearchHistoryEntry{
		ID:             "sh_" + uuid.New().String()[:8],
		Query:          query,
		ProfileID:      profileID,
		StrategiesUsed: strategies,
		ResultCount:    resultCount,
		OwnerPrincipal: storage.ViewerPrincipal(s.viewer(ctx)),
		SearchedAt:     time.Now().Truncate(time.Second),
	}
	return s.Store(ctx).SearchHistory().Append(ctx, e)
}

// RecordSearchHistory persists one executed search (US-0055) unless
// search.history.enabled is false. History is
// a convenience log: a store that refuses or fails is logged and never
// fails the search that already answered. The store is the viewer's, so the
// entry is owned by the searching principal.
func (s *Service) RecordSearchHistory(ctx context.Context, query, profileID, strategies string, resultCount int) {
	if !s.Cfg.Search.History.Enabled { // search.history.enabled: false
		return
	}
	err := s.AppendSearchHistory(ctx, query, profileID, strategies, resultCount)
	switch {
	case err == nil:
	case errors.Is(err, storage.ErrNotImplemented), errors.Is(err, storage.ErrNoViewer):
		// A backend that keeps no history (postgres) or a caller with no
		// principal: expected, and not worth a warning on every search.
		slog.Debug("search history not recorded", "err", err)
	default:
		slog.Warn("search history not recorded", "err", err)
	}
}

// ListSearchHistory returns search history entries matching the filter.
func (s *Service) ListSearchHistory(ctx context.Context, filter storage.SearchHistoryFilter) ([]*storage.SearchHistoryEntry, error) {
	return s.Store(ctx).SearchHistory().List(ctx, filter)
}

// HistoryClear says which recorded searches ClearSearchHistory removes.
type HistoryClear struct {
	// ProfileID keeps one profile's searches; empty is all of them,
	// those recorded with no profile included.
	ProfileID string
	// AllPrincipals clears every principal's searches instead of the
	// caller's own. It is the owner's alone.
	AllPrincipals bool
}

// ClearSearchHistory removes the caller's own recorded searches, the
// owner's included: the owner's clear removes the owner principal's
// entries and never another principal's. With req.AllPrincipals it
// removes every principal's; any caller but the owner is refused that
// with storage.ErrRestrictedViewer, as every owner-private write is,
// and nothing is removed.
func (s *Service) ClearSearchHistory(ctx context.Context, req HistoryClear) error {
	st := s.Store(ctx).SearchHistory()
	if req.AllPrincipals {
		return st.ClearAll(ctx, req.ProfileID)
	}
	return st.Clear(ctx, storage.SearchHistoryFilter{
		OwnerPrincipal: storage.ViewerPrincipal(s.viewer(ctx)),
		ProfileID:      req.ProfileID,
	})
}

// --- Semantic search ---

// SemanticSearchFiltered runs a vector-only search over the default
// embedding model's index (read now, never cached), filtered by filter.
// When the semantic leg cannot run (no default model, provider failure,
// dimension mismatch, missing index or no coverage) it falls back to FTS if
// cfg.FallbackToFTS is set and fails otherwise; either way the reason is in
// the returned diagnostics' Semantic report, so the degradation is visible.
func (s *Service) SemanticSearchFiltered(ctx context.Context, query string, filter storage.ObjectFilter, sem retrieval.SemanticSource, cfg config.SearchConfig) ([]*storage.KnowledgeObject, SearchDiagnostics, error) {
	// Tags matched reorder hits, so the search reads a candidate pool
	// wide enough for a better-matching hit below the limit to surface.
	searchFilter := filter
	if filter.Tags.Ranks() && filter.Limit > 0 {
		searchFilter.Limit = max(filter.Limit, vectorPool(cfg))
	}
	objs, rep, err := sem.Search(ctx, s.Store(ctx), query, searchFilter)
	if err != nil {
		return nil, SearchDiagnostics{}, fmt.Errorf("semantic search: %w", err)
	}
	diagnostics := SearchDiagnostics{Semantic: &rep}
	if rep.OK() {
		tierByTags(objs, filter.Tags, nil)
		if filter.Limit > 0 && len(objs) > filter.Limit {
			objs = objs[:filter.Limit]
		}
		diagnostics.CandidateCount = len(objs)
		if err := s.previewContent(ctx, objs); err != nil {
			return nil, diagnostics, err
		}
		return objs, diagnostics, nil
	}
	if !cfg.FallbackToFTS {
		return nil, diagnostics, &SemanticUnavailableError{Report: rep}
	}
	objs, err = s.ftsTiered(ctx, query, filter)
	if err != nil {
		return nil, diagnostics, fmt.Errorf("semantic search fts fallback: %w", err)
	}
	diagnostics.CandidateCount = len(objs)
	if err := s.previewContent(ctx, objs); err != nil {
		return nil, diagnostics, err
	}
	return objs, diagnostics, nil
}

// HybridSearch runs FTS and vector search concurrently, merges results with
// Reciprocal Rank Fusion (RRF), and returns the top-limit objects. The
// vector leg searches the default embedding model's index through sem.
// When that leg cannot run, cfg.FallbackToFTS degrades to FTS-only (the
// reason is in the diagnostics); otherwise the search fails.
func (s *Service) HybridSearch(ctx context.Context, query string, limit int, sem retrieval.SemanticSource, cfg config.SearchConfig) ([]*storage.KnowledgeObject, error) {
	return s.HybridSearchFiltered(ctx, query, storage.ObjectFilter{Limit: limit}, sem, cfg)
}

// HybridSearchFiltered is like HybridSearch but accepts a full ObjectFilter
// for metadata facet filtering.
func (s *Service) HybridSearchFiltered(ctx context.Context, query string, filter storage.ObjectFilter, sem retrieval.SemanticSource, cfg config.SearchConfig) ([]*storage.KnowledgeObject, error) {
	objs, _, err := s.HybridSearchFilteredWithDiagnostics(ctx, query, filter, sem, cfg)
	return objs, err
}

// HybridSearchFilteredWithDiagnostics is like HybridSearchFiltered but also
// returns SearchDiagnostics describing candidates that surfaced from the FTS
// or vector legs and were dropped by the reranker MinScore threshold.
func (s *Service) HybridSearchFilteredWithDiagnostics(ctx context.Context, query string, filter storage.ObjectFilter, sem retrieval.SemanticSource, cfg config.SearchConfig) ([]*storage.KnowledgeObject, SearchDiagnostics, error) {
	envelope, err := s.HybridSearchExplainFilteredWithDiagnostics(ctx, query, filter, sem, cfg)
	if err != nil {
		return nil, SearchDiagnostics{}, err
	}
	out := make([]*storage.KnowledgeObject, len(envelope.Results))
	for i, r := range envelope.Results {
		obj := r.Object
		if obj.Metadata == nil {
			obj.Metadata = make(map[string]any)
		}
		obj.Metadata["rrf_score"] = r.Breakdown.Total
		out[i] = obj
	}
	return out, envelope.Diagnostics, nil
}

// HybridSearchExplain is like HybridSearch but returns per-result score breakdowns
// so callers can explain why each result ranked where it did.
func (s *Service) HybridSearchExplain(ctx context.Context, query string, limit int, sem retrieval.SemanticSource, cfg config.SearchConfig) ([]HybridResult, error) {
	return s.HybridSearchExplainFiltered(ctx, query, storage.ObjectFilter{Limit: limit}, sem, cfg)
}

// HybridSearchExplainFiltered is like HybridSearchExplain but accepts a full
// ObjectFilter for metadata facet filtering. Diagnostics about dropped
// candidates are discarded; call HybridSearchExplainFilteredWithDiagnostics
// for the full envelope.
func (s *Service) HybridSearchExplainFiltered(ctx context.Context, query string, filter storage.ObjectFilter, sem retrieval.SemanticSource, cfg config.SearchConfig) ([]HybridResult, error) {
	envelope, err := s.HybridSearchExplainFilteredWithDiagnostics(ctx, query, filter, sem, cfg)
	if err != nil {
		return nil, err
	}
	return envelope.Results, nil
}

// HybridSearchExplainFilteredWithDiagnostics runs the full hybrid search
// pipeline and returns a HybridSearchResult envelope containing both the
// post-threshold result list and a SearchDiagnostics block describing
// candidates dropped by the reranker MinScore threshold.
//
// Diagnostics let callers distinguish two visually identical "no results"
// cases at the CLI: (a) zero candidates from any retrieval leg vs. (b)
// candidates surfaced but all fell below MinScore.
func (s *Service) HybridSearchExplainFilteredWithDiagnostics(ctx context.Context, query string, filter storage.ObjectFilter, sem retrieval.SemanticSource, cfg config.SearchConfig) (*HybridSearchResult, error) {
	return s.hybridSearch(ctx, query, filter, sem, cfg, false)
}

// HybridSearchExplainFilteredWithTrace is HybridSearchExplainFilteredWithDiagnostics
// plus envelope.Trace: every candidate the search scored, its leg
// membership, raw and fused scores, final rank, and the stage it reached
// (returned, cut_limit, cut_threshold). Results and Diagnostics are
// identical to the untraced call.
func (s *Service) HybridSearchExplainFilteredWithTrace(ctx context.Context, query string, filter storage.ObjectFilter, sem retrieval.SemanticSource, cfg config.SearchConfig) (*HybridSearchResult, error) {
	return s.hybridSearch(ctx, query, filter, sem, cfg, true)
}

// hybridSearch is the shared hybrid pipeline. withTrace adds per-candidate
// bookkeeping; without it the pipeline does no trace work.
func (s *Service) hybridSearch(ctx context.Context, query string, filter storage.ObjectFilter, sem retrieval.SemanticSource, cfg config.SearchConfig, withTrace bool) (*HybridSearchResult, error) {
	k := cfg.RRF.K
	if k <= 0 {
		k = 60
	}

	ftsPool := cfg.CandidatePool.FTS
	if ftsPool <= 0 {
		ftsPool = 50
	}

	// Expand FTS query with concept aliases; vector leg uses the original
	// query. The expanded text stays raw here: each driver applies its own
	// dialect's FTS quoting at the boundary (search.SanitizeFTSQueryFor),
	// covering user input and alias-injected punctuation alike.
	ftsQuery, err := search.ExpandQuery(ctx, query, newStorageAliasResolver(s.Store(ctx).Aliases(), ""))
	if err != nil {
		return nil, fmt.Errorf("hybrid search: %w", err)
	}

	// Build per-leg filters: inherit metadata facets but override pool size.
	// The legs only filter by tags and read their pool in relevance order;
	// tiering by tags matched happens after fusion, so a pool cut never
	// drops a relevant hit for carrying fewer tags.
	ftsFilter := filter
	ftsFilter.Limit = ftsPool

	type legResult struct {
		hits ftsHits
		err  error
	}

	ftsCh := make(chan legResult, 1)
	go func() {
		hits, err := s.ftsStrict(ctx, ftsQuery, ftsFilter)
		ftsCh <- legResult{hits, err}
	}()

	type vecLegResult struct {
		results []*storage.KnowledgeObject
		report  retrieval.SemanticReport
		err     error
	}
	vecCh := make(chan vecLegResult, 1)
	go func() {
		res, rep, err := s.hybridVectorLeg(ctx, query, filter, sem, cfg)
		vecCh <- vecLegResult{res, rep, err}
	}()

	ftsRes := <-ftsCh
	vecRes := <-vecCh

	if ftsRes.err != nil {
		return nil, fmt.Errorf("hybrid search fts leg: %w", ftsRes.err)
	}
	if vecRes.err != nil {
		return nil, vecRes.err
	}
	// Partial matches follow the full ones. Full text answering alone
	// reads as the fts mode does; beside a vector leg only the closer
	// readings are added (besideVectorPasses).
	passes := besideVectorPasses
	if !vecRes.report.OK() {
		passes = anyWordPass
	}
	ftsRes.hits, err = s.ftsWiden(ctx, ftsRes.hits, passes(ftsQuery), ftsFilter)
	if err != nil {
		return nil, fmt.Errorf("hybrid search fts leg: %w", err)
	}
	// Alone, no boost lifts a partial match over a fuller one.
	var matched map[string]storage.FTSMatch
	if !vecRes.report.OK() {
		matched = ftsRes.hits.match
	}

	// Build per-leg RRF scores and collect candidates for the reranker.
	ftsScores := map[string]float64{}
	vecScores := map[string]float64{}
	byID := map[string]*storage.KnowledgeObject{}

	addLeg := func(results []*storage.KnowledgeObject, weight float64, dest map[string]float64) {
		for rank, obj := range results {
			dest[obj.ID] += weight * (1.0 / float64(k+rank+1))
			byID[obj.ID] = obj
		}
	}

	addLeg(ftsRes.hits.objs, cfg.RRF.FTSWeight, ftsScores)
	addLeg(vecRes.results, cfg.RRF.VectorWeight, vecScores)

	// Build candidate map for the reranker.
	candidates := make(map[string]ranking.Candidate, len(byID))
	for id, obj := range byID {
		candidates[id] = ranking.Candidate{
			Object:      obj,
			FTSScore:    ftsScores[id],
			VecScore:    vecScores[id],
			TagsMatched: tagsMatched(filter.Tags, obj),
		}
	}

	// Resolve reranker weight config (fall back to package defaults when zero).
	rc := cfg.Reranker
	weights := ranking.WeightConfig{
		MentionBoost:    rc.MentionBoostPerMention,
		MaxMentionBoost: rc.MaxMentionBoost,
		DirectBacklink:  rc.DirectBacklinkBoost,
		HopBacklink:     rc.HopBacklinkBoost,
	}
	if weights.MentionBoost == 0 {
		weights = ranking.DefaultWeights()
	}

	reranker := ranking.New(s.Store(ctx).Edges(), weights)
	// Run the reranker with minScore=0 so we receive every scored candidate.
	// Diagnostics need to know which candidates fell below cfg.MinScore — that
	// information is lost if we let Rerank filter early.
	scored, err := reranker.Rerank(ctx, query, candidates, 0)
	if err != nil {
		return nil, fmt.Errorf("hybrid search rerank: %w", err)
	}

	orderResults(scored, matched, filter.Tags)
	threshold := cfg.MinScore
	cut := thresholdCut(scored, threshold, matched)
	ranked, diagnostics := partitionByThreshold(scored, threshold, cut)
	diagnostics.CandidateCount = len(candidates)
	semantic := vecRes.report
	diagnostics.Semantic = &semantic

	// count candidates whose pipeline stamp is older than the
	// registry's installed version for the same family. Surface the count
	// as a soft warning so callers can prompt operators toward
	// `ctxt upgrade plan`. Computed once per family for cheap repeat lookups.
	if staleCount := countStaleCandidates(s.Pipes, candidates); staleCount > 0 {
		diagnostics.StalenessWarning = &StalenessWarning{
			Count: staleCount,
			Reason: fmt.Sprintf(
				"%d objects in this result set are pending pipeline upgrade — run 'ctxt upgrade plan' to see what's affected",
				staleCount,
			),
		}
	}

	limit := filter.Limit
	if limit <= 0 || limit > len(ranked) {
		limit = len(ranked)
	}
	kept := make([]*storage.KnowledgeObject, limit)
	for i := range kept {
		kept[i] = ranked[i].Object
	}
	// Before the document view, which is built from the content.
	if err := s.previewContent(ctx, kept); err != nil {
		return nil, err
	}
	out := make([]HybridResult, limit)
	for i := 0; i < limit; i++ {
		r := ranked[i]
		out[i] = HybridResult{
			Object:       r.Object,
			Breakdown:    breakdownOf(r),
			DocumentView: projection.ProjectDocument(r.Object),
		}
	}
	envelope := &HybridSearchResult{Results: out, Diagnostics: diagnostics}
	if withTrace {
		envelope.Trace = buildSearchTrace(searchTraceInput{
			query:     query,
			ftsQuery:  ftsQuery,
			semantic:  vecRes.report,
			ftsPool:   ftsPool,
			vecPool:   vectorPool(cfg),
			rrf:       cfg.RRF,
			k:         k,
			weights:   weights,
			threshold: threshold,
			cut:       cut,
			limit:     filter.Limit,
			kept:      limit,
			scored:    scored,
			ftsLeg:    ftsRes.hits.objs,
			vecLeg:    vecRes.results,
		})
	}
	return envelope, nil
}

// orderResults tiers scored results in place: by the full-text reading that
// found them (matched, empty when a vector leg answered), then by tags
// matched, ties keeping the relevance order. One slice feeds the results and
// the trace, so both agree on what is returned and what the limit cuts.
// MinScore reads relevance alone and is applied to each result afterwards.
func orderResults(scored []ranking.Result, matched map[string]storage.FTSMatch, tags tagfilter.Filter) {
	slices.SortStableFunc(scored, func(a, b ranking.Result) int {
		if c := cmp.Compare(matched[a.Object.ID], matched[b.Object.ID]); c != 0 || !tags.Ranks() {
			return c
		}
		return b.TagsMatched - a.TagsMatched
	})
}

// thresholdCut reports which results min_score drops: those scoring below
// it, and every result of a less full full-text reading than one that lost a
// result, so a partial match never stands in for a fuller one. matched is
// empty when a vector leg answered, and then the score alone decides.
func thresholdCut(scored []ranking.Result, threshold float64, matched map[string]storage.FTSMatch) func(ranking.Result) bool {
	fullestCut := storage.FTSAnyWord
	for _, r := range scored {
		if r.Total < threshold {
			fullestCut = min(fullestCut, matched[r.Object.ID])
		}
	}
	return func(r ranking.Result) bool {
		return r.Total < threshold || matched[r.Object.ID] > fullestCut
	}
}

// partitionByThreshold splits reranked results into kept and cut
// (thresholdCut), preserving their order. The returned diagnostics carry the
// threshold, the cut count and the best score below the threshold; the
// caller fills CandidateCount.
func partitionByThreshold(scored []ranking.Result, threshold float64, cut func(ranking.Result) bool) ([]ranking.Result, SearchDiagnostics) {
	ranked := make([]ranking.Result, 0, len(scored))
	diag := SearchDiagnostics{Threshold: threshold}
	haveBelow := false
	for _, r := range scored {
		if !cut(r) {
			ranked = append(ranked, r)
			continue
		}
		diag.BelowThresholdCount++
		if r.Total < threshold && (!haveBelow || r.Total > diag.TopBelowThresholdScore) {
			diag.TopBelowThresholdScore = r.Total
			haveBelow = true
		}
	}
	return ranked, diag
}

// hybridVectorLeg runs the hybrid search's vector leg: the default
// embedding model is read per query, and a leg that cannot run reports why
// instead of failing the search, unless cfg.FallbackToFTS is off.
func (s *Service) hybridVectorLeg(ctx context.Context, query string, filter storage.ObjectFilter, sem retrieval.SemanticSource, cfg config.SearchConfig) ([]*storage.KnowledgeObject, retrieval.SemanticReport, error) {
	vecFilter := filter
	vecFilter.Limit = vectorPool(cfg)
	res, rep, err := sem.Search(ctx, s.Store(ctx), query, vecFilter)
	if err != nil {
		return nil, rep, fmt.Errorf("hybrid search vector leg: %w", err)
	}
	if !rep.OK() && !cfg.FallbackToFTS {
		return nil, rep, fmt.Errorf("hybrid search: %w", &SemanticUnavailableError{Report: rep})
	}
	return res, rep, nil
}

// vectorPool is the effective vector-leg candidate pool size.
func vectorPool(cfg config.SearchConfig) int {
	if cfg.CandidatePool.Vector > 0 {
		return cfg.CandidatePool.Vector
	}
	return 50
}

// EnsureDefaultRegistry caches the bundled default registry manifest if no cache entry
// exists for DefaultRegistryURL yet. Safe to call on every startup; idempotent.
// A read that fails for any other reason is returned: the entry may be
// there, and nothing is rewritten over it.
func (s *Service) EnsureDefaultRegistry(ctx context.Context) error {
	_, err := s.Store(ctx).Registries().GetCachedManifest(ctx, registrysync.DefaultRegistryURL)
	switch {
	case err == nil:
		return nil // already cached
	case !errors.Is(err, storage.ErrNotFound):
		return fmt.Errorf("read default registry: %w", err)
	}

	cache, err := registrysync.DefaultRegistryCache()
	if err != nil {
		return fmt.Errorf("load default registry: %w", err)
	}
	if err := s.Store(ctx).Registries().CacheManifest(ctx, cache); err != nil {
		return fmt.Errorf("cache default registry: %w", err)
	}
	return nil
}

// CheckRegistryCapabilities returns capability warnings for the named registry.
// clientVersion should be the running ctxt version (e.g. "0.5.0" or "dev").
// requiredFeatures is a subset of: "entity_sync", "taxonomy", "translations".
func (s *Service) CheckRegistryCapabilities(
	ctx context.Context,
	registryURL string,
	clientVersion string,
	requiredFeatures ...string,
) ([]registrysync.CapabilityWarning, error) {
	cache, err := s.Store(ctx).Registries().GetCachedManifest(ctx, registryURL)
	if err != nil {
		return nil, fmt.Errorf("get registry manifest: %w", err)
	}
	if cache.Manifest == nil {
		return nil, nil
	}
	warnings := registrysync.CheckCapabilities(cache.Manifest, clientVersion, requiredFeatures...)
	return warnings, nil
}

// SearchRemoteBookmarks queries all configured registries for bookmarks matching
// query using parallel scatter/gather. Per-registry timeout is enforced by ctx
// (callers should set a deadline). Failed registries are logged and skipped
// (graceful degradation). Returns merged, de-duplicated KnowledgeObject candidates
// from all reachable registries; the slice is nil when no registries are configured.
func (s *Service) SearchRemoteBookmarks(
	ctx context.Context,
	query string,
	timeout time.Duration,
) ([]*storage.KnowledgeObject, []registrysync.SourceResult, error) {
	urls := make([]string, 0, len(s.Cfg.Registries))
	for _, r := range s.Cfg.Registries {
		if r.URL != "" {
			urls = append(urls, r.URL)
		}
	}

	if len(urls) == 0 {
		return nil, nil, nil
	}

	client := registrysync.NewBookmarkSearchClient(timeout).WithCredentials(s.registryAuth)
	raw := registrysync.ScatterGather(ctx, client, urls, query)
	merged := registrysync.MergeResults(raw)
	return merged, raw, nil
}

// RecordMeteringEvent records a metering event for a paid registry access.
// registryName is the human-readable registry name (from config.RegistryConfig.Name).
// If the store call fails the error is returned; quota enforcement is advisory.
func (s *Service) RecordMeteringEvent(
	ctx context.Context,
	registryName string,
	eventType storage.MeteringEventType,
	namespace string,
) error {
	event := &storage.MeteringEvent{
		ID:           uuid.New().String(),
		RegistryName: registryName,
		EventType:    eventType,
		Namespace:    namespace,
		Count:        1,
		OccurredAt:   time.Now().UTC(),
	}
	return s.Store(ctx).Metering().Record(ctx, event)
}

// RegistryUsageSummary returns aggregated metering counts per event type for
// the given registry in the current billing period. periodStart == zero means
// all-time.
func (s *Service) RegistryUsageSummary(
	ctx context.Context,
	registryName string,
	periodStart time.Time,
) ([]*storage.MeteringAggregate, error) {
	f := storage.MeteringFilter{
		RegistryName: registryName,
		After:        periodStart,
	}
	return s.Store(ctx).Metering().Aggregate(ctx, f)
}

// AllRegistriesUsageSummary returns aggregated metering counts for all registries.
func (s *Service) AllRegistriesUsageSummary(
	ctx context.Context,
	periodStart time.Time,
) ([]*storage.MeteringAggregate, error) {
	f := storage.MeteringFilter{After: periodStart}
	return s.Store(ctx).Metering().Aggregate(ctx, f)
}

func (s *Service) parsePipelineSteps(stepsJSON string) ([]storage.StepRef, error) {
	var steps []map[string]any
	if err := json.Unmarshal([]byte(stepsJSON), &steps); err != nil {
		return nil, err
	}

	// nil when no entry names a step: the pipeline stores steps as null.
	var result []storage.StepRef //nolint:prealloc // see above; preallocating would store []
	for _, step := range steps {
		name, ok := step["name"].(string)
		if !ok {
			name, ok = step["type"].(string)
			if !ok {
				continue
			}
		}
		config, _ := step["config"].(map[string]any)
		result = append(result, storage.StepRef{
			Name:   name,
			Config: config,
		})
	}

	return result, nil
}

// tagRankPool is how many full-text hits are read before tiering by tags
// matched, when the caller's limit is smaller: a hit that matches more of
// the listed tags must surface even if relevance alone ranks it lower.
const tagRankPool = 200

// tagsMatched counts the selected tags of f obj carries.
func tagsMatched(f tagfilter.Filter, obj *storage.KnowledgeObject) int {
	labels := make([]string, len(obj.Tags))
	for i, t := range obj.Tags {
		labels[i] = t.Label
	}
	return f.Matched(labels)
}

// tierByTags orders objs by tags matched, most first, keeping the
// incoming (relevance) order within a count. It is a tier key, not a score
// bonus: relevance scores stay as they are. A no-op unless the count can
// differ (f.Ranks). match, when set, is the full-text reading that found
// each object: it orders before the tags.
func tierByTags(objs []*storage.KnowledgeObject, f tagfilter.Filter, match map[string]storage.FTSMatch) {
	if !f.Ranks() {
		return
	}
	n := make(map[string]int, len(objs))
	for _, o := range objs {
		n[o.ID] = tagsMatched(f, o)
	}
	slices.SortStableFunc(objs, func(a, b *storage.KnowledgeObject) int {
		return cmp.Or(cmp.Compare(match[a.ID], match[b.ID]), n[b.ID]-n[a.ID])
	})
}

// ftsTiered runs the full-text leg (ftsAll) for filter and tiers the hits by
// tags matched: the pool is read in relevance order, widened past the limit
// when the count can reorder it, then cut to the limit.
func (s *Service) ftsTiered(ctx context.Context, query string, filter storage.ObjectFilter) ([]*storage.KnowledgeObject, error) {
	return tieredByTags(ctx, query, filter, s.ftsAll)
}

// tieredByTags reads query through read and tiers the hits as ftsTiered
// does.
func tieredByTags(ctx context.Context, query string, filter storage.ObjectFilter,
	read func(context.Context, string, storage.ObjectFilter) (ftsHits, error),
) ([]*storage.KnowledgeObject, error) {
	search := filter
	if filter.Tags.Ranks() && filter.Limit > 0 {
		search.Limit = max(filter.Limit, tagRankPool)
	}
	hits, err := read(ctx, query, search)
	if err != nil {
		return nil, err
	}
	objs := hits.objs
	tierByTags(objs, filter.Tags, hits.match)
	if filter.Limit > 0 && len(objs) > filter.Limit {
		objs = objs[:filter.Limit]
	}
	return objs, nil
}

// isHTTPURL reports whether s is, after trimming, an http:// or
// https:// URL with a host. Prose that merely starts with "http" is not.
func isHTTPURL(s string) bool {
	u, err := url.Parse(strings.TrimSpace(s))
	return err == nil && (u.Scheme == schemeHTTP || u.Scheme == schemeHTTPS) && u.Host != ""
}
