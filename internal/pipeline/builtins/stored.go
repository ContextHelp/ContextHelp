package builtins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/steps"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// storedLookupTimeout bounds one store read made on behalf of a registry
// lookup, which carries no context of its own.
const storedLookupTimeout = 10 * time.Second

// PipelineSource is where user-defined (stored) pipelines come from: the
// pipelines store in a daemon or CLI, a job's own request in a pod.
type PipelineSource interface {
	// Get returns the stored pipeline name; a missing one is an error.
	Get(ctx context.Context, name string) (*storage.Pipeline, error)
	// List returns every stored pipeline, archived ones included.
	List(ctx context.Context) ([]*storage.Pipeline, error)
}

// StoreSource reads stored pipelines from the pipelines store.
func StoreSource(store storage.PipelineStore) PipelineSource { return storeSource{store} }

type storeSource struct{ store storage.PipelineStore }

func (s storeSource) Get(ctx context.Context, name string) (*storage.Pipeline, error) {
	return s.store.Get(ctx, name)
}

func (s storeSource) List(ctx context.Context) ([]*storage.Pipeline, error) {
	out, _, err := s.store.List(ctx, storage.PipelineFilter{IncludeArchived: true})
	return out, err
}

// DefinitionSource serves fixed definitions: a pod builds the stored
// pipeline its job request carries, with no store to read.
func DefinitionSource(defs []storage.Pipeline) PipelineSource {
	m := make(map[string]*storage.Pipeline, len(defs))
	for i := range defs {
		m[defs[i].Name] = &defs[i]
	}
	return definitionSource(m)
}

type definitionSource map[string]*storage.Pipeline

func (d definitionSource) Get(_ context.Context, name string) (*storage.Pipeline, error) {
	if p, ok := d[name]; ok {
		return p, nil
	}
	return nil, fmt.Errorf("pipeline %q not found", name)
}

func (d definitionSource) List(context.Context) ([]*storage.Pipeline, error) {
	out := make([]*storage.Pipeline, 0, len(d))
	for _, p := range d {
		out = append(out, p)
	}
	return out, nil
}

// WithStored extends base with the stored pipelines of src. A name base
// registers (a built-in) always resolves to base, so a stored pipeline
// never shadows a built-in, and one that a later built-in takes the name
// of stops resolving (Shadowed lists them). A stored pipeline resolves
// when it is not archived and builds: its steps are built in or
// installed (opts.External), built through the same path as a built-in's
// with its own derivation signature. A miss is read from src on every
// lookup, so a pipeline created, changed, archived or deleted by any
// process takes effect on the next lookup in every other one; a built
// pipeline is reused until its definition changes.
func WithStored(base pipeline.Registry, src PipelineSource, opts BuildOpts) pipeline.Registry {
	return &storedRegistry{Registry: base, src: src, opts: opts, cache: map[string]cachedPipeline{}}
}

type cachedPipeline struct {
	fingerprint string
	p           *pipeline.Pipeline
}

type storedRegistry struct {
	pipeline.Registry
	src  PipelineSource
	opts BuildOpts

	mu    sync.Mutex
	cache map[string]cachedPipeline
}

// IsBuiltin reports whether name is registered in the base registry.
func (r *storedRegistry) IsBuiltin(name string) bool {
	return pipeline.IsBuiltin(r.Registry, name)
}

func (r *storedRegistry) Get(name string) (*pipeline.Pipeline, error) {
	p, baseErr := r.Registry.Get(name)
	if baseErr == nil {
		return p, nil
	}
	bare, version, ok := pipeline.ParseVersionedName(name)
	if !ok || version != 0 {
		return nil, baseErr
	}
	if _, unavailable := pipeline.UnavailableReason(r.Registry, bare); unavailable {
		// A built-in left out for a missing provider keeps its reason.
		return nil, baseErr
	}
	ctx, cancel := context.WithTimeout(context.Background(), storedLookupTimeout)
	defer cancel()
	def, err := r.src.Get(ctx, bare)
	if err != nil || def == nil || def.Archived {
		r.evict(bare)
		return nil, baseErr
	}
	return r.build(def)
}

