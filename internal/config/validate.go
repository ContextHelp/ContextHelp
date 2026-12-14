package config

import (
	"errors"
	"fmt"
	"maps"
	"net"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/providers/netloc"
)

// ValidationError is a single field-level validation failure.
type ValidationError struct {
	Field   string
	Message string
}

func (e ValidationError) Error() string {
	return fmt.Sprintf("%s: %s", e.Field, e.Message)
}

// Validate is the full config validator: it checks every section and
// returns one field-level error per problem, never stopping at the
// first. `ctxt config validate` and `ctxt config doctor` both report
// its result. Checks that must hold for any command to run (endpoint
// URLs, UI session bounds, allowed hosts) run at load time instead.
func Validate(c *Config) []ValidationError {
	var errs []ValidationError

	switch c.Storage.Type {
	case "", "sqlite", "postgres":
		// valid
	default:
		errs = append(errs, ValidationError{Field: "storage.type", Message: fmt.Sprintf("unknown storage type %q", c.Storage.Type)})
	}

	if c.Server.URL != "" {
		errs = append(errs, ValidationError{Field: "server.url", Message: "no longer supported: use server.urls"})
	}
	errs = append(errs, validateServerPorts(&c.Server)...)
	if _, err := c.Tags.Joiners(); err != nil {
		errs = append(errs, ValidationError{Field: "tags.joiner", Message: err.Error()})
	}
	errs = append(errs, validateBlob(c.Storage.Blob, "storage.blob")...)
	errs = append(errs, c.Storage.ValidateEncryption()...)
	errs = append(errs, validateAccess(c)...)
	errs = append(errs, validateAuth(c)...)
	errs = append(errs, validateTopics(c)...)
	errs = append(errs, validateQuotas(c)...)
	errs = append(errs, validateDuplicates(c.Duplicates)...)
	errs = append(errs, validateGitHub(c.GitHub)...)
	errs = append(errs, ValidateProviders(c.Providers)...)
	errs = append(errs, c.Pipelines.Validate()...)
	errs = append(errs, validateCallTimeoutsVsStale(c)...)
	errs = append(errs, validateFederations(c.Federations)...)
	if n := c.Federation.MaxRequestBytes; n != 0 && n < MinFederationMaxRequestBytes {
		errs = append(errs, ValidationError{Field: "federation.max_request_bytes", Message: fmt.Sprintf(
			"must be ≥%d (the objects a pusher sends per request) or 0 for the default; got %d",
			MinFederationMaxRequestBytes, n)})
	}
	errs = append(errs, validateFederationPull(c.Federation.Pull)...)
	errs = append(errs, validateEnvRefs(c)...)
	if err := c.Embeddings.Validate(); err != nil {
		var ve ValidationError
		if errors.As(err, &ve) {
			errs = append(errs, ve)
		}
	}
	errs = append(errs, validateRegistryAuth(c)...)
	errs = append(errs, c.Sharing.Validate()...)
	errs = append(errs, c.Approvals.Validate()...)
	errs = append(errs, c.Steward.Validate()...)
	errs = append(errs, c.Daemon.Validate()...)
	if _, err := c.Fetch.Policy(); err != nil {
		field, msg, _ := strings.Cut(err.Error(), ": ")
		errs = append(errs, ValidationError{Field: field, Message: msg})
	}
	if err := c.Fetch.validateMaxResponseBytes(); err != nil {
		field, msg, _ := strings.Cut(err.Error(), ": ")
		errs = append(errs, ValidationError{Field: field, Message: msg})
	}

	if c.Jobs.PollInterval != 0 && c.Jobs.PollInterval < 50*time.Millisecond {
		errs = append(errs, ValidationError{Field: "jobs.poll_interval", Message: fmt.Sprintf("must be ≥50ms, got %s", c.Jobs.PollInterval)})
	}
	errs = append(errs, c.Jobs.ValidateExecutor()...)
	if c.Upgrade.Rederive.Pause < 0 {
		errs = append(errs, ValidationError{Field: "upgrade.rederive.pause", Message: fmt.Sprintf("must not be negative, got %s", c.Upgrade.Rederive.Pause)})
	}

	for _, name := range slices.Sorted(maps.Keys(c.Profile.Profiles)) {
		if err := ValidateProfileName(name); err != nil {
			errs = append(errs, ValidationError{Field: fmt.Sprintf("profile.profiles[%q]", name), Message: err.Error()})
		}
	}

	nsRe := regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)
	for i, ns := range c.Conventions.AllowedMentionNamespaces {
		if !nsRe.MatchString(ns) {
			errs = append(errs, ValidationError{Field: fmt.Sprintf("conventions.allowed_mention_namespaces[%d]", i), Message: fmt.Sprintf("invalid namespace %q (must match [a-z][a-z0-9_-]*)", ns)})
		}
	}

	errs = append(errs, validateSecretsBackend(c.Secrets.Backend)...)

	return errs
}

