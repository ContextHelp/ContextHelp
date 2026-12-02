package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"hop.top/kit/go/runtime/domain"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/steps"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// ErrProtectedPipeline is returned by CreatePipeline for a name a built-in
// pipeline owns: a registered pipeline's exact name, or anything in text.*.
var ErrProtectedPipeline = errors.New("protected pipeline name")

// ErrStepValidationUnavailable is returned by CreatePipeline when the
// pipeline names steps but the service has no built-in step predicate
// (WithReservedStepNames), so it cannot tell a built-in from a typo.
// Validation fails closed rather than accept unknown steps.
var ErrStepValidationUnavailable = errors.New("step validation unavailable: no built-in step predicate configured")

// ErrInstalledStepScope is returned by CreatePipeline when the caller
// lacks the scope that installing a step takes (admin:steps) and the
// pipeline names an installed step: a stored pipeline runs that step's
// code, so naming it is as privileged as installing it.
var ErrInstalledStepScope = errors.New("insufficient scope for installed steps")

// builtinPipelineNamespace is the namespace the built-in text pipelines
// own whether or not they are registered in this process.
const builtinPipelineNamespace = "text"

// protectedPipelineName reports whether name is a registered pipeline or
// in the text.* namespace the built-in text pipelines own. Other names in
// a built-in's namespace (doc.legal beside doc.*) stay open to users.
func (s *Service) protectedPipelineName(name string) bool {
	if strings.HasPrefix(name, builtinPipelineNamespace+".") {
		return true
	}
	if s.Pipes == nil {
		return false
	}
	// A stored pipeline is not protected: its name is taken (a conflict),
	// not reserved.
	return pipeline.IsBuiltin(s.Pipes, name)
}

// installedSteps are the names in steps that are not built in: the steps
// a stored pipeline runs out of process. Without the built-in predicate
// (WithReservedStepNames) no name can be told from a typo, so none are
// reported.
func (s *Service) installedSteps(refs []storage.StepRef) []string {
	if s.Installer == nil || s.Installer.Reserved == nil {
		return nil
	}
	var out []string
	for _, st := range refs {
		if !s.Installer.Reserved(st.Name) {
			out = append(out, st.Name)
		}
	}
	return out
}

// requireInstalledStepScope refuses a caller that holds no admin:steps
// when the pipeline names installed steps. A context with no
// authenticated principal (the CLI against its own store, a private
// instance) is the operator and passes, as for every other admin route.
func requireInstalledStepScope(ctx context.Context, installed []string) error {
	if len(installed) == 0 {
		return nil
	}
	p, ok := authn.FromContext(ctx)
	if !ok || p.HasScope(authn.ScopeAdminSteps) {
		return nil
	}
	return fmt.Errorf("%w: pipeline names installed step(s) %s; requires scope %s",
		ErrInstalledStepScope, strings.Join(installed, ", "), authn.ScopeAdminSteps)
}

// validatePipelineCreate checks a new pipeline before it is persisted:
// protected names, step names (built-in or installed) and the sandbox.
// Duplicate names are the repository's unique constraint, surfaced as
// domain.ErrConflict.
func (s *Service) validatePipelineCreate(ctx context.Context, p *storage.Pipeline) error {
	if strings.TrimSpace(p.Name) == "" {
		return fmt.Errorf("%w: pipeline name is required", domain.ErrValidation)
	}
	if strings.Contains(p.Name, "@") {
		return fmt.Errorf("%w: pipeline name %q: \"@\" is reserved for versions (name@vN)", domain.ErrValidation, p.Name)
	}
	if s.protectedPipelineName(p.Name) {
		return fmt.Errorf("%w: names starting with %q and built-in pipeline names are protected: %q",
			ErrProtectedPipeline, builtinPipelineNamespace+".", p.Name)
	}
	// Reserved is the built-in step predicate (WithReservedStepNames);
	// without it a built-in cannot be told from a typo, so refuse.
	if len(p.Steps) > 0 && s.Installer.Reserved == nil {
		return ErrStepValidationUnavailable
	}
	unknown := make([]string, 0, len(p.Steps))
	for _, st := range p.Steps {
		if s.Installer.Reserved(st.Name) {
			continue
		}
		if rs, err := s.Store(ctx).Steps().Get(ctx, st.Name); err == nil && rs != nil {
			continue
		}
		unknown = append(unknown, st.Name)
	}
	if len(unknown) > 0 {
		return fmt.Errorf("%w: step %s is not registered (dpkms pipeline step list)",
			domain.ErrValidation, strings.Join(unknown, ", "))
	}
	if err := requireInstalledStepScope(ctx, s.installedSteps(p.Steps)); err != nil {
		return err
	}
	for _, st := range p.Steps {
		if s.Installer.Reserved(st.Name) && len(st.Config) > 0 {
			return fmt.Errorf("%w: step %q is built in; config applies to installed steps only", domain.ErrValidation, st.Name)
		}
	}
	if err := validateSandbox(p.Sandbox); err != nil {
		return err
	}
	return s.validateInstalledSteps(ctx, p)
}

// validateInstalledSteps builds each installed step of p the way the
// worker will (steps.StoredStepInsert, Catalog.Step), so a pipeline that
// could never run is refused here: a config that fails the step's
// config_schema, container isolation without a container_image, a sandbox
// the step cannot be held to.
func (s *Service) validateInstalledSteps(ctx context.Context, p *storage.Pipeline) error {
	installed := s.installedSteps(p.Steps)
	if len(installed) == 0 {
		return nil
	}
	list, _, err := s.Store(ctx).Steps().List(ctx, "")
	if err != nil {
		return fmt.Errorf("list installed steps: %w", err)
	}
	catalog := steps.NewCatalog(list, steps.DefaultRunners())
	for _, ref := range p.Steps {
		if !slices.Contains(installed, ref.Name) {
			continue
		}
		ins, err := steps.StoredStepInsert(p.Sandbox, ref)
		if err != nil {
			return fmt.Errorf("%w: step %q: %w", domain.ErrValidation, ref.Name, err)
		}
		if _, err := catalog.Step(p.Name, ins); err != nil {
			return fmt.Errorf("%w: %w", domain.ErrValidation, err)
		}
	}
	return nil
}

// validateSandbox checks a pipeline's sandbox: a supported isolation level,
// parseable resource limits, and no network access.
func validateSandbox(sb *storage.SandboxConfig) error {
	if sb == nil {
		return nil
	}
	switch sb.IsolationLevel {
	case "", "process", "container":
	default:
		return fmt.Errorf("%w: sandbox.isolation_level %q: want process or container", domain.ErrValidation, sb.IsolationLevel)
	}
	if sb.Enabled && sb.Network {
		return fmt.Errorf("%w: sandbox.network: network access is not allowed in a sandboxed pipeline", domain.ErrValidation)
	}
	if rl := sb.ResourceLimits; rl != nil {
		if err := steps.ValidateResources(storage.StepResources{MaxMemory: rl.MaxMemory, MaxCPU: rl.MaxCPU, Timeout: rl.Timeout}); err != nil {
			return fmt.Errorf("%w: sandbox.resource_limits: %w", domain.ErrValidation, err)
		}
	}
	return nil
}