// evict drops the cached pipeline of a name that no longer resolves
// (deleted, archived), so the cache holds only live definitions.
func (r *storedRegistry) evict(name string) {
	r.mu.Lock()
	delete(r.cache, name)
	r.mu.Unlock()
}

// build is the pipeline def defines, reused while def is unchanged.
func (r *storedRegistry) build(def *storage.Pipeline) (*pipeline.Pipeline, error) {
	fp := fingerprint(def)
	r.mu.Lock()
	c, ok := r.cache[def.Name]
	r.mu.Unlock()
	if ok && c.fingerprint == fp {
		return c.p, nil
	}
	p, err := BuildStored(def, r.opts)
	if err != nil {
		// A definition that does not build will not build on retry: the
		// job that needs it fails once, not after its retries.
		return nil, pipeline.Permanent(err)
	}
	r.mu.Lock()
	r.cache[def.Name] = cachedPipeline{fingerprint: fp, p: p}
	r.mu.Unlock()
	return p, nil
}

// fingerprint identifies a stored definition: its update time and its
// steps and sandbox, since two updates inside one stored second share a
// time.
func fingerprint(def *storage.Pipeline) string {
	b, _ := json.Marshal(struct {
		Steps   []storage.StepRef
		Sandbox *storage.SandboxConfig
	}{def.Steps, def.Sandbox})
	return def.UpdatedAt.UTC().Format(time.RFC3339Nano) + string(b)
}

// storedDefs lists the stored pipelines that are live: not archived and
// not shadowed by a registered built-in.
func (r *storedRegistry) storedDefs() []*storage.Pipeline {
	ctx, cancel := context.WithTimeout(context.Background(), storedLookupTimeout)
	defer cancel()
	all, err := r.src.List(ctx)
	if err != nil {
		slog.Warn("pipelines: stored pipelines not listed", "err", err)
		return nil
	}
	var out []*storage.Pipeline
	for _, d := range all {
		if d.Archived || r.IsBuiltin(d.Name) {
			continue
		}
		out = append(out, d)
	}
	return out
}

func (r *storedRegistry) List() []string {
	names := r.Registry.List()
	for _, d := range r.storedDefs() {
		names = append(names, d.Name)
	}
	sort.Strings(names)
	return names
}

// Shadowed lists the stored pipelines that do not resolve because a
// built-in has the name, sorted.
func (r *storedRegistry) Shadowed() []string {
	ctx, cancel := context.WithTimeout(context.Background(), storedLookupTimeout)
	defer cancel()
	all, err := r.src.List(ctx)
	if err != nil {
		return nil
	}
	var out []string
	for _, d := range all {
		if r.IsBuiltin(d.Name) {
			out = append(out, d.Name)
		}
	}
	sort.Strings(out)
	return out
}

// Baselines adds the stored pipelines' baseline signatures to the base's.
func (r *storedRegistry) Baselines() map[string]string {
	out := map[string]string{}
	for k, v := range pipeline.Baselines(r.Registry) {
		out[k] = v
	}
	for _, d := range r.storedDefs() {
		if p, err := r.build(d); err == nil && p.BaselineSignature != "" {
			out[d.Name] = p.BaselineSignature
		}
	}
	return out
}

// BaselineEntries forwards the base's: a stored pipeline carries its own.
func (r *storedRegistry) BaselineEntries() map[string][]string {
	out := map[string][]string{}
	if b, ok := r.Registry.(interface{ BaselineEntries() map[string][]string }); ok {
		for k, v := range b.BaselineEntries() {
			out[k] = v
		}
	}
	return out
}

// Unavailable forwards the base's record of built-ins left out.
func (r *storedRegistry) Unavailable(name string) (string, bool) {
	return pipeline.UnavailableReason(r.Registry, name)
}