// validateServerPorts checks each explicitly set listener port lies in
// the unprivileged range; 0 means "use the default".
func validateServerPorts(s *ServerConfig) []ValidationError {
	var errs []ValidationError
	for _, p := range []struct {
		field string
		port  int
	}{
		{"server.port", s.Port},
		{"server.grpc_port", s.GRPCPort},
		{"server.cookie_bridge_port", s.CookieBridgePort},
	} {
		if p.port != 0 && (p.port < 1024 || p.port > 65535) {
			errs = append(errs, ValidationError{Field: p.field, Message: fmt.Sprintf("must be 1024–65535, got %d", p.port)})
		}
	}
	if s.MaxAnalyzeBytes < 0 {
		errs = append(errs, ValidationError{Field: "server.max_analyze_bytes", Message: fmt.Sprintf("must be 0 (unlimited) or positive, got %d", s.MaxAnalyzeBytes)})
	}
	return errs
}

// validateSecretsBackend accepts kit's canonical secrets backend names
// and their deprecated aliases.
func validateSecretsBackend(backend string) []ValidationError {
	switch backend {
	case "", "env",
		// kit canonical names (preferred)
		"keyring", "agefile", "onepassword", "ghsecrets",
		// deprecated aliases (still accepted; emit deprecation warning at runtime)
		"keychain", "age-file", "1password", "gh-secrets":
		return nil
	default:
		return []ValidationError{{Field: "secrets.backend", Message: fmt.Sprintf("unknown backend %q; must be one of env, keyring, agefile, onepassword, ghsecrets", backend)}}
	}
}

// validateAccess enforces the server.access class rules:
//
//   - the class must be one of private | protected | public (empty = unset,
//     resolved to private by EffectiveAccess);
//   - an explicit access: private combined with server.public / --public is
//     a hard error (the two contradict each other);
//   - server.bind is loopback or all (empty = by access class), and all
//     needs a protected or public instance.
//
// Whether a non-private instance holds a credential is a question for
// its database, not its config: dpkms serve refuses to start without an
// active owner credential (ADR-079 §4).
func validateAccess(c *Config) []ValidationError {
	var errs []ValidationError

	switch c.Server.Access {
	case "", AccessPrivate, AccessProtected, AccessPublic:
		// valid
	default:
		errs = append(errs, ValidationError{
			Field:   "server.access",
			Message: fmt.Sprintf("unknown access class %q; must be one of %s, %s, %s", c.Server.Access, AccessPrivate, AccessProtected, AccessPublic),
		})
		return errs // effective-access rules below assume a valid class
	}

	if c.Server.Access == AccessPrivate && c.Server.Public {
		errs = append(errs, ValidationError{
			Field:   "server.public",
			Message: "conflicts with server.access: private — drop server.public / --public, or set access: protected|public",
		})
	}

	var bindErr ValidationError
	if errors.As(CheckBind(c.Server.Bind, c.Server.EffectiveAccess()), &bindErr) {
		errs = append(errs, bindErr)
	}

	return errs
}

// CheckBind checks bind mode bind (server.bind; empty = by access
// class) against access, an effective access class: the mode must be
// loopback or all, and all needs a protected or public instance. Config
// validation and dpkms serve, against the class it resolved with
// --public and --bind applied, both call it. A refusal is a
// ValidationError.
func CheckBind(bind, access string) error {
	switch bind {
	case "", BindLoopback:
		return nil
	case BindAll:
		if access == AccessPrivate {
			return ValidationError{
				Field:   "server.bind",
				Message: "all needs server.access: protected or public; a private instance has no inbound auth",
			}
		}
		return nil
	default:
		return ValidationError{
			Field:   "server.bind",
			Message: fmt.Sprintf("unknown bind mode %q; must be %s or %s", bind, BindLoopback, BindAll),
		}
	}
}

// URL schemes server.public_url accepts.
const (
	schemeHTTP  = "http"
	schemeHTTPS = "https"
)

// keyHashRe is the only form server.auth.keys[].hash takes: sha256:
// and 64 lowercase hex digits.
var keyHashRe = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// keyPlaceholder marks the hashes docker/dpkms-auth.example.yaml ships.
const keyPlaceholder = "REPLACE_ME"

// validateAuth checks server.auth on every instance, so a private one
// that will be promoted gets its errors early: the method and sign-in
// lists hold known names without repeats and api_key is listed; every
// declared key is a hash with a principal, known roles and a parsable
// expiry; and a non-private instance whose sign-in list builds links
// names server.public_url, an absolute http(s) URL.
func validateAuth(c *Config) []ValidationError {
	var errs []ValidationError
	a := c.Server.Auth

	errs = append(errs, validateNameList("server.auth.methods", a.EffectiveMethods(), AuthMethods, ReservedAuthMethods)...)
	if !slices.Contains(a.EffectiveMethods(), AuthMethodAPIKey) {
		errs = append(errs, ValidationError{Field: "server.auth.methods", Message: fmt.Sprintf(
			"%s is required: it is how the CLI, agents and dpkms auth key create reach the instance", AuthMethodAPIKey)})
	}
	errs = append(errs, validateNameList("server.auth.sign_in", a.EffectiveSignIn(), AuthSignIns, ReservedAuthSignIns)...)

	for i, k := range a.Keys {
		field := fmt.Sprintf("server.auth.keys[%d]", i)
		switch {
		case strings.Contains(strings.ToUpper(k.Hash), keyPlaceholder):
			errs = append(errs, ValidationError{Field: field + ".hash", Message: fmt.Sprintf(
				"hash is the example placeholder (contains %s); create a key with dpkms auth key create and put its sha256 here", keyPlaceholder)})
		case !keyHashRe.MatchString(k.Hash):
			errs = append(errs, ValidationError{Field: field + ".hash", Message: "must be sha256:<64 hex digits> of the key, never the key itself: printf %s \"$KEY\" | sha256sum"})
		}
		if strings.TrimSpace(k.Principal) == "" {
			errs = append(errs, ValidationError{Field: field + ".principal", Message: "principal is required (owner, or a prn_ id)"})
		}
		for _, r := range k.Roles {
			if !slices.Contains(AuthRoles, r) {
				errs = append(errs, ValidationError{Field: field + ".roles", Message: fmt.Sprintf(
					"unknown role %q; must be one of %s", r, strings.Join(AuthRoles, ", "))})
			}
		}
		if _, err := k.ExpiresAt(); err != nil {
			errs = append(errs, ValidationError{Field: field + ".expires", Message: err.Error()})
		}
	}

	if c.Server.EffectiveAccess() != AccessPrivate && a.NeedsPublicURL() {
		errs = append(errs, validatePublicURL(c.Server.PublicURL)...)
	}
	return errs
}

// validateNameList reports unknown, reserved and repeated names in a
// server.auth list.
func validateNameList(field string, got, known, reserved []string) []ValidationError {
	var errs []ValidationError
	seen := map[string]bool{}
	for _, name := range got {
		switch {
		case seen[name]:
			errs = append(errs, ValidationError{Field: field, Message: fmt.Sprintf("%q is listed twice", name)})
		case slices.Contains(reserved, name):
			errs = append(errs, ValidationError{Field: field, Message: fmt.Sprintf(
				"%q is reserved but not yet implemented; valid: %s", name, strings.Join(known, ", "))})
		case !slices.Contains(known, name):
			errs = append(errs, ValidationError{Field: field, Message: fmt.Sprintf(
				"unknown entry %q; valid: %s", name, strings.Join(known, ", "))})
		}
		seen[name] = true
	}
	return errs
}

// validatePublicURL requires server.public_url on an instance that
// mints links: an absolute http or https URL with a host and nothing
// after the path.
func validatePublicURL(raw string) []ValidationError {
	const field = "server.public_url"
	if strings.TrimSpace(raw) == "" {
		return []ValidationError{{Field: field, Message: "required when server.auth.sign_in lists invite or link (the default): " +
			"the URL people open this instance at, e.g. https://dpkms.example.com; or set sign_in: [] to mint no links"}}
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != schemeHTTP && u.Scheme != schemeHTTPS) || u.Host == "" {
		return []ValidationError{{Field: field, Message: fmt.Sprintf("%q must be an absolute http or https URL with a host", raw)}}
	}
	if u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return []ValidationError{{Field: field, Message: fmt.Sprintf("%q must carry no query, fragment or credentials: it is the base of every link", raw)}}
	}
	return nil
}