// SetUnavailable forwards to the base.
func (r *storedRegistry) SetUnavailable(name, reason string) {
	pipeline.MarkUnavailable(r.Registry, name, reason)
}

// Definition is the live stored pipeline name defines in r: not archived,
// not shadowed by a built-in. It reports false for a built-in, a missing
// pipeline, or a registry without stored pipelines.
func (r *storedRegistry) Definition(name string) (*storage.Pipeline, bool) {
	if bare, version, ok := pipeline.ParseVersionedName(name); ok && version == 0 {
		name = bare
	} else {
		return nil, false
	}
	if r.IsBuiltin(name) {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), storedLookupTimeout)
	defer cancel()
	def, err := r.src.Get(ctx, name)
	if err != nil || def == nil || def.Archived {
		r.evict(name)
		return nil, false
	}
	return def, true
}

// StoredDefinition is the live stored definition of pipeline name in r
// (see Definition), for a job to carry to a pod.
func StoredDefinition(r pipeline.Registry, name string) (*storage.Pipeline, bool) {
	if s, ok := r.(interface {
		Definition(string) (*storage.Pipeline, bool)
	}); ok {
		return s.Definition(name)
	}
	return nil, false
}

// ShadowedPipelines lists the stored pipelines of r that a built-in's
// name hides; empty for a registry without stored pipelines.
func ShadowedPipelines(r pipeline.Registry) []string {
	if s, ok := r.(interface{ Shadowed() []string }); ok {
		return s.Shadowed()
	}
	return nil
}

// ErrStepNotInstalled is returned when a stored pipeline names a step
// that is neither built in nor installed where the pipeline is built.
var ErrStepNotInstalled = errors.New("step is not installed")

// BuildStored builds the pipeline a stored definition defines. Its steps
// are built-in or installed steps (opts.External); the policy injections
// (dedup, class rules) apply as for a built-in, and the signature covers
// the definition's own steps, so editing them changes it.
//
// An installed step runs with the defaults of a step inserted through
// pipelines.overrides.<p>.insert_steps: isolation and limits from its
// own manifest, on_error "fail". The definition's step config goes to
// the step. An enabled sandbox tightens it (steps.StoredStepInsert):
// container isolation, no network, and the stricter of the manifest's and
// the sandbox's memory, CPU and timeout.
func BuildStored(def *storage.Pipeline, opts BuildOpts) (*pipeline.Pipeline, error) {
	names := make([]string, len(def.Steps))
	for i, st := range def.Steps {
		names[i] = st.Name
	}
	specs, err := definitionSpecs(def.Name, Def{Description: def.Description, Steps: names}, opts.Duplicates, opts.Access, config.PipelineOverride{}, false)
	if err != nil {
		return nil, err
	}
	// definitionSpecs places injected steps among the definition's own;
	// walk the definition's steps in order to attach their config.
	next := 0
	for i := range specs {
		if specs[i].injected {
			continue
		}
		st := def.Steps[next]
		next++
		if IsStepName(st.Name) {
			if len(st.Config) > 0 {
				return nil, fmt.Errorf("pipeline %q: step %q is built in; config applies to installed steps only", def.Name, st.Name)
			}
			continue
		}
		if opts.External == nil || !opts.External.Has(st.Name) {
			return nil, fmt.Errorf("pipeline %q: %w: %q (dpkms pipeline step list)", def.Name, ErrStepNotInstalled, st.Name)
		}
		ins, err := steps.StoredStepInsert(def.Sandbox, st)
		if err != nil {
			return nil, fmt.Errorf("pipeline %q: %w", def.Name, err)
		}
		specs[i].insert = &ins
	}
	if opts.Factory != nil {
		opts.resolved = opts.Factory.Resolve()
	}
	return buildPipelineSpecs(def.Name, Def{Description: def.Description, Steps: names}, specs, opts, CapabilitiesFromOpts(opts), false)
}