// validateQuotas enforces server.quotas entry rules: a named principal,
// a known metered event type, and coherent thresholds. Event names
// mirror the metering vocabulary (entity_resolve | content_pull |
// taxonomy_sync) without importing the storage layer.
func validateQuotas(c *Config) []ValidationError {
	var errs []ValidationError
	for i, q := range c.Server.Quotas {
		if q.Principal == "" {
			errs = append(errs, ValidationError{
				Field:   fmt.Sprintf("server.quotas[%d].principal", i),
				Message: "principal is required",
			})
		}
		switch q.Event {
		case "entity_resolve", "content_pull", "taxonomy_sync":
			// valid
		default:
			errs = append(errs, ValidationError{
				Field:   fmt.Sprintf("server.quotas[%d].event", i),
				Message: fmt.Sprintf("unknown event %q; must be one of entity_resolve, content_pull, taxonomy_sync", q.Event),
			})
		}
		if q.Limit < 0 {
			errs = append(errs, ValidationError{
				Field:   fmt.Sprintf("server.quotas[%d].limit", i),
				Message: fmt.Sprintf("must be ≥0 (0 = unlimited), got %d", q.Limit),
			})
		}
		if q.WarnAt < 0 {
			errs = append(errs, ValidationError{
				Field:   fmt.Sprintf("server.quotas[%d].warn_at", i),
				Message: fmt.Sprintf("must be ≥0, got %d", q.WarnAt),
			})
		} else if q.Limit > 0 && q.WarnAt > q.Limit {
			errs = append(errs, ValidationError{
				Field:   fmt.Sprintf("server.quotas[%d].warn_at", i),
				Message: fmt.Sprintf("must not exceed limit %d, got %d", q.Limit, q.WarnAt),
			})
		}
	}
	return errs
}

// headerNameRe matches an RFC 9110 field name (a token).
var headerNameRe = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$")

// validateRegistryAuth requires every registries[].auth.type to be a
// supported mechanism and header_name to be a valid header field name.
// An unknown type would otherwise surface only when a request fails.
func validateRegistryAuth(c *Config) []ValidationError {
	var errs []ValidationError
	for i, r := range c.Registries {
		if r.Auth.Type != "" && !r.Auth.Type.Known() {
			errs = append(errs, ValidationError{
				Field: fmt.Sprintf("registries[%d].auth.type", i),
				Message: fmt.Sprintf("unknown auth type %q; must be one of %s, %s, %s",
					r.Auth.Type, RegistryAuthBearer, RegistryAuthAPIKey, RegistryAuthOAuth2),
			})
		}
		if r.Auth.HeaderName != "" && !headerNameRe.MatchString(r.Auth.HeaderName) {
			errs = append(errs, ValidationError{
				Field:   fmt.Sprintf("registries[%d].auth.header_name", i),
				Message: fmt.Sprintf("invalid HTTP header name %q", r.Auth.HeaderName),
			})
		}
	}
	return errs
}

// ValidateAccess returns the access-class and inbound-auth
// misconfiguration for c, if any, as a single error. dpkms serve calls
// it (with the --public flag folded into Server.Public) so a
// protected/public instance with a broken server.auth refuses to start
// instead of silently exposing 0.0.0.0.
func (c *Config) ValidateAccess() error {
	errs := append(validateAccess(c), validateAuth(c)...)
	if len(errs) == 0 {
		return nil
	}
	msgs := make([]string, len(errs))
	for i, e := range errs {
		msgs[i] = e.Error()
	}
	return fmt.Errorf("config: %s", strings.Join(msgs, "; "))
}

// envRefMessage is the error for a config value written as ${VAR}.
const envRefMessage = "config does not expand ${VAR}; set the value literally, use the bound env var, or a second --config secrets file"

// validateEnvRefs rejects every string value written as an env-var
// reference. Neither this loader nor kit's expands one, so "${TOKEN}"
// would be used as the literal token.
func validateEnvRefs(c *Config) []ValidationError {
	var errs []ValidationError
	walkStrings(reflect.ValueOf(c), "", func(path, val string) {
		if isEnvRef(val) {
			errs = append(errs, ValidationError{Field: path, Message: envRefMessage})
		}
	})
	return errs
}

// blobBackends are the storage.blob.backend values the blob factory
// builds; empty selects local.
// blobBackendLocal is the storage.blob.backend that keeps blobs on the
// local filesystem; it is also the default when the backend is unset.
const blobBackendLocal = "local"

var blobBackends = []string{blobBackendLocal, "s3", "garage"}

// Validate checks storage.blob: a known backend, and the S3 fields the
// s3 and garage backends cannot start without. The blob factory calls
// it before building the store, so `config validate` and startup agree.
func (b BlobConfig) Validate() error {
	errs := validateBlob(b, "storage.blob")
	if len(errs) == 0 {
		return nil
	}
	joined := make([]error, len(errs))
	for i, e := range errs {
		joined[i] = e
	}
	return errors.Join(joined...)
}

// validateBlob checks the blob store config at field (storage.blob, or a
// federation target's blob).
func validateBlob(b BlobConfig, field string) []ValidationError {
	backend := b.Backend
	if backend == "" {
		backend = blobBackendLocal
	}
	if !slices.Contains(blobBackends, backend) {
		return []ValidationError{{
			Field:   field + ".backend",
			Message: fmt.Sprintf("unknown backend %q; must be one of %s", b.Backend, strings.Join(blobBackends, ", ")),
		}}
	}
	var errs []ValidationError
	if backend == "s3" || backend == "garage" {
		if b.S3.Bucket == "" {
			errs = append(errs, ValidationError{Field: field + ".s3.bucket", Message: fmt.Sprintf("required for the %s backend", backend)})
		}
	}
	if backend == "garage" && b.S3.Endpoint == "" {
		errs = append(errs, ValidationError{Field: field + ".s3.endpoint", Message: "required for the garage backend (e.g. http://localhost:3900)"})
	}
	return errs
}

// validateFederations checks federation entries for valid sync modes, required
// intervals, and duplicate names (which would cause ambiguous routing).
// Full topology-level cycle detection (A→B→A across remote configs) is deferred
// to Phase 2 when remote config discovery is available.
func validateFederations(feds []FederationEntry) []ValidationError {
	var errs []ValidationError
	seen := make(map[string]struct{}, len(feds))
	for i, f := range feds {
		field := fmt.Sprintf("federations[%d]", i)
		if f.Name == "" {
			errs = append(errs, ValidationError{Field: field + ".name", Message: "name must not be empty"})
		} else if _, dup := seen[f.Name]; dup {
			errs = append(errs, ValidationError{Field: field + ".name", Message: fmt.Sprintf("duplicate name %q (names must be unique)", f.Name)})
		} else {
			seen[f.Name] = struct{}{}
		}

		switch f.SyncMode {
		case "async", "inline":
			// valid
		case "bidirectional":
			errs = append(errs, ValidationError{Field: field + ".sync_mode", Message: "bidirectional sync mode is not yet implemented (Phase 3)"})
		default:
			errs = append(errs, ValidationError{Field: field + ".sync_mode", Message: fmt.Sprintf("must be \"async\" or \"inline\"; got %q", f.SyncMode)})
		}

		if f.SyncMode == "async" && f.Interval <= 0 {
			errs = append(errs, ValidationError{Field: field + ".interval", Message: "interval is required and must be >0 for async sync_mode"})
		}

		if f.Blob != nil {
			if isHTTPURL(f.URL) {
				errs = append(errs, ValidationError{Field: field + ".blob", Message: "only file targets take a blob store; an http(s) receiver stores pushed content in its own"})
			} else {
				errs = append(errs, validateBlob(*f.Blob, field+".blob")...)
			}
		}
	}
	return errs
}

// validateFederationPull checks federation.pull entries: a unique name,
// an http(s) publisher url, the viewer key and a pull interval.
func validateFederationPull(entries []FederationPullEntry) []ValidationError {
	var errs []ValidationError
	seen := make(map[string]struct{}, len(entries))
	for i, e := range entries {
		field := fmt.Sprintf("federation.pull[%d]", i)
		if e.Name == "" {
			errs = append(errs, ValidationError{Field: field + ".name", Message: "name must not be empty"})
		} else if _, dup := seen[e.Name]; dup {
			errs = append(errs, ValidationError{Field: field + ".name", Message: fmt.Sprintf("duplicate name %q (names must be unique)", e.Name)})
		} else {
			seen[e.Name] = struct{}{}
		}
		if !isHTTPURL(e.URL) {
			errs = append(errs, ValidationError{Field: field + ".url", Message: "must be an http(s) URL of the publisher instance"})
		}
		if e.Key == "" {
			errs = append(errs, ValidationError{Field: field + ".key", Message: "the person API key minted on the publisher is required"})
		}
		if e.Interval <= 0 {
			errs = append(errs, ValidationError{Field: field + ".interval", Message: "interval is required and must be >0"})
		}
		if e.PageSize < 0 {
			errs = append(errs, ValidationError{Field: field + ".page_size", Message: "must be >= 0 (0 = default)"})
		}
	}
	return errs
}

// isHTTPURL reports whether a federation url names a remote (http or
// https) target rather than a file one.
func isHTTPURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == schemeHTTP || u.Scheme == schemeHTTPS)
}

// rejectLegacyURL fails the load when the removed server.url key is set,
// in any layer. kit ignores unknown keys, so dropping it silently would
// send clients to the default endpoint.
func (s *ServerConfig) rejectLegacyURL() error {
	if s.URL == "" {
		return nil
	}
	return fmt.Errorf("config: server.url is no longer supported: use server.urls, e.g. `urls: [%s]`", s.URL)
}

// validateServerEndpoints checks the client-routing endpoints. Runs at load
// (not just on `config validate`): a malformed URL must fail loudly, never
// degrade into a silently unreachable instance.
func (c *Config) validateServerEndpoints() error {
	seen := make(map[string]int, len(c.Server.URLs))
	for i, ep := range c.Server.URLs {
		if err := validateEndpointURL(ep.URL); err != nil {
			return fmt.Errorf("config: server.urls[%d]: %w", i, err)
		}
		if ep.Name == "" {
			continue
		}
		if err := validateEndpointName(ep.Name); err != nil {
			return fmt.Errorf("config: server.urls[%d]: %w", i, err)
		}
		if j, dup := seen[ep.Name]; dup {
			return fmt.Errorf("config: server.urls[%d]: duplicate name %q (also server.urls[%d])", i, ep.Name, j)
		}
		seen[ep.Name] = i
	}
	return nil
}

// endpointName is the shape of a server.urls entry name: the URI-safe
// slug dpkms instance names use.
var endpointName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// ValidateInstanceProfiles checks what holds only where the profile
// definitions live, the instance's config: profile.default names a
// defined profile. A client's profile.default names one of the
// instance's profiles, so Validate does not check it.
func ValidateInstanceProfiles(c *Config) []ValidationError {
	if c.Profile.Default == "" {
		return nil
	}
	if _, ok := c.Profile.Profiles[c.Profile.Default]; !ok {
		return []ValidationError{{Field: "profile.default", Message: fmt.Sprintf("profile %q not defined in profiles map", c.Profile.Default)}}
	}
	return nil
}

// validateEndpointName requires a lowercase slug that is not all digits:
// --instance reads a bare number as a local instance's port.
func validateEndpointName(name string) error {
	if !endpointName.MatchString(name) {
		return fmt.Errorf("invalid name %q: use lowercase letters, digits and hyphens", name)
	}
	if strings.Trim(name, "0123456789") == "" {
		return fmt.Errorf("invalid name %q: an all-digit name reads as a port", name)
	}
	return nil
}

// validateUISession checks the web UI session bounds: no negative
// duration, and an idle timeout no longer than the absolute lifetime
// when both are set.
func (c *Config) validateUISession() error {
	s := c.Server.UI.Session
	if s.IdleTTL < 0 {
		return fmt.Errorf("config: server.ui.session.idle_ttl must not be negative; got %s", s.IdleTTL)
	}
	if s.MaxTTL < 0 {
		return fmt.Errorf("config: server.ui.session.max_ttl must not be negative; got %s", s.MaxTTL)
	}
	if s.IdleTTL > 0 && s.MaxTTL > 0 && s.IdleTTL > s.MaxTTL {
		return fmt.Errorf("config: server.ui.session.idle_ttl (%s) must not exceed max_ttl (%s)", s.IdleTTL, s.MaxTTL)
	}
	return nil
}

// validateAllowedHosts checks every server.allowed_hosts entry parses.
func (c *Config) validateAllowedHosts() error {
	for i, entry := range c.Server.AllowedHosts {
		if _, _, err := ParseAllowedHost(entry); err != nil {
			return fmt.Errorf("config: server.allowed_hosts[%d]: %w", i, err)
		}
	}
	return nil
}

// validateLocalHosts checks every providers.local_hosts entry is a host
// name or a leading-dot suffix (netloc.ValidateHost), and stores them
// normalized (netloc.NormalizeHost), so matching need not check again.
func (p *ProvidersConfig) validateLocalHosts() error {
	for i, entry := range p.LocalHosts {
		if err := netloc.ValidateHost(entry); err != nil {
			return fmt.Errorf("config: providers.local_hosts[%d]: %w", i, err)
		}
		p.LocalHosts[i] = netloc.NormalizeHost(entry)
	}
	return nil
}

// ParseAllowedHost splits a server.allowed_hosts entry into a lower-cased
// host and an optional port. A bare host name or IP ("dpkms.lan",
// "192.168.1.20", "::1", "[::1]") matches that host on any port;
// host:port ("dpkms.lan:8443", "[::1]:8080") matches only that port.
// Entries are compared with the request's Host header, so schemes,
// paths, wildcards and whitespace are rejected.
func ParseAllowedHost(entry string) (host, port string, err error) {
	if entry == "" {
		return "", "", fmt.Errorf("empty entry (want a host such as dpkms.lan or dpkms.lan:8443)")
	}
	if strings.ContainsAny(entry, " \t\r\n/\\*@?#,") {
		return "", "", fmt.Errorf("invalid entry %q: want a host or host:port, not a URL or pattern", entry)
	}
	switch {
	case strings.HasPrefix(entry, "[") && strings.HasSuffix(entry, "]"):
		host = entry[1 : len(entry)-1]
	case strings.HasPrefix(entry, "["), strings.Count(entry, ":") == 1:
		host, port, err = net.SplitHostPort(entry)
		if err != nil {
			return "", "", fmt.Errorf("invalid entry %q: %w", entry, err)
		}
	default:
		host = entry
	}
	if host == "" {
		return "", "", fmt.Errorf("invalid entry %q: missing host", entry)
	}
	if strings.Contains(host, ":") && net.ParseIP(host) == nil {
		return "", "", fmt.Errorf("invalid entry %q: not an IPv6 address", entry)
	}
	if port != "" {
		n, perr := strconv.Atoi(port)
		if perr != nil || n < 1 || n > 65535 {
			return "", "", fmt.Errorf("invalid entry %q: port must be 1-65535", entry)
		}
	}
	return strings.ToLower(host), port, nil
}

// validateEndpointURL requires an absolute http/https URL with a host — the
// only shape the client bridge can actually dial.
func validateEndpointURL(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return fmt.Errorf("empty URL (each entry needs a base URL like http://127.0.0.1:8080)")
	}
	// The message quotes the URL with any embedded credential masked;
	// url.Parse's own error repeats the raw URL, so only its cause is
	// kept.
	shown := RedactDSN(raw)
	u, err := url.Parse(raw)
	if err != nil {
		var uerr *url.Error
		if errors.As(err, &uerr) {
			err = uerr.Err
		}
		return fmt.Errorf("invalid URL %q: %w", shown, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("invalid URL %q: scheme must be http or https", shown)
	}
	if u.Host == "" {
		return fmt.Errorf("invalid URL %q: missing host", shown)
	}
	return nil
}

func validateGitHub(g GitHubConfig) []ValidationError {
	var errs []ValidationError
	if g.APIURL != "" {
		if u, err := url.Parse(g.APIURL); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			errs = append(errs, ValidationError{Field: "github.api_url", Message: fmt.Sprintf("must be an http(s) URL; got %q", g.APIURL)})
		}
	}
	if g.MaxWait < 0 {
		errs = append(errs, ValidationError{Field: "github.max_wait", Message: "must not be negative"})
	}
	owners := map[string]string{}
	for i, a := range g.Accounts {
		field := fmt.Sprintf("github.accounts[%d]", i)
		if a.Credential == "" {
			errs = append(errs, ValidationError{Field: field + ".credential", Message: "required"})
		}
		if len(a.Owners) == 0 {
			errs = append(errs, ValidationError{Field: field + ".owners", Message: "at least one owner required"})
		}
		for _, o := range a.Owners {
			k := strings.ToLower(strings.TrimSpace(o))
			if k == "" {
				errs = append(errs, ValidationError{Field: field + ".owners", Message: "owner must not be empty"})
				continue
			}
			if prev, dup := owners[k]; dup {
				errs = append(errs, ValidationError{Field: field + ".owners", Message: fmt.Sprintf("owner %q already served by account %s", o, prev)})
				continue
			}
			owners[k] = a.Name
		}
	}
	return errs
}

func validateDuplicates(d DuplicatesConfig) []ValidationError {
	var errs []ValidationError
	switch d.Policy {
	case "", "warn", "drop", "keep":
		// valid; empty is the default, warn
	default:
		errs = append(errs, ValidationError{Field: "duplicates.policy", Message: fmt.Sprintf("must be one of \"warn\", \"drop\", \"keep\"; got %q", d.Policy)})
	}
	if d.SimilarityThreshold < 0.0 || d.SimilarityThreshold > 1.0 {
		errs = append(errs, ValidationError{Field: "duplicates.similarity_threshold", Message: fmt.Sprintf("must be 0.0–1.0; got %f", d.SimilarityThreshold)})
	}
	return errs
}

// Validate checks the shape of each pipelines.overrides entry. Whether its pipeline, step and anchor names
// exist is checked against the pipeline registry and the installed steps
// (builtins.ValidateOverrides) by `dpkms config validate` and at serve
// start.
func (p PipelinesConfig) Validate() []ValidationError {
	var errs []ValidationError
	names := make([]string, 0, len(p.Overrides))
	for name := range p.Overrides {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		o := p.Overrides[name]
		base := "pipelines.overrides." + name
		roles := make([]string, 0, len(o.Providers))
		for role := range o.Providers {
			roles = append(roles, role)
		}
		slices.Sort(roles)
		for _, role := range roles {
			errs = append(errs, validateRoleTimeout(base+".providers."+role+".timeout", role, o.Providers[role].Timeout)...)
			if role == "frames" || role == "summarization" {
				continue // checked whole below
			}
			errs = append(errs, validateProviderBackend(base+".providers."+role+".backend", role, o.Providers[role].Backend)...)
		}
		if bc, ok := o.Providers["frames"]; ok {
			errs = append(errs, validateFramesRole(bc, base+".providers.frames")...)
		}
		if bc, ok := o.Providers["summarization"]; ok {
			errs = append(errs, validateSummarizationRole(bc, base+".providers.summarization")...)
		}
		for i, s := range o.SkipSteps {
			if strings.TrimSpace(s) == "" {
				errs = append(errs, ValidationError{Field: fmt.Sprintf("%s.skip_steps[%d]", base, i), Message: "empty step name"})
			}
		}
		for i, ins := range o.InsertSteps {
			field := fmt.Sprintf("%s.insert_steps[%d]", base, i)
			if strings.TrimSpace(ins.Step) == "" {
				errs = append(errs, ValidationError{Field: field + ".step", Message: "required: the name of the step to insert"})
			}
			if ins.Before != "" && ins.After != "" {
				errs = append(errs, ValidationError{Field: field, Message: fmt.Sprintf("set before or after, not both (before %q, after %q)", ins.Before, ins.After)})
			}
			switch ins.OnError {
			case "", StepOnErrorFail, StepOnErrorContinue:
			default:
				errs = append(errs, ValidationError{Field: field + ".on_error", Message: fmt.Sprintf("must be %q or %q, got %q", StepOnErrorFail, StepOnErrorContinue, ins.OnError)})
			}
			switch ins.Isolation {
			case "", "container":
			default:
				errs = append(errs, ValidationError{Field: field + ".isolation", Message: fmt.Sprintf("must be \"container\" (isolation can only be raised), got %q", ins.Isolation)})
			}
			if ins.Timeout < 0 {
				errs = append(errs, ValidationError{Field: field + ".timeout", Message: fmt.Sprintf("must be positive, got %s", ins.Timeout)})
			}
		}
	}
	return errs
}

// validateCallTimeoutsVsStale refuses a providers.<role>.timeout or a
// pipeline override's timeout at or past jobs.stale_timeout, naming both:
// an ingest job has no lease heartbeat, so a call that long lets
// RecoverStale requeue the job while it still runs.
func validateCallTimeoutsVsStale(c *Config) []ValidationError {
	stale := c.Jobs.StaleTimeout
	var errs []ValidationError
	check := func(field string, d time.Duration) {
		if d <= 0 {
			return
		}
		if err := ValidateCallTimeoutVsStale(d, stale); err != nil {
			errs = append(errs, ValidationError{Field: field, Message: err.Error()})
		}
	}
	for _, role := range TimeoutRoles {
		if bc, ok := providerRole(c.Providers, role); ok {
			check("providers."+role+".timeout", bc.Timeout)
		}
	}
	names := make([]string, 0, len(c.Pipelines.Overrides))
	for name := range c.Pipelines.Overrides {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		for _, role := range TimeoutRoles {
			if bc, ok := c.Pipelines.Overrides[name].Providers[role]; ok {
				check("pipelines.overrides."+name+".providers."+role+".timeout", bc.Timeout)
			}
		}
	}
	return errs
}

// providerRole is the backend config of a timeout role.
func providerRole(p ProvidersConfig, role string) (ProviderBackendConfig, bool) {
	switch role {
	case "llm":
		return p.LLM, true
	case "vision":
		return p.Vision, true
	case "summarization":
		return p.Summarization, true
	}
	return ProviderBackendConfig{}, false
}
