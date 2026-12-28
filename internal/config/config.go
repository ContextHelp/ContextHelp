// Package config loads, validates and lints the configuration shared by ctxt
// and dpkms: built-in defaults, the system/user/project file cascade,
// environment overrides and -c layers.
package config

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/viper"
	"gopkg.in/yaml.v3"
	kitconfig "hop.top/kit/go/core/config"
	"hop.top/kit/go/core/xdg"

	"github.com/ideacrafterslabs/ctxt/internal/safefetch"
	"github.com/ideacrafterslabs/ctxt/internal/taglabel"
	"github.com/ideacrafterslabs/ctxt/internal/urlfilter"
)

const (
	// EnvConfigPath is the environment variable for config path override
	EnvConfigPath = "CTXT_CONFIG"
	// EnvDataDir is the environment variable for the data directory
	// (storage.data_dir). It names a directory, never the database file.
	EnvDataDir = "CTXT_DATA_DIR"
	// EnvProfile is the environment variable for default focus profile
	EnvProfile = "CTXT_PROFILE"
	// EnvDPKMSDataDir is the environment variable for dPKMS data directory
	EnvDPKMSDataDir = "DPKMS_DATA_DIR"
	// EnvDPKMSWorkers is the environment variable for worker thread count
	EnvDPKMSWorkers = "DPKMS_WORKERS"
)

// Config represents the application configuration
type Config struct {
	// Storage configuration
	Storage StorageConfig `mapstructure:"storage" yaml:"storage"`

	// Server configuration
	Server ServerConfig `mapstructure:"server" yaml:"server"`

	// Profile configuration. The one section a running dpkms reloads
	// (SIGHUP, dpkms profile): reload:"true" makes profile.default and
	// profile.profiles mutable; every other path is immutable and a
	// change to it is refused until restart. Never ",public": reload
	// events name the changed paths and carry no values.
	Profile ProfileConfig `mapstructure:"profile" yaml:"profile" reload:"true"`

	// Registries configuration
	Registries []RegistryConfig `mapstructure:"registries" yaml:"registries"`

	// RegistriesGlobal holds registry-wide settings that apply to all registries.
	RegistriesGlobal RegistriesGlobalConfig `mapstructure:"registries_global" yaml:"registries_global"`

	// I18n configuration
	I18n I18nConfig `mapstructure:"i18n" yaml:"i18n"`

	// Providers configuration
	Providers ProvidersConfig `mapstructure:"providers" yaml:"providers"`

	// Retrieval configuration
	Retrieval RetrievalConfig `mapstructure:"retrieval" yaml:"retrieval"`

	// Jobs controls worker pool behaviour.
	Jobs JobsConfig `mapstructure:"jobs" yaml:"jobs"`

	// Pipelines holds per-pipeline provider overrides and routing rules.
	Pipelines PipelinesConfig `mapstructure:"pipelines" yaml:"pipelines"`

	// Conventions enforces naming rules across the system.
	Conventions ConventionsConfig `mapstructure:"conventions" yaml:"conventions"`

	// Secrets configures the secrets backend.
	Secrets SecretsConfig `mapstructure:"secrets" yaml:"secrets"`

	// Watch configures the filesystem watcher.
	Watch WatchConfig `mapstructure:"watch" yaml:"watch"`

	// Inbox configures the default inbox for new content.
	Inbox InboxConfig `mapstructure:"inbox" yaml:"inbox"`

	// Duplicates controls duplicate detection policy.
	Duplicates DuplicatesConfig `mapstructure:"duplicates" yaml:"duplicates"`

	// Search controls hybrid query execution behaviour.
	Search SearchConfig `mapstructure:"search" yaml:"search"`

	// URI controls ctxt:// URL scheme dispatch behaviour.
	URI URIConfig `mapstructure:"uri" yaml:"uri"`

	// Backup configures the backup command.
	Backup BackupConfig `mapstructure:"backup" yaml:"backup"`

	// Privacy controls user-facing privacy preferences.
	Privacy PrivacyConfig `mapstructure:"privacy" yaml:"privacy"`

	// Resurfacing controls the background resurfacing queue.
	Resurfacing ResurfacingConfig `mapstructure:"resurfacing" yaml:"resurfacing"`

	// Upgrade controls the background jobs that bring stored objects up
	// to date after a pipeline or model change.
	Upgrade UpgradeConfig `mapstructure:"upgrade" yaml:"upgrade"`

	// Security configures security alerting hooks.
	Security SecurityConfig `mapstructure:"security" yaml:"security"`

	// Federations lists remote dPKMS instances to sync with.
	Federations []FederationEntry `mapstructure:"federations" yaml:"federations"`

	// Federation holds server-side federation settings (receive-side).
	Federation FederationConfig `mapstructure:"federation" yaml:"federation"`

	// Browser configures the built-in IBR browser automation daemon.
	Browser BrowserConfig `mapstructure:"browser" yaml:"browser"`

	// FanOut controls post-ingest fan-out enrichment.
	FanOut FanOutConfig `mapstructure:"fanout" yaml:"fanout"`

	// Capture configures browser capture (open tabs, history).
	Capture CaptureConfig `mapstructure:"capture" yaml:"capture"`

	// Tags configures how tags are matched and shown.
	Tags TagsConfig `mapstructure:"tags" yaml:"tags"`

	// Fetch governs which addresses a fetch of a captured URL may reach.
	Fetch FetchConfig `mapstructure:"fetch" yaml:"fetch"`

	// Steps locates external pipeline steps.
	Steps StepsConfig `mapstructure:"steps" yaml:"steps"`

	// Embeddings configures the embedding-model lifecycle guards of
	// `ctxt embeddings set-default` and `purge` (ADR-071).
	Embeddings EmbeddingsConfig `mapstructure:"embeddings" yaml:"embeddings"`

	// Sharing configures content classes and sharing (ADR-080).
	Sharing SharingConfig `mapstructure:"sharing" yaml:"sharing"`

	// GitHub configures the REST client behind the url.github.* pipelines.
	GitHub GitHubConfig `mapstructure:"github" yaml:"github"`
	// Approvals configures the shared approval mechanism (ADR-083 §9).
	Approvals ApprovalsConfig `mapstructure:"approvals" yaml:"approvals"`

	// Steward configures steward access for business instances
	// (ADR-083 §2).
	Steward StewardConfig `mapstructure:"steward" yaml:"steward"`

	// Daemon configures where launched daemons (ctxd, dpkms) run.
	Daemon DaemonConfig `mapstructure:"daemon" yaml:"daemon"`
}

// GitHub client defaults.
const (
	// DefaultGitHubAPIURL is the REST API root.
	DefaultGitHubAPIURL = "https://api.github.com"
	// DefaultGitHubCredential is the secret the default token is read
	// from; the env backend maps it to the GITHUB_TOKEN variable.
	DefaultGitHubCredential = "GITHUB_TOKEN"
	// DefaultGitHubMaxWait is the longest the client sleeps out a rate
	// limit before it gives up with a typed error.
	DefaultGitHubMaxWait = 30 * time.Second
)

// GitHubConfig configures the GitHub REST extraction core. Tokens are
// never written here: each names a secret in the secrets backend.
type GitHubConfig struct {
	// APIURL is the REST API root. Defaults to https://api.github.com;
	// set it for GitHub Enterprise Server.
	APIURL string `mapstructure:"api_url" yaml:"api_url" secret:"dsn"`
	// Credential names the secret holding the default token, used for
	// every owner no account claims. Defaults to GITHUB_TOKEN. Without
	// a value the client calls the API anonymously.
	Credential string `mapstructure:"credential" yaml:"credential"`
	// MaxWait caps how long one request sleeps out a rate limit
	// (Retry-After or the reset time) before it fails with a rate-limit
	// error the job retry handles. Defaults to 30s.
	MaxWait time.Duration `mapstructure:"max_wait" yaml:"max_wait"`
	// Accounts holds per-account tokens: the first account listing an
	// owner serves requests for that owner's repositories.
	Accounts []GitHubAccount `mapstructure:"accounts" yaml:"accounts"`
}

// GitHubAccount is one GitHub account's token and the repository
// owners (users or organizations, case-insensitive) it serves.
type GitHubAccount struct {
	// Name labels the account in logs and errors.
	Name string `mapstructure:"name" yaml:"name"`
	// Credential names the secret holding the account's token.
	Credential string `mapstructure:"credential" yaml:"credential"`
	// Owners lists the repository owners the token serves.
	Owners []string `mapstructure:"owners" yaml:"owners"`
}

// Embedding-model lifecycle defaults (ADR-071 "Default-flip control").
const (
	// DefaultEmbeddingsMinCoverage is the corpus coverage a model needs
	// before set-default promotes it.
	DefaultEmbeddingsMinCoverage = 0.99
	// DefaultEmbeddingsGracePeriod is how long after its deprecation a
	// model's vectors are kept before purge may delete them.
	DefaultEmbeddingsGracePeriod = 30 * 24 * time.Hour
)

// EmbeddingsConfig configures the embedding-model lifecycle guards. The
// provider a model embeds with is configured under providers.embedding.
type EmbeddingsConfig struct {
	// MinCoverage is the fraction of objects (0..1) a model must have
	// vectors for before `ctxt embeddings set-default` promotes it.
	// --min-coverage overrides it per call. Default 0.99.
	MinCoverage float64 `mapstructure:"min_coverage" yaml:"min_coverage"`
	// GracePeriod is how long after a model's deprecation takes effect
	// `ctxt embeddings purge` waits before deleting its vectors. Zero
	// allows a purge as soon as the deprecation is effective. Default
	// 720h (30 days).
	GracePeriod time.Duration `mapstructure:"grace_period" yaml:"grace_period"`
}

// Validate rejects a MinCoverage outside 0..1 and a negative GracePeriod.
// The error is a ValidationError naming the field.
func (c EmbeddingsConfig) Validate() error {
	if c.MinCoverage < 0 || c.MinCoverage > 1 {
		return ValidationError{Field: "embeddings.min_coverage", Message: fmt.Sprintf("must be a fraction between 0 and 1 such as 0.99, got %v", c.MinCoverage)}
	}
	if c.GracePeriod < 0 {
		return ValidationError{Field: "embeddings.grace_period", Message: fmt.Sprintf("must not be negative (a duration such as 720h), got %s", c.GracePeriod)}
	}
	return nil
}

// FetchConfig governs the fetches of URLs a user or a captured page
// supplied: captured pages, feeds, the links they carry and every
// redirect on the way. By default those fetches refuse private-network
// addresses (loopback, RFC 1918, ULA, link-local including cloud
// metadata, CGNAT, multicast, unspecified, and their IPv4-mapped IPv6
// forms), so a capture cannot make dpkms reach the services beside it.
// Calls to configured endpoints (providers, registries, federation
// peers) are not governed by it.
type FetchConfig struct {
	// AllowPrivate turns the private-network block off. Default false.
	AllowPrivate bool `mapstructure:"allow_private" yaml:"allow_private"`
	// AllowedHosts are host names a fetch may reach whatever they
	// resolve to, such as an intranet wiki. Exact names, matched
	// case-insensitively; no scheme, port or wildcard.
	AllowedHosts []string `mapstructure:"allowed_hosts" yaml:"allowed_hosts,omitempty"`
	// AllowedCIDRs are private ranges (10.20.0.0/16) or addresses
	// (10.20.0.5) a fetch may reach anyway.
	AllowedCIDRs []string `mapstructure:"allowed_cidrs" yaml:"allowed_cidrs,omitempty"`
	// MaxResponseBytes caps the body one fetch reads, enforced while it
	// streams; a larger body fails the fetch. 0 =
	// safefetch.DefaultMaxResponseBytes (10 MiB).
	MaxResponseBytes int64 `mapstructure:"max_response_bytes" yaml:"max_response_bytes,omitempty"`
}

// validateMaxResponseBytes rejects a negative fetch.max_response_bytes.
func (c FetchConfig) validateMaxResponseBytes() error {
	if c.MaxResponseBytes < 0 {
		return fmt.Errorf("fetch.max_response_bytes: must not be negative, got %d", c.MaxResponseBytes)
	}
	return nil
}

// Policy returns the fetch policy these settings describe, or an error
// naming the first malformed allowed_hosts / allowed_cidrs entry.
func (c FetchConfig) Policy() (safefetch.Policy, error) {
	return safefetch.ParsePolicy("fetch", c.AllowPrivate, c.AllowedHosts, c.AllowedCIDRs)
}

// FetchGuard returns the guard fetches of captured URLs dial through. A
// nil cfg, or settings Load would have rejected, yield the default
// guard: every private range blocked.
func FetchGuard(cfg *Config) *safefetch.Guard {
	if cfg == nil {
		return safefetch.Default()
	}
	p, err := cfg.Fetch.Policy()
	if err != nil {
		return safefetch.Default()
	}
	return safefetch.New(safefetch.Options{Policy: p, MaxResponseBytes: cfg.Fetch.MaxResponseBytes})
}

// TagsConfig configures how tags are matched and shown.
type TagsConfig struct {
	// Joiner names the characters that join the words of one multi-word
	// tag: hyphen (or "-"), underscore (or "_"), or both (or "-_", the
	// default). Tags match with an enabled joiner equal to a space, and
	// show in typed form with each space as the joiner (the hyphen under
	// both). See taglabel.ParseJoiners.
	Joiner string `mapstructure:"joiner" yaml:"joiner,omitempty"`
}

// Joiners is the enabled joiners (taglabel.ParseJoiners).
func (c TagsConfig) Joiners() (string, error) { return taglabel.ParseJoiners(c.Joiner) }

// CaptureConfig configures browser capture.
type CaptureConfig struct {
	// Browser is the browser capture reads when --browser is not given
	// (chrome, brave, edge, arc, chromium, vivaldi). Empty, the default,
	// auto-selects: the one browser holding --browser-profile, else the
	// OS default browser.
	Browser string `mapstructure:"browser" yaml:"browser,omitempty"`

	// URLFilter holds the deny/allow rules every browser capture path
	// applies before sending a URL for ingestion. Rules can be global or
	// scoped under browsers.<browser>[.profiles.<profile>]. Builtins always
	// apply on top: only http(s) URLs are captured, and loopback hosts are
	// denied; see urlfilter.BuiltinDeny.
	//
	// Unlike every other key, config layers do not override this one:
	// urlfilter.Config merges each layer the loader decodes onto it, so
	// deny lists are the union of all layers and each layer's allow_only
	// list is one more gate. See urlfilter.Config.Merge.
	//
	// Its hygiene settings that lower protection count only from config
	// layers the user owns: a project file's are dropped after the merge
	// (see urlfilter.Config.LoweringFrom and IgnoredHygieneKeys).
	URLFilter urlfilter.Config `mapstructure:"url_filter" yaml:"url_filter"`

	// History configures `ctxt capture history`.
	History CaptureHistoryConfig `mapstructure:"history" yaml:"history"`

	// ignoredHygiene names the project-layer hygiene keys the load
	// dropped.
	ignoredHygiene []string
}

// IgnoredHygieneKeys names the capture.url_filter hygiene keys a project
// config file set to lower protection, which the load ignored. Commands
// print one warning per key, never its value.
func (c CaptureConfig) IgnoredHygieneKeys() []string { return c.ignoredHygiene }

// DefaultCaptureHistoryInitialLookback is how far back the first
// incremental `ctxt capture history` run for a browser profile reads.
const DefaultCaptureHistoryInitialLookback = 24 * time.Hour

// CaptureHistoryConfig configures `ctxt capture history`.
type CaptureHistoryConfig struct {
	// InitialLookback is how far back an incremental run reads when the
	// browser profile has no saved position yet (its first run). Later
	// runs resume from the saved position. Must be positive. Default 24h.
	InitialLookback time.Duration `mapstructure:"initial_lookback" yaml:"initial_lookback"`
}

// Validate rejects a zero or negative InitialLookback.
func (c CaptureHistoryConfig) Validate() error {
	if c.InitialLookback <= 0 {
		return fmt.Errorf("capture.history.initial_lookback must be a positive duration such as 24h, got %s", c.InitialLookback)
	}
	return nil
}

// FanOutConfig controls post-ingest fan-out enrichment behaviour.
// Fan-out runs as an async job after a successful ingest, creating
// cross-reference edges and audit log entries for extracted entities.
type FanOutConfig struct {
	// Enabled activates fan-out enrichment. Default: true.
	Enabled bool `mapstructure:"enabled" yaml:"enabled"`
	// Entities enables entity cross-reference edge creation. Default: true.
	Entities bool `mapstructure:"entities" yaml:"entities"`
	// AuditLog enables changelog entries for fan-out mutations. Default: true.
	AuditLog bool `mapstructure:"audit_log" yaml:"audit_log"`
}

// DefaultFanOutConfig returns sensible defaults (all enabled).
func DefaultFanOutConfig() FanOutConfig {
	return FanOutConfig{
		Enabled:  true,
		Entities: true,
		AuditLog: true,
	}
}

// BrowserConfig controls the built-in IBR browser automation daemon.
type BrowserConfig struct {
	Enabled    bool   `mapstructure:"enabled" yaml:"enabled"`
	Binary     string `mapstructure:"binary" yaml:"binary"`
	Port       int    `mapstructure:"port" yaml:"port"`
	MaxClients int    `mapstructure:"max_clients" yaml:"max_clients"`
	Headless   bool   `mapstructure:"headless" yaml:"headless"`
	AIProvider string `mapstructure:"ai_provider" yaml:"ai_provider"`
	AIModel    string `mapstructure:"ai_model" yaml:"ai_model"`
}

// FederationConfig holds server-side (receive-side) federation settings.
// Inbound pushes authenticate like every other request: on a protected
// or public instance with an API key bound to a peer principal
// (ADR-079 §1); there is no separate push token.
type FederationConfig struct {
	// MaxRequestBytes caps the body of one incoming push request; a
	// larger one is refused with 413. 0 = DefaultFederationMaxRequestBytes.
	MaxRequestBytes int64 `mapstructure:"max_request_bytes" yaml:"max_request_bytes"`
	// Pull lists publisher instances this instance pulls from as an
	// ordinary authenticated viewer (ADR-089 §7).
	Pull []FederationPullEntry `mapstructure:"pull" yaml:"pull"`
}

// DefaultFederationPullPageSize is the objects one pull request asks
// for when a pull entry sets no page_size.
const DefaultFederationPullPageSize = 100

// FederationPullEntry names one publisher instance to pull from. The
// puller is an ordinary viewer there: Key is a person API key minted on
// the publisher (POST /self/keys), so the publisher's sharing policy
// decides what it sees. It is not a federation peer.
type FederationPullEntry struct {
	// Name is a unique local identifier; the stored cursor and the
	// provenance of pulled objects carry it.
	Name string `mapstructure:"name" yaml:"name"`
	// URL is the publisher's base address (http or https).
	URL string `mapstructure:"url" yaml:"url" secret:"dsn"`
	// Key is the person API key minted on the publisher.
	Key string `mapstructure:"key" yaml:"key" secret:"true"`
	// Interval is how often to pull. Required.
	Interval time.Duration `mapstructure:"interval" yaml:"interval"`
	// PageSize caps the objects per request; 0 = DefaultFederationPullPageSize.
	PageSize int `mapstructure:"page_size" yaml:"page_size"`
}

const (
	// DefaultFederationMaxRequestBytes is federation.max_request_bytes
	// unset. A pusher batches requests up to
	// MinFederationMaxRequestBytes of objects but sends a larger object
	// alone, content inline: raw and text, each JSON-escaped. The
	// largest object a pipeline reads (file_reader's 50 MB cap) comes to
	// about 100 MB that way, plus escaping; this leaves room for that.
	// An object captured directly (CLI, POST /api/v1/objects), which
	// nothing caps, can exceed it: its pusher skips it after 3 refusals.
	DefaultFederationMaxRequestBytes int64 = 256 << 20
	// MinFederationMaxRequestBytes is the encoded objects a pusher puts
	// in one request (federation.DefaultMaxRequestBytes): a lower limit
	// would refuse ordinary batches.
	MinFederationMaxRequestBytes int64 = 4 << 20
)

// RequestLimit returns the push body limit: MaxRequestBytes, or
// DefaultFederationMaxRequestBytes when it is 0.
func (f FederationConfig) RequestLimit() int64 {
	if f.MaxRequestBytes == 0 {
		return DefaultFederationMaxRequestBytes
	}
	return f.MaxRequestBytes
}

// FederationEntry describes one remote dPKMS instance to federate with.
type FederationEntry struct {
	// Name is a unique local identifier for this federation peer.
	Name string `mapstructure:"name" yaml:"name"`
	// URL is the address of the remote dPKMS instance (e.g. https://host:8080 or file:///path/to/db).
	URL string `mapstructure:"url" yaml:"url" secret:"dsn"`
	// Interval is how often to sync. Required for async mode; zero = no scheduled sync.
	Interval time.Duration `mapstructure:"interval" yaml:"interval"`
	// SyncMode controls how sync runs. Valid values: "async" | "inline".
	SyncMode string `mapstructure:"sync_mode" yaml:"sync_mode"`
	// Token is the Bearer token sent to the remote instance. Empty = no auth header sent.
	// Tokens are stored here for remote HTTP peers only; local file targets use path-level auth.
	Token string `mapstructure:"token" yaml:"token" secret:"true"`
	// Blob is the blob store of a file target, shaped like storage.blob:
	// a local push copies each pushed object's blob into it. Unset, it is
	// the default store of a data dir holding the target database — local,
	// blobs/ beside it; see FileTargetBlob. Only file targets take it.
	Blob *BlobConfig `mapstructure:"blob" yaml:"blob,omitempty"`
}

// FileTargetBlob is the blob store of the file federation target whose
// database is at dbPath: set when the entry has one, else the default
// store of a data dir holding that database (as resolveDataPaths fills
// storage.blob): the local backend at BlobDirName beside it. A local set
// without local.path gets that same path.
func FileTargetBlob(dbPath string, set *BlobConfig) BlobConfig {
	var b BlobConfig
	if set != nil {
		b = *set
	}
	if (b.Backend == "" || b.Backend == blobBackendLocal) && b.Local.Path == "" {
		b.Local.Path = filepath.Join(filepath.Dir(dbPath), BlobDirName)
	}
	return b
}

// SecurityConfig holds security alerting hook settings.
type SecurityConfig struct {
	Alerts SecurityAlertsConfig `mapstructure:"alerts" yaml:"alerts"`
}

// SecurityAlertsConfig holds threshold and delivery config for security alerts.
type SecurityAlertsConfig struct {
	// AuthFailureThreshold is the max auth failures per principal in 60s before alerting.
	// Default: 3.
	AuthFailureThreshold int `mapstructure:"auth_failure_threshold" yaml:"auth_failure_threshold"`
	// ACLDenialThreshold is the max ACL denials per principal in 60s before alerting.
	// Default: 10.
	ACLDenialThreshold int `mapstructure:"acl_denial_threshold" yaml:"acl_denial_threshold"`
	// WebhookURL is an optional endpoint for webhook alerts (empty = disabled).
	WebhookURL string `mapstructure:"webhook_url" yaml:"webhook_url" secret:"true"`
	// SMTP holds optional SMTP delivery config.
	SMTP SecuritySMTPConfig `mapstructure:"smtp" yaml:"smtp"`
	// DeliveryTimeout bounds each webhook POST and SMTP session.
	// Default: 10s.
	DeliveryTimeout time.Duration `mapstructure:"delivery_timeout" yaml:"delivery_timeout"`
}

// SecuritySMTPConfig holds SMTP delivery settings for security alerts.
type SecuritySMTPConfig struct {
	Host string `mapstructure:"host" yaml:"host"`
	Port int    `mapstructure:"port" yaml:"port"`
	From string `mapstructure:"from" yaml:"from"`
	To   string `mapstructure:"to" yaml:"to"`
}

// UpgradeConfig controls the daemon's automatic upgrade jobs.
type UpgradeConfig struct {
	Rederive RederiveConfig `mapstructure:"rederive" yaml:"rederive"`
}

// RederiveConfig controls the automatic re-derive job: at start it
// re-runs the pipeline of objects whose derivation signature is no longer
// current, when the work stays on this machine.
type RederiveConfig struct {
	// Enabled turns the job on. Default: true.
	Enabled bool `mapstructure:"enabled" yaml:"enabled"`
	// Pause is the wait between two objects, so a run leaves the
	// machine and the model server to the operator. Default: 2s.
	Pause time.Duration `mapstructure:"pause" yaml:"pause"`
}

// ResurfacingConfig controls the background resurfacing queue process.
type ResurfacingConfig struct {
	// Enabled activates the background scoring loop. Default: true.
	Enabled bool `mapstructure:"enabled" yaml:"enabled"`
	// MaxItems is the maximum items returned by ctxt resurface. Default: 10.
	MaxItems int `mapstructure:"max_items" yaml:"max_items"`
	// MinScore discards candidates below this score. Default: 0.4.
	MinScore float64 `mapstructure:"min_score" yaml:"min_score"`
	// RunInterval is how often the background job re-scores. Default: 1h.
	RunInterval time.Duration `mapstructure:"run_interval" yaml:"run_interval"`
}

// PrivacyConfig holds privacy-related preferences.
type PrivacyConfig struct {
	// Telemetry enables anonymous usage telemetry.
	// Default: false (local-first, privacy-respecting).
	// Override via CH_DISABLE_TELEMETRY=true env var or set this to false.
	Telemetry bool `mapstructure:"telemetry" yaml:"telemetry"`
}

// URIConfig controls how ctxt:// URIs are handled by the OS URL handler.
type URIConfig struct {
	// Handler selects the UI used when a ctxt:// link is opened.
	// Valid values: "cli" (default) | "tui".
	// "cli" prints to stdout; "tui" opens the interactive terminal interface.
	Handler string `mapstructure:"handler" yaml:"handler"`
}

// DuplicatesConfig controls duplicate and near-duplicate detection behaviour at ingest time.
//
// Exact and source-key duplicates are checked when content is analyzed,
// before a job is enqueued. Near-duplicates are checked by the dedup
// pipeline step, which runs right after the embedding step in every
// pipeline that embeds.
type DuplicatesConfig struct {
	// Policy determines what happens when a duplicate is found.
	// Valid values: "warn" (default), "drop", "keep".
	//   - warn: ingest continues; the duplicate is logged as a warning.
	//     A near-duplicate is also recorded on the new object's metadata
	//     (duplicate_of, duplicate_similarity, duplicate_kind).
	//   - keep: as warn, without the warning.
	//   - drop: an exact or source-key duplicate is not enqueued; analyze
	//     answers with the existing object's ID. A near-duplicate is not
	//     stored; its job completes with the existing object's ID.
	Policy string `mapstructure:"policy" yaml:"policy"`
	// SimilarityThreshold is the cosine similarity (1 - cosine distance)
	// in the default embedding model's index at or above which an object
	// is a near-duplicate. Range: 0.0–1.0. Default: 0.95.
	SimilarityThreshold float64 `mapstructure:"similarity_threshold" yaml:"similarity_threshold"`
	// CheckExact enables content-hash exact-match deduplication. Default: true.
	CheckExact bool `mapstructure:"check_exact" yaml:"check_exact"`
	// CheckSimilar enables vector-embedding near-duplicate detection: the
	// dedup step is inserted after the embedding step. Default: false.
	// Without a default embedding model, or without the object's vector
	// under it, the check is skipped.
	CheckSimilar bool `mapstructure:"check_similar" yaml:"check_similar"`
}

// ProfileSearchStrategy overrides global search settings for a specific profile.
// Zero values mean "inherit from global config".
type ProfileSearchStrategy struct {
	// Mode overrides search.default_mode for this profile.
	// Valid values: "" (inherit) | "fts" | "vector" | "hybrid".
	Mode string `mapstructure:"mode" yaml:"mode"`
	// RRF overrides RRF parameters. Zero values inherit from global.
	RRF RRFConfig `mapstructure:"rrf" yaml:"rrf"`
	// CandidatePool overrides pool sizes. Zero values inherit from global.
	CandidatePool CandidatePoolConfig `mapstructure:"candidate_pool" yaml:"candidate_pool"`
	// MinScore overrides the minimum score threshold. Negative means inherit.
	MinScore float64 `mapstructure:"min_score" yaml:"min_score"`
}

// SearchConfig controls hybrid search behaviour.
type SearchConfig struct {
	// DefaultMode selects the search strategy used when no flag is passed.
	// Valid values: "fts" | "vector" | "hybrid". Default: "hybrid".
	DefaultMode string `mapstructure:"default_mode" yaml:"default_mode"`

	// RRF controls Reciprocal Rank Fusion parameters.
	RRF RRFConfig `mapstructure:"rrf" yaml:"rrf"`

	// CandidatePool controls how many results each leg fetches before merge.
	CandidatePool CandidatePoolConfig `mapstructure:"candidate_pool" yaml:"candidate_pool"`

	// MinScore discards merged results below this RRF score. Default: 0.0 (off).
	MinScore float64 `mapstructure:"min_score" yaml:"min_score"`

	// FallbackToFTS controls behaviour when embedding provider is unavailable.
	// If true (default), hybrid degrades to FTS-only. If false, returns error.
	FallbackToFTS bool `mapstructure:"fallback_to_fts" yaml:"fallback_to_fts"`

	// Reranker controls signal weights applied after RRF merge.
	Reranker RerankerConfig `mapstructure:"reranker" yaml:"reranker"`

	// History controls recording of executed searches (dpkms side).
	History SearchHistoryConfig `mapstructure:"history" yaml:"history"`
}

// SearchHistoryConfig controls search history recording.
type SearchHistoryConfig struct {
	// Enabled records every executed search (ctxt find, GET /search) in the
	// searching principal's history. Default: true. When false, nothing is
	// recorded; existing entries stay until cleared.
	Enabled bool `mapstructure:"enabled" yaml:"enabled"`
}

// RerankerConfig holds pluggable weight constants for the default Reranker.
// All values are additive bonuses on top of the RRF score.
type RerankerConfig struct {
	// MentionBoostPerMention is added per outbound mention on a result.
	// Default: 0.05.
	MentionBoostPerMention float64 `mapstructure:"mention_boost_per_mention" yaml:"mention_boost_per_mention"`
	// MaxMentionBoost is the ceiling for the total outbound mention bonus.
	// Default: 1.0.
	MaxMentionBoost float64 `mapstructure:"max_mention_boost" yaml:"max_mention_boost"`
	// DirectBacklinkBoost is applied when a result has ≥1 direct inbound edge.
	// Default: 0.08.
	DirectBacklinkBoost float64 `mapstructure:"direct_backlink_boost" yaml:"direct_backlink_boost"`
	// HopBacklinkBoost is applied for 2-hop entity proximity connections.
	// Default: 0.03.
	HopBacklinkBoost float64 `mapstructure:"hop_backlink_boost" yaml:"hop_backlink_boost"`
}

// DefaultSearchConfig returns the built-in search settings: the defaults
// a config file overrides, and what dpkms applies to a find request that
// leaves a setting out.
func DefaultSearchConfig() SearchConfig {
	return SearchConfig{
		DefaultMode:   "hybrid",
		RRF:           RRFConfig{K: 60, FTSWeight: 0.5, VectorWeight: 0.5},
		CandidatePool: CandidatePoolConfig{FTS: 50, Vector: 50},
		MinScore:      0,
		FallbackToFTS: true,
		History:       SearchHistoryConfig{Enabled: true},
		Reranker: RerankerConfig{
			MentionBoostPerMention: 0.05,
			MaxMentionBoost:        1.0,
			DirectBacklinkBoost:    0.08,
			HopBacklinkBoost:       0.03,
		},
	}
}

// RRFConfig controls Reciprocal Rank Fusion parameters.
type RRFConfig struct {
	// K is the rank constant (default 60). Higher values reduce the impact of top ranks.
	K int `mapstructure:"k" yaml:"k"`
	// FTSWeight is the weight applied to FTS leg scores (default 0.5).
	FTSWeight float64 `mapstructure:"fts_weight" yaml:"fts_weight"`
	// VectorWeight is the weight applied to vector leg scores (default 0.5).
	VectorWeight float64 `mapstructure:"vector_weight" yaml:"vector_weight"`
}

// CandidatePoolConfig controls how many candidates each leg returns before merge.
type CandidatePoolConfig struct {
	// FTS is the max candidates from the FTS leg. Default: 50.
	FTS int `mapstructure:"fts" yaml:"fts"`
	// Vector is the max candidates from the vector leg. Default: 50.
	Vector int `mapstructure:"vector" yaml:"vector"`
}

// RetrievalConfig controls progressive retrieval behaviour.
type RetrievalConfig struct {
	Method                 string     `mapstructure:"method" yaml:"method" json:"method"` // "rag" or "llm"
	EnableSufficiencyCheck bool       `mapstructure:"enable_sufficiency_check" yaml:"enable_sufficiency_check" json:"enable_sufficiency_check"`
	LLMProfile             string     `mapstructure:"llm_profile" yaml:"llm_profile" json:"llm_profile"`
	Categories             TierConfig `mapstructure:"categories" yaml:"categories" json:"categories"`
	Items                  TierConfig `mapstructure:"items" yaml:"items" json:"items"`
	Resources              TierConfig `mapstructure:"resources" yaml:"resources" json:"resources"`
}

// TierConfig controls a single retrieval tier.
type TierConfig struct {
	Enabled bool `mapstructure:"enabled" yaml:"enabled" json:"enabled"`
	TopK    int  `mapstructure:"top_k" yaml:"top_k" json:"top_k"`
}

// DefaultRetrievalConfig returns sensible defaults for retrieval.
func DefaultRetrievalConfig() RetrievalConfig {
	return RetrievalConfig{
		Method:                 "rag",
		EnableSufficiencyCheck: true,
		LLMProfile:             "default",
		Categories:             TierConfig{Enabled: true, TopK: 10},
		Items:                  TierConfig{Enabled: true, TopK: 20},
		Resources:              TierConfig{Enabled: true, TopK: 5},
	}
}

// BackupConfig holds settings for the backup command.
type BackupConfig struct {
	// Dir is the directory where backup archives are written.
	// Defaults to the current working directory if empty.
	Dir string `mapstructure:"dir" yaml:"dir"`

	// EncryptByDefault enables AES-256-GCM encryption for every backup
	// when true.  Equivalent to always passing --encrypt to `ctxt config backup`.
	// Passphrase is sourced from the same priority chain as the --encrypt flow:
	//   1. CTXT_BACKUP_PASSPHRASE env var
	//   2. OS keychain (ctxt.backup / passphrase)
	//   3. Interactive prompt
	EncryptByDefault bool `mapstructure:"encrypt_by_default" yaml:"encrypt_by_default"`
}

// StorageConfig represents storage configuration
type StorageConfig struct {
	Type string `mapstructure:"type" yaml:"type"`
	// DataDir is the base data directory: the run/ dir (pidfiles,
	// instance selection) and the defaults for Path and Blob.Local.Path
	// live under it. Default: the XDG data dir for contexthelp.
	DataDir string `mapstructure:"data_dir" yaml:"data_dir"`
	// Path is the SQLite database file, or the PostgreSQL connection
	// string. Default: <DataDir>/db.sqlite.
	Path string     `mapstructure:"path" yaml:"path" secret:"dsn"`
	Blob BlobConfig `mapstructure:"blob" yaml:"blob"`
	// MigrateSnapshot copies a SQLite database into backups/ beside it
	// before an open applies pending schema migrations. Default: true.
	// Postgres is never snapshotted.
	MigrateSnapshot bool `mapstructure:"migrate_snapshot" yaml:"migrate_snapshot"`
	// Encryption configures encryption at rest and KEK custody.
	Encryption StorageEncryptionConfig `mapstructure:"encryption" yaml:"encryption"`
	// Postgres configures Postgres-specific encryption-at-rest posture.
	Postgres PostgresStorageConfig `mapstructure:"postgres" yaml:"postgres"`
}

// Names of the default entries under the data directory.
const (
	// DBFileName is the default SQLite database file in the data dir.
	DBFileName = "db.sqlite"
	// BlobDirName is the default local blob directory in the data dir.
	BlobDirName = "blobs"
	// runDirName holds pidfiles and other runtime state.
	runDirName = "run"
)

// resolveDataPaths fills every storage default that derives from the
// data directory. It runs after all layers merged, so a data dir set by
// a file, env or override moves the defaults with it, while an explicit
// storage.path or storage.blob.local.path is left alone. This is the one
// place those defaults are computed.
func (s *StorageConfig) resolveDataPaths() error {
	if s.DataDir == "" {
		dir, err := DefaultDataDir()
		if err != nil {
			return err
		}
		s.DataDir = dir
	}
	if s.Path == "" {
		s.Path = filepath.Join(s.DataDir, DBFileName)
	}
	if s.Blob.Local.Path == "" {
		s.Blob.Local.Path = filepath.Join(s.DataDir, BlobDirName)
	}
	return nil
}

// BlobConfig holds configuration for the blob storage backend.
type BlobConfig struct {
	Backend   string          `mapstructure:"backend" yaml:"backend"`
	Threshold int64           `mapstructure:"threshold" yaml:"threshold"`
	Local     BlobLocalConfig `mapstructure:"local" yaml:"local"`
	S3        BlobS3Config    `mapstructure:"s3" yaml:"s3"`
}

// BlobLocalConfig configures the local filesystem blob backend.
type BlobLocalConfig struct {
	Path string `mapstructure:"path" yaml:"path"`
}

// BlobS3Config configures the S3-compatible blob backend.
type BlobS3Config struct {
	Endpoint      string        `mapstructure:"endpoint" yaml:"endpoint" secret:"dsn"`
	Region        string        `mapstructure:"region" yaml:"region"`
	Bucket        string        `mapstructure:"bucket" yaml:"bucket"`
	Prefix        string        `mapstructure:"prefix" yaml:"prefix"`
	AccessKey     string        `mapstructure:"access_key" yaml:"access_key" secret:"true"`
	SecretKey     string        `mapstructure:"secret_key" yaml:"secret_key" secret:"true"`
	UsePathStyle  bool          `mapstructure:"use_path_style" yaml:"use_path_style"`
	PresignExpiry time.Duration `mapstructure:"presign_expiry" yaml:"presign_expiry"`
	MaxRetries    int           `mapstructure:"max_retries" yaml:"max_retries"`
}

// Access classes for ServerConfig.Access. They classify who may reach
// the instance and drive load-time validation plus serve-time policy:
// non-private instances require inbound authentication.
const (
	// AccessPrivate is a loopback-only instance; no inbound auth required.
	AccessPrivate = "private"
	// AccessProtected is reachable by remote callers on a trusted
	// network; inbound auth is mandatory.
	AccessProtected = "protected"
	// AccessPublic is internet-facing; inbound auth is mandatory.
	AccessPublic = "public"
)

// Bind modes for ServerConfig.Bind: where serve's HTTP and gRPC
// listeners bind. The cookie bridge binds loopback whatever the mode.
const (
	// BindLoopback binds 127.0.0.1: only this computer can connect.
	BindLoopback = "loopback"
	// BindAll binds every interface (0.0.0.0). Requires protected or
	// public access: a private instance has no inbound auth.
	BindAll = "all"
)

// Built-in listener ports of dpkms serve, used when no flag, env var or
// config file sets one. Unlike a set port they are preferred, not
// required: serve moves off a busy default to a free port.
const (
	DefaultServerPort = 8080
	DefaultGRPCPort   = 9090
	// DefaultCookieBridgePort is the port the browser extension
	// connects to.
	DefaultCookieBridgePort = 9377
)

// Built-in defaults of dpkms serve's other settings.
const (
	// DefaultServerWorkers is the job worker count (server.workers).
	DefaultServerWorkers = 4
	// DefaultReminderInterval is how often serve checks for due
	// reminders (server.reminder_interval).
	DefaultReminderInterval = time.Minute
	// DefaultEventsHeartbeat is how often an idle GET /api/v1/events
	// stream writes a keep-alive comment (server.events_heartbeat).
	DefaultEventsHeartbeat = 15 * time.Second
	// DefaultEventsRetention is how long the event outbox keeps a row
	// (server.events_retention): the window a Last-Event-ID resume can
	// reach back over.
	DefaultEventsRetention = 7 * 24 * time.Hour

	// DefaultMaxAnalyzeBytes is server.max_analyze_bytes: 64 MiB of content.
	DefaultMaxAnalyzeBytes int64 = 64 << 20
)

// ServerConfig represents server configuration
type ServerConfig struct {
	// Port, GRPCPort and CookieBridgePort are serve's HTTP, gRPC and
	// cookie-bridge listener ports. After Load each holds its effective
	// value; PortSet, GRPCPortSet and CookieBridgePortSet report whether
	// it came from a config file, -c override or env var rather than the
	// built-in default. 0 asks for an OS-assigned port.
	Port             int  `mapstructure:"port" yaml:"port"`
	GRPCPort         int  `mapstructure:"grpc_port" yaml:"grpc_port"`
	CookieBridgePort int  `mapstructure:"cookie_bridge_port" yaml:"cookie_bridge_port"`
	Workers          int  `mapstructure:"workers" yaml:"workers"`
	Public           bool `mapstructure:"public" yaml:"public"`

	// Dev enables CORS for the Vite dev server (http://localhost:5173).
	Dev bool `mapstructure:"dev" yaml:"dev"`
	// ReminderInterval is how often serve checks for due reminders.
	ReminderInterval time.Duration `mapstructure:"reminder_interval" yaml:"reminder_interval"`
	// EventsHeartbeat is how often an idle GET /api/v1/events stream
	// writes an SSE comment line, so proxies and clients can tell a
	// quiet stream from a dead one. Zero or negative means the default.
	EventsHeartbeat time.Duration `mapstructure:"events_heartbeat" yaml:"events_heartbeat"`
	// EventsRetention is how long the event outbox keeps a row. A
	// Last-Event-ID older than that is answered 410 Gone. Zero or
	// negative means the default (7 days).
	EventsRetention time.Duration `mapstructure:"events_retention" yaml:"events_retention"`
	// Access classifies the instance: "private" (default), "protected",
	// or "public". Empty means unset; EffectiveAccess resolves the
	// default and the legacy server.public shorthand.
	Access string `mapstructure:"access" yaml:"access"`
	// Bind is where the HTTP and gRPC listeners bind: "loopback" or
	// "all". Empty follows the access class (EffectiveBind): loopback
	// for private, all for protected and public. Loopback keeps a
	// protected instance used only on this computer off the network;
	// its inbound auth is unchanged.
	Bind string `mapstructure:"bind" yaml:"bind,omitempty"`
	// MaxAnalyzeBytes caps the content of one POST /analyze or
	// /pipelines/enqueue request on a protected or public instance; the
	// body limit is this plus room for the note, data and metadata. A
	// larger body is refused with 413. 0 = unlimited. A private
	// (loopback-only) instance never caps the body.
	MaxAnalyzeBytes int64 `mapstructure:"max_analyze_bytes" yaml:"max_analyze_bytes"`
	// PublicURL is the URL people open the instance at: the base of
	// every invite and sign-in link (ADR-079 §4). Required on a
	// protected or public instance whose server.auth.sign_in lists a
	// link method, which the default does.
	PublicURL string `mapstructure:"public_url" yaml:"public_url,omitempty" secret:"false"`
	// Auth configures inbound authentication on protected and public
	// instances: the authenticator chain, the sign-in ceremonies and
	// keys declared by hash. Credentials themselves live in the
	// instance database (dpkms auth key create).
	Auth AuthConfig `mapstructure:"auth" yaml:"auth,omitempty"`
	// Topics declares what a publisher instance distributes and how
	// readers register for it (ADR-089).
	Topics TopicsConfig `mapstructure:"topics" yaml:"topics,omitempty"`
	// Limits holds per-principal limits on reads by non-owner callers.
	Limits ServerLimits `mapstructure:"limits" yaml:"limits,omitempty"`
	// Quotas declares per-principal metering quotas enforced on the
	// entity-serving surface of non-private instances. Namespace
	// entitlement grants are data (entitlement rows keyed by principal
	// ID); quotas are operator config, applied at serve start.
	Quotas []ServerQuotaConfig `mapstructure:"quotas" yaml:"quotas"`
	// AllowedHosts lists extra Host header values the HTTP server
	// answers to, for names other than 127.0.0.1 and localhost (a LAN
	// name, a reverse proxy's public host). Each entry is a host, which
	// matches on any port, or host:port. Private instances always check
	// Host (loopback names plus these); protected and public instances
	// check it only when this list is set. See ParseAllowedHost.
	AllowedHosts []string `mapstructure:"allowed_hosts" yaml:"allowed_hosts,omitempty"`
	// UI configures the web UI served at /ui on non-private instances.
	UI ServerUIConfig `mapstructure:"ui" yaml:"ui,omitempty"`

	// URL is the removed single-endpoint key. It stays only so Load can
	// detect it and fail: kit ignores unknown keys, so dropping it
	// silently would fall back to the default endpoint. Use URLs.
	URL string `mapstructure:"url" yaml:"url,omitempty" secret:"dsn"`
	// URLs is the one client-endpoint key: the dpkms instances this
	// client knows. Without a selection (--server, --instance,
	// CTXT_INSTANCE, `ctxt instance use`) clients talk to the first
	// entry and never to the others: those are reachable only by name
	// or --server. Layers replace the list whole: the closest layer
	// that sets it wins. Each entry is a bare URL string or a
	// {name, url, token} mapping (see ServerEndpoint). Validated at
	// load: a malformed entry or name fails the load.
	URLs []ServerEndpoint `mapstructure:"urls" yaml:"urls,omitempty"`
	// Token is the default bearer token clients attach to requests
	// against instances whose URLs entry carries no token of its own.
	// Empty = unauthenticated.
	Token string `mapstructure:"token" yaml:"token,omitempty" secret:"true"`

	// portsSet records which listener ports a layer above the built-in
	// defaults set; filled by Load.
	portsSet struct{ http, grpc, cookieBridge bool }
}

// PortSet reports whether Port was set by a config file, -c override or
// CH_SERVER_PORT rather than left at DefaultServerPort.
func (s ServerConfig) PortSet() bool { return s.portsSet.http }

// GRPCPortSet reports whether GRPCPort was set by a config file, -c
// override or CH_GRPC_PORT rather than left at DefaultGRPCPort.
func (s ServerConfig) GRPCPortSet() bool { return s.portsSet.grpc }

// CookieBridgePortSet reports whether CookieBridgePort was set by a
// config file, -c override or CH_COOKIE_BRIDGE_PORT rather than left at
// DefaultCookieBridgePort.
func (s ServerConfig) CookieBridgePortSet() bool { return s.portsSet.cookieBridge }

// portUnset marks a listener port no layer has set yet. Load seeds the
// ports with it before merging files, env and overrides; whatever is
// still portUnset afterwards takes its built-in default. No YAML file or
// env var plausibly carries this value, and 0 cannot serve as the
// marker because it means "OS-assigned port".
const portUnset = math.MinInt

// seedListenPorts marks every listener port unset.
func (s *ServerConfig) seedListenPorts() {
	s.Port, s.GRPCPort, s.CookieBridgePort = portUnset, portUnset, portUnset
}

// resolveListenPorts gives each port still unset its built-in default
// and records which ones a layer set.
func (s *ServerConfig) resolveListenPorts() {
	resolve := func(port *int, def int) bool {
		if *port == portUnset {
			*port = def
			return false
		}
		return true
	}
	s.portsSet.http = resolve(&s.Port, DefaultServerPort)
	s.portsSet.grpc = resolve(&s.GRPCPort, DefaultGRPCPort)
	s.portsSet.cookieBridge = resolve(&s.CookieBridgePort, DefaultCookieBridgePort)
}

// StepsConfig locates external pipeline steps.
type StepsConfig struct {
	// Path is the external steps directory serve loads. Empty means
	// ~/.config/contexthelp/steps.
	Path string `mapstructure:"path" yaml:"path"`
}

// ServerUIConfig configures the web UI.
type ServerUIConfig struct {
	// Session bounds browser sessions minted by `ctxt ui open`.
	Session UISessionConfig `mapstructure:"session" yaml:"session,omitempty"`
}

// UISessionConfig bounds web UI browser sessions. Zero values take the
// defaults: idle 12h, max 168h (7 days).
type UISessionConfig struct {
	// IdleTTL ends a session this long after its last request.
	IdleTTL time.Duration `mapstructure:"idle_ttl" yaml:"idle_ttl,omitempty"`
	// MaxTTL ends a session this long after sign-in, however active.
	MaxTTL time.Duration `mapstructure:"max_ttl" yaml:"max_ttl,omitempty"`
}

// ServerQuotaConfig caps one principal's metered usage of the
// entity-serving surface for one event type per billing period
// (calendar month, UTC).
type ServerQuotaConfig struct {
	// Principal is the authenticated principal ID the quota applies to.
	Principal string `mapstructure:"principal" yaml:"principal"`
	// Event is the metered event type: entity_resolve | content_pull |
	// taxonomy_sync.
	Event string `mapstructure:"event" yaml:"event"`
	// Limit is the hard cap per billing period; 0 = unlimited.
	Limit int `mapstructure:"limit" yaml:"limit"`
	// WarnAt is the usage count that triggers a warning log
	// (0 = default 80% of Limit).
	WarnAt int `mapstructure:"warn_at" yaml:"warn_at"`
}

// EffectiveAccess resolves the instance access class. An explicit
// server.access always wins; the legacy server.public flag is shorthand
// for "public" when access is unset (deprecated, flagged by lint);
// otherwise the default is private.
func (s ServerConfig) EffectiveAccess() string {
	if s.Access != "" {
		return s.Access
	}
	if s.Public {
		return AccessPublic
	}
	return AccessPrivate
}

// EffectiveBind resolves the bind mode of an instance whose effective
// access class is access: server.bind when set, else loopback for a
// private instance and all for protected and public ones.
func (s ServerConfig) EffectiveBind(access string) string {
	if s.Bind != "" {
		return s.Bind
	}
	if access == AccessPrivate {
		return BindLoopback
	}
	return BindAll
}

// Authenticators server.auth.methods may list (ADR-079 §2). Carried
// methods present a credential the client chose for the request;
// ambient ones ride along with every request a browser or proxy sends.
const (
	// AuthMethodAPIKey authenticates an API key in Authorization: Bearer
	// or X-API-Key. Mandatory: every instance keeps a way in for the
	// CLI and for bootstrap.
	AuthMethodAPIKey = "api_key"
	// AuthMethodSession authenticates the web UI session cookie.
	AuthMethodSession = "session"
)

// AuthMethods lists the authenticators this build implements.
var AuthMethods = []string{AuthMethodAPIKey, AuthMethodSession}

// ReservedAuthMethods are named by ADR-079 but not yet implemented;
// listing one fails validation naming it.
var ReservedAuthMethods = []string{"proxy", "mtls", "jwt"}

// Sign-in ceremonies server.auth.sign_in may list: the ways a browser
// session gets minted (ADR-079 §2).
const (
	// AuthSignInInvite redeems a single-use invite link.
	AuthSignInInvite = "invite"
	// AuthSignInLink redeems a single-use sign-in link for an existing
	// principal.
	AuthSignInLink = "link"
)

// AuthSignIns lists the ceremonies this build implements.
var AuthSignIns = []string{AuthSignInInvite, AuthSignInLink, AuthSignInSignup}

// ReservedAuthSignIns are named by ADR-079 but not yet implemented.
var ReservedAuthSignIns = []string{"passkey", "oidc"}

// DefaultAuthMethods and DefaultAuthSignIn are what a protected or
// public instance gets when the lists are unset.
var (
	DefaultAuthMethods = []string{AuthMethodAPIKey, AuthMethodSession}
	DefaultAuthSignIn  = []string{AuthSignInInvite, AuthSignInLink}
)

// AuthConfig configures inbound authentication on protected and public
// instances (ADR-079). A private instance ignores it.
type AuthConfig struct {
	// Methods are the authenticators tried on every request. Carried
	// methods run before ambient ones whatever the order here; within
	// each group this order applies. Unset means DefaultAuthMethods;
	// api_key is always required.
	Methods []string `mapstructure:"methods" yaml:"methods,omitempty"`
	// SignIn are the ceremonies allowed to mint a browser session. Unset
	// means DefaultAuthSignIn; an empty list disables every ceremony.
	SignIn []string `mapstructure:"sign_in" yaml:"sign_in,omitempty"`
	// Keys declares API keys by hash, for infrastructure as code. A key
	// written here in the clear is refused by validation.
	Keys []AuthKeyConfig `mapstructure:"keys" yaml:"keys,omitempty"`
	// Links configures emailed links (ADR-079 §2, ADR-089 §8).
	Links LinksConfig `mapstructure:"links" yaml:"links,omitempty"`
}

// AuthKeyConfig is one API key declared by hash (ADR-079 §4): the
// api_key method accepts a presented key whose SHA-256 matches Hash and
// resolves it to Principal.
type AuthKeyConfig struct {
	// Hash is "sha256:" followed by the hex SHA-256 of the key itself:
	// printf %s "$KEY" | sha256sum. Never the key.
	Hash string `mapstructure:"hash" yaml:"hash"`
	// Principal is the id of the principal the key acts for: owner, or a
	// prn_ id the registry holds.
	Principal string `mapstructure:"principal" yaml:"principal"`
	// Roles narrows the key to these role bundles; empty means the
	// principal's own roles. A key never reaches past its principal.
	Roles []string `mapstructure:"roles" yaml:"roles,omitempty"`
	// Expires, when set, is when the key stops working: an RFC 3339
	// time, or a date (2026-12-31), which expires at the end of that
	// day, UTC.
	Expires string `mapstructure:"expires" yaml:"expires,omitempty"`
}

// ExpiresAt parses Expires; zero when unset.
func (k AuthKeyConfig) ExpiresAt() (time.Time, error) {
	s := strings.TrimSpace(k.Expires)
	if s == "" {
		return time.Time{}, nil
	}
	if day, err := time.Parse(time.DateOnly, s); err == nil {
		return day.AddDate(0, 0, 1), nil
	}
	at, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("expires %q: give an RFC 3339 time or a date (2026-12-31)", k.Expires)
	}
	return at.UTC(), nil
}

// AuthRoles are the roles a principal or a declared key may carry:
// the verb roles, most to least privileged, then the approval roles
// (ADR-083). The scope each one grants lives in internal/auth.
var AuthRoles = []string{"admin", "writer", "reader", "steward-requester", "steward-approver", "share-approver"}

// EffectiveMethods returns Methods, or DefaultAuthMethods when unset.
func (a AuthConfig) EffectiveMethods() []string {
	if a.Methods == nil {
		return slices.Clone(DefaultAuthMethods)
	}
	return slices.Clone(a.Methods)
}

// EffectiveSignIn returns SignIn, or DefaultAuthSignIn when unset. An
// explicit empty list stays empty: no ceremony may mint a session.
func (a AuthConfig) EffectiveSignIn() []string {
	if a.SignIn == nil {
		return slices.Clone(DefaultAuthSignIn)
	}
	return slices.Clone(a.SignIn)
}

// NeedsPublicURL reports whether the effective sign-in list holds a
// method that builds links, which server.public_url is the base of.
func (a AuthConfig) NeedsPublicURL() bool {
	for _, m := range a.EffectiveSignIn() {
		if m == AuthSignInInvite || m == AuthSignInLink || m == AuthSignInSignup {
			return true
		}
	}
	return false
}

// ServerEndpoint is one client-routing target: a dpkms base URL plus an
// optional bearer token overriding the server.token default for that
// instance, and an optional name that --instance, CTXT_INSTANCE and
// `ctxt instance use` select it by. In YAML an entry is either a bare
// string URL (no name, no token) or a mapping:
//
//	server:
//	  urls:
//	    - http://127.0.0.1:8080
//	    - name: home
//	      url: https://primary.example.net:7700
//	      token: s3cret
type ServerEndpoint struct {
	Name  string `mapstructure:"name,omitempty" yaml:"name,omitempty"`
	URL   string `mapstructure:"url" yaml:"url" secret:"dsn"`
	Token string `mapstructure:"token,omitempty" yaml:"token,omitempty" secret:"true"`
}

// UnmarshalYAML accepts both entry forms: a bare string URL and a
// {name, url, token} mapping. A name key that is present must not be
// empty.
func (e *ServerEndpoint) UnmarshalYAML(node *yaml.Node) error {
	switch node.Kind {
	case yaml.ScalarNode:
		*e = ServerEndpoint{}
		return node.Decode(&e.URL)
	case yaml.MappingNode:
		type plain ServerEndpoint
		var p plain
		if err := node.Decode(&p); err != nil {
			return err
		}
		for i := 0; i+1 < len(node.Content); i += 2 {
			if node.Content[i].Value == "name" && strings.TrimSpace(node.Content[i+1].Value) == "" {
				return fmt.Errorf("server.urls entry %q: name is empty; drop the key or give the entry a name", p.URL)
			}
		}
		*e = ServerEndpoint(p)
		return nil
	default:
		return fmt.Errorf("server.urls entry must be a URL string or a {name, url, token} mapping")
	}
}

// MarshalYAML writes the bare-string form back when the entry has neither
// a name nor a token, so a config saved by a command keeps its original
// shape.
func (e ServerEndpoint) MarshalYAML() (any, error) {
	if e.Token == "" && e.Name == "" {
		return e.URL, nil
	}
	type plain ServerEndpoint
	return plain(e), nil
}

// ProfileConfig represents profile configuration
type ProfileConfig struct {
	Default  string                  `mapstructure:"default" yaml:"default"`
	Profiles map[string]FocusProfile `mapstructure:"profiles" yaml:"profiles"`
}

// FocusProfile is a named configuration preset for a specific role or project.
type FocusProfile struct {
	// Default marks this profile as the server default. At most one profile
	// may have Default: true; it is equivalent to setting profile.default in
	// the top-level config. If both are set they must agree.
	Default bool `mapstructure:"default" yaml:"default,omitempty"`
	// Description is a human-readable label shown in ctxt profile list.
	Description string `mapstructure:"description" yaml:"description"`
	// Tags is the default tag set pre-populated when this profile is active.
	Tags []string `mapstructure:"tags" yaml:"tags"`
	// MentionNamespaces constrains which @namespaces are surfaced in results.
	MentionNamespaces []string `mapstructure:"mention_namespaces" yaml:"mention_namespaces"`
	// RerankBoosts maps entity types to a boost factor (1.0 = no boost).
	RerankBoosts map[string]float64 `mapstructure:"rerank_boosts" yaml:"rerank_boosts"`
	// SearchStrategy overrides global search config for this profile.
	// Zero/empty fields inherit from the global search config.
	SearchStrategy ProfileSearchStrategy `mapstructure:"search_strategy" yaml:"search_strategy"`
	// Schema holds per-profile entity/topic vocabulary and classification rules.
	Schema ProfileSchema `mapstructure:"schema" yaml:"schema,omitempty"`
}

// ProfileSchema defines per-profile vocabulary constraints for metadata extraction.
type ProfileSchema struct {
	// Version is incremented on each schema mutation.
	Version int `mapstructure:"version" yaml:"version" json:"version"`
	// EntityTypes constrains the "type" field during metadata extraction.
	EntityTypes []string `mapstructure:"entity_types" yaml:"entity_types" json:"entity_types"`
	// TopicVocabulary constrains extracted topics to this vocabulary.
	TopicVocabulary []string `mapstructure:"topic_vocabulary" yaml:"topic_vocabulary" json:"topic_vocabulary"`
	// ClassificationRules map regex patterns to entity types.
	ClassificationRules []ClassificationRule `mapstructure:"classification_rules" yaml:"classification_rules" json:"classification_rules"`
}

// ClassificationRule maps a regex pattern to an entity type.
type ClassificationRule struct {
	Pattern string `mapstructure:"pattern" yaml:"pattern" json:"pattern"`
	Type    string `mapstructure:"type" yaml:"type" json:"type"`
}

// RegistriesGlobalConfig holds registry-wide settings that apply to all registries.
type RegistriesGlobalConfig struct {
	// RequireSignatures requires that every registry must declare a public_key and
	// that each sync response carries a valid Ed25519 signature.
	// Default: false (registries without a public_key are still allowed).
	RequireSignatures bool `mapstructure:"require_signatures" yaml:"require_signatures"`
}

// RegistryAuthType enumerates supported auth mechanisms.
type RegistryAuthType string

const (
	// RegistryAuthBearer uses an HTTP Bearer token.
	RegistryAuthBearer RegistryAuthType = "bearer"
	// RegistryAuthAPIKey uses a static API key header.
	RegistryAuthAPIKey RegistryAuthType = "api_key"
	// RegistryAuthOAuth2 uses an OAuth2 access token.
	RegistryAuthOAuth2 RegistryAuthType = "oauth2"
)

// DefaultRegistryAPIKeyHeader is the header api_key auth uses when
// header_name is unset.
const DefaultRegistryAPIKeyHeader = "X-API-Key"

// Known reports whether t is a supported auth mechanism. The empty type
// (no auth block) is not one: such a registry is public.
func (t RegistryAuthType) Known() bool {
	switch t {
	case RegistryAuthBearer, RegistryAuthAPIKey, RegistryAuthOAuth2:
		return true
	}
	return false
}

// RegistryAuthConfig holds auth metadata for a registry.
// Tokens are NEVER stored here — they live in the OS keychain.
//
// A registry with a Type gets its stored token (ctxt registry login) on
// every request to its host: bearer and oauth2 as "Authorization: Bearer
// <token>", api_key as "<HeaderName>: <token>". A registry without one is
// public: no token is looked up or sent.
type RegistryAuthConfig struct {
	// Type selects the auth mechanism: bearer | api_key | oauth2.
	// oauth2 sends a stored access token as a bearer token; there is no
	// refresh flow.
	Type RegistryAuthType `mapstructure:"type" yaml:"type"`
	// HeaderName overrides the HTTP header used for api_key auth.
	// Defaults to "X-API-Key". Ignored for bearer and oauth2 types.
	HeaderName string `mapstructure:"header_name,omitempty" yaml:"header_name,omitempty"`
}

// RegistrySyncMode controls how much content is fetched during a registry sync.
// "full" (default) fetches complete entity definitions.
// "thin" fetches only the entity index (IDs, slugs, titles, version hashes) and taxonomy.
type RegistrySyncMode string

const (
	RegistrySyncModeFull RegistrySyncMode = "full"
	RegistrySyncModeThin RegistrySyncMode = "thin"
)

// RegistryTrustLevel defines how much authority a registry has over the local graph.
//
//   - trusted   — may define entities, aliases, and overwrite local entities.
//   - untrusted — may be queried for lookup but entity writes require user approval.
//   - sandboxed — isolated; no writes to the local graph at all; lookup only.
type RegistryTrustLevel string

const (
	// RegistryTrustLevelTrusted grants full write access to the local graph.
	RegistryTrustLevelTrusted RegistryTrustLevel = "trusted"
	// RegistryTrustLevelUntrusted allows lookup but entities need approval before write.
	RegistryTrustLevelUntrusted RegistryTrustLevel = "untrusted"
	// RegistryTrustLevelSandboxed read-only; no graph writes regardless of approval.
	RegistryTrustLevelSandboxed RegistryTrustLevel = "sandboxed"
)

// RegistryConfig represents a registry configuration
type RegistryConfig struct {
	Name     string             `mapstructure:"name"      yaml:"name"`
	URL      string             `mapstructure:"url"       yaml:"url" secret:"dsn"`
	Auth     RegistryAuthConfig `mapstructure:"auth,omitempty" yaml:"auth,omitempty"`
	SyncMode RegistrySyncMode   `mapstructure:"sync_mode" yaml:"sync_mode"`
	// TrustLevel controls what the registry is allowed to do to the local graph.
	// Default (empty) is treated as "untrusted".
	// Valid values: "trusted" | "untrusted" | "sandboxed".
	TrustLevel RegistryTrustLevel `mapstructure:"trust_level,omitempty" yaml:"trust_level,omitempty"`
	// EntitlementURL is the endpoint to call before sync to verify access.
	// When empty, no entitlement check is performed.
	// Typically populated at runtime from the registry manifest; can also be
	// declared explicitly in config for override scenarios.
	EntitlementURL string `mapstructure:"entitlement_url,omitempty" yaml:"entitlement_url,omitempty" secret:"dsn"`
}

// EffectiveTrustLevel returns the trust level with a safe default of untrusted.
func (r RegistryConfig) EffectiveTrustLevel() RegistryTrustLevel {
	switch r.TrustLevel {
	case RegistryTrustLevelTrusted, RegistryTrustLevelUntrusted, RegistryTrustLevelSandboxed:
		return r.TrustLevel
	default:
		return RegistryTrustLevelUntrusted
	}
}

// I18nConfig represents i18n configuration
type I18nConfig struct {
	Enabled            bool     `mapstructure:"enabled" yaml:"enabled"`
	PreferredLanguages []string `mapstructure:"preferred_languages" yaml:"preferred_languages"`
	AutoTranslate      bool     `mapstructure:"auto_translate" yaml:"auto_translate"`
	TranslateTags      bool     `mapstructure:"translate_tags" yaml:"translate_tags"`
}

// Built-in local Ollama models for the LLM and vision roles. They are
// defaults for local backends only: a hosted backend never receives them
// as its model name.
const (
	DefaultLLMModel    = "llama3"
	DefaultVisionModel = "qwen2.5vl:7b"
)

// Bounds of one model call (providers.<role>.timeout of the llm, vision
// and summarization roles, and the --llm-timeout flag): the default, and
// the range a configured value must fall in. A slow local reasoning model
// may need more than the default; a value past the maximum is a typo or a
// run that should be split, not a call to wait for.
const (
	DefaultLLMCallTimeout = 10 * time.Minute
	MinLLMCallTimeout     = time.Second
	MaxLLMCallTimeout     = 2 * time.Hour
)

// TimeoutRoles are the provider roles whose calls go to a model under one
// deadline each, and so read providers.<role>.timeout.
var TimeoutRoles = []string{"llm", "vision", "summarization"}

// ValidateLLMCallTimeout reports why d cannot bound a model call: it is
// below MinLLMCallTimeout (a bare number is nanoseconds) or past
// MaxLLMCallTimeout. 0 is "unset" to config, not a value; callers that
// accept unset check it first.
func ValidateLLMCallTimeout(d time.Duration) error {
	switch {
	case d < MinLLMCallTimeout:
		return fmt.Errorf("must be a duration of at least %s (for example 30m), got %s", MinLLMCallTimeout, d)
	case d > MaxLLMCallTimeout:
		return fmt.Errorf("must be at most %s, got %s", MaxLLMCallTimeout, d)
	}
	return nil
}

// ValidateCallTimeoutVsStale reports why d cannot bound a call of a job
// that runs under staleTimeout (jobs.stale_timeout): an ingest job holds no
// lease heartbeat, so one running past staleTimeout is requeued and runs
// twice. staleTimeout <= 0 means none is configured and passes.
func ValidateCallTimeoutVsStale(d, staleTimeout time.Duration) error {
	if staleTimeout > 0 && d >= staleTimeout {
		return fmt.Errorf("must be less than jobs.stale_timeout (%s), got %s: a call that long outlives the job's lease, so the job is requeued and runs twice; lower it or raise jobs.stale_timeout", staleTimeout, d)
	}
	return nil
}

// defaultOllamaEndpoint is the built-in endpoint of the LLM and vision
// roles: a local Ollama.
const defaultOllamaEndpoint = "http://localhost:11434"

// ProvidersConfig controls backend selection for each provider type.
// "auto" means local: a local backend, or unavailable. Hosted backends
// (openai, anthropic, gemini, openrouter) run only when named.
type ProvidersConfig struct {
	Video         ProviderBackendConfig `mapstructure:"video" yaml:"video"`
	Document      ProviderBackendConfig `mapstructure:"document" yaml:"document"`
	OCR           ProviderBackendConfig `mapstructure:"ocr" yaml:"ocr"`
	Transcription ProviderBackendConfig `mapstructure:"transcription" yaml:"transcription"`
	Vision        ProviderBackendConfig `mapstructure:"vision" yaml:"vision"`
	Diarization   ProviderBackendConfig `mapstructure:"diarization" yaml:"diarization"`
	Frames        ProviderBackendConfig `mapstructure:"frames" yaml:"frames"`
	Summarization ProviderBackendConfig `mapstructure:"summarization" yaml:"summarization"`
	LLM           ProviderBackendConfig `mapstructure:"llm" yaml:"llm"`
	// Content is the model `ctxt content` generates with (ADR-090). Unset,
	// the llm provider serves it.
	Content   ContentProviderConfig   `mapstructure:"content" yaml:"content,omitempty"`
	Embedding EmbeddingProviderConfig `mapstructure:"embedding" yaml:"embedding"`
	// Suggest bounds the model suggestions ask (providers.llm) about a
	// capture draft before it is submitted.
	Suggest SuggestProviderConfig `mapstructure:"suggest" yaml:"suggest,omitempty"`
	// LocalHosts are host names the operator declares local: an endpoint
	// on one of them counts as on this network, like a private address,
	// for gating, call cost and --budget. An entry is a host name
	// ("ollama", "gpu.lan", case-insensitive, trailing dot ignored) or a
	// leading-dot suffix (".lan" matches "gpu.lan", not "lan"); names are
	// never looked up. IPs, URLs, ports and wildcards are refused at load.
	LocalHosts []string `mapstructure:"local_hosts" yaml:"local_hosts,omitempty"`
}

// SuggestProviderConfig is providers.suggest. Draft text goes to the
// providers.llm model (suggestions) or the default embedding model
// (related and seen-before) only when it is local (loopback, the
// private network or providers.local_hosts), unless AllowHosted is set.
type SuggestProviderConfig struct {
	// AllowHosted lets draft text reach a hosted providers.llm backend
	// (openai, anthropic, or an ollama or openai-compatible endpoint that
	// is not local) and a hosted embedder (an embedding endpoint that is
	// not local). Default false: with a hosted backend, suggestions are
	// existing values only and suggest answers report embedding none.
	AllowHosted bool `mapstructure:"allow_hosted,omitempty" yaml:"allow_hosted,omitempty"`
}

// ContentProviderConfig is the providers.content block: the model content
// generation runs on, with the same backends, key handling and timeout as
// providers.llm, and its own egress rule. It is not a pipeline step, so a
// per-pipeline override never applies to it.
type ContentProviderConfig struct {
	// Backend, Model, Endpoint and APIKeyEnv are as in providers.llm.
	Backend   string `mapstructure:"backend,omitempty" yaml:"backend,omitempty"`
	Model     string `mapstructure:"model,omitempty" yaml:"model,omitempty"`
	Endpoint  string `mapstructure:"endpoint,omitempty" yaml:"endpoint,omitempty" secret:"dsn"`
	APIKeyEnv string `mapstructure:"api_key_env,omitempty" yaml:"api_key_env,omitempty" secret:"false"`
	// Timeout bounds one call; 0 means DefaultLLMCallTimeout.
	Timeout time.Duration `mapstructure:"timeout,omitempty" yaml:"timeout,omitempty"`
	// ContextChars caps the source text packed into one generation call,
	// in characters; 0 means DefaultContentContextChars.
	ContextChars int `mapstructure:"context_chars,omitempty" yaml:"context_chars,omitempty"`
	// Egress says what a hosted backend may be sent.
	Egress ContentEgressConfig `mapstructure:"egress,omitempty" yaml:"egress,omitempty"`
}

// DefaultContentContextChars is the source text budget of one generation
// call when providers.content.context_chars sets none.
const DefaultContentContextChars = 60000

// ContentEgressConfig is providers.content.egress. A hosted backend (a
// vendor API, or an endpoint off this machine's private network) is never
// sent an object of the personal class or an encrypted object unless
// listed here; the settings have no effect on a local backend.
type ContentEgressConfig struct {
	// AllowClasses are content classes sent to a hosted backend despite
	// the default drop (personal).
	AllowClasses []string `mapstructure:"allow_classes,omitempty" yaml:"allow_classes,omitempty"`
	// AllowEncrypted sends encrypted objects (decrypted) to a hosted
	// backend.
	AllowEncrypted bool `mapstructure:"allow_encrypted,omitempty" yaml:"allow_encrypted,omitempty"`
}

// Set reports whether the block names a model of its own: any of backend,
// model, endpoint or api_key_env. Unset, content generation uses the
// providers.llm provider (the egress rule still applies).
func (c ContentProviderConfig) Set() bool {
	return c.Backend != "" || c.Model != "" || c.Endpoint != "" || c.APIKeyEnv != ""
}

// Backend returns the block as the backend config the provider factory
// builds a model from.
func (c ContentProviderConfig) BackendConfig() ProviderBackendConfig {
	return ProviderBackendConfig{
		Backend: c.Backend, Model: c.Model, Endpoint: c.Endpoint,
		APIKeyEnv: c.APIKeyEnv, Timeout: c.Timeout,
	}
}

// EmbeddingProviderConfig is the config-file layer of the embedding
// provider (providers.embedding). Every field is optional: an empty value
// (or a zero Dimension) means "not set here" and the resolver in
// internal/embeddings falls through to the next layer. The effective
// provider is never read from this struct directly; it is resolved from
// flags, env, -c overrides, the model registry, this block and built-in
// defaults, per field.
type EmbeddingProviderConfig struct {
	// Backend selects the provider implementation (e.g. "ollama").
	Backend string `mapstructure:"backend,omitempty" yaml:"backend,omitempty"`
	// Model is the provider-side model name (e.g. "nomic-embed-text").
	Model string `mapstructure:"model,omitempty" yaml:"model,omitempty"`
	// Endpoint is the provider base URL (e.g. "http://localhost:11434").
	Endpoint string `mapstructure:"endpoint,omitempty" yaml:"endpoint,omitempty" secret:"dsn"`
	// APIKeyEnv names the environment variable that holds the API key.
	// It is the variable NAME, never the key itself.
	APIKeyEnv string `mapstructure:"api_key_env,omitempty" yaml:"api_key_env,omitempty" secret:"false"`
	// Dimension is the expected vector dimension; 0 means unknown.
	Dimension int `mapstructure:"dimension,omitempty" yaml:"dimension,omitempty"`
	// QueryPrefixes says, per model, that it is embedded the whole question
	// behind a prefix. An entry replaces the built-in one of a known model;
	// stored content is never prefixed.
	QueryPrefixes []QueryPrefix `mapstructure:"query_prefixes,omitempty" yaml:"query_prefixes,omitempty"`
}

// QueryPrefix is one providers.embedding.query_prefixes entry.
type QueryPrefix struct {
	// Model is the provider-side model name, with or without its tag.
	Model string `mapstructure:"model" yaml:"model"`
	// Prefix is put in front of each question; it may be empty.
	Prefix string `mapstructure:"prefix" yaml:"prefix"`
}

// ProviderBackendConfig selects which backend to use for a provider.
type ProviderBackendConfig struct {
	Backend string `mapstructure:"backend" yaml:"backend"`
	// Model overrides the default model for LLM-based providers (vision, transcription via ollama).
	Model string `mapstructure:"model,omitempty" yaml:"model,omitempty"`
	// Endpoint overrides the default API endpoint (e.g. Ollama URL).
	Endpoint string `mapstructure:"endpoint,omitempty" yaml:"endpoint,omitempty" secret:"dsn"`
	// APIKeyEnv names the secret (the secrets store, then the environment
	// variable of that name) holding the API key of an openai-compatible
	// llm or summarization server that wants one. It is a name, never the
	// key itself. Empty:
	// no key is sent. No other backend reads it.
	APIKeyEnv string `mapstructure:"api_key_env,omitempty" yaml:"api_key_env,omitempty" secret:"false"`
	// Language sets a default language hint (e.g. for OCR, transcription).
	Language string `mapstructure:"language,omitempty" yaml:"language,omitempty"`
	// The fields below belong to one role each (prompt_template and num_ctx
	// to summarization; the rest to frames) and are ignored on any other.
	//
	// PromptTemplate replaces the built-in prompt of a summarization
	// backend. text/template with .Text, .Medium and .Language; it must
	// use .Text.
	PromptTemplate string `mapstructure:"prompt_template,omitempty" yaml:"prompt_template,omitempty"`
	// MinFPS and MaxFPS bound the frame rate of the frames role; 0 means
	// unset. When both are unset the built-in bounds apply.
	MinFPS float64 `mapstructure:"min_fps,omitempty" yaml:"min_fps,omitempty"`
	MaxFPS float64 `mapstructure:"max_fps,omitempty" yaml:"max_fps,omitempty"`
	// SceneDetection turns scene-change frame selection on or off for the
	// frames role; unset means on.
	SceneDetection *bool `mapstructure:"scene_detection,omitempty" yaml:"scene_detection,omitempty"`
	// SceneThreshold is the change score, 0 to 1, that counts as a scene
	// change; 0 means the backend's default. The scale is the backend's
	// own: one value can select different frames on different backends.
	SceneThreshold float64 `mapstructure:"scene_threshold,omitempty" yaml:"scene_threshold,omitempty"`
	// MaxFrames caps the frames of the frames role; 0 means 200.
	MaxFrames int `mapstructure:"max_frames,omitempty" yaml:"max_frames,omitempty"`
	// MaxDimension scales frames down to this many pixels on the longest
	// side; 0 means 1280.
	MaxDimension int `mapstructure:"max_dimension,omitempty" yaml:"max_dimension,omitempty"`
	// NumCtx is the context window, in tokens, a summarization backend
	// asks Ollama for; 0 leaves it to the model.
	NumCtx int `mapstructure:"num_ctx,omitempty" yaml:"num_ctx,omitempty"`
	// Timeout bounds one call of the llm, vision or summarization role
	// (TimeoutRoles), a Go duration such as 30m; 0 means
	// DefaultLLMCallTimeout. No other role reads it.
	Timeout time.Duration `mapstructure:"timeout,omitempty" yaml:"timeout,omitempty"`

	// defaulted records which of Model and Endpoint hold a built-in
	// default no layer set; filled by WithLLMDefaults.
	defaulted struct{ model, endpoint bool }
}

// ModelDefaulted reports whether Model is the built-in default
// (DefaultLLMModel) because no config file, env var, -c override or
// per-pipeline override set it.
func (b ProviderBackendConfig) ModelDefaulted() bool { return b.defaulted.model }

// EndpointDefaulted reports whether Endpoint is the built-in default
// (Ollama's URL) because no config file, env var, -c override or
// per-pipeline override set it.
func (b ProviderBackendConfig) EndpointDefaulted() bool { return b.defaulted.endpoint }

// withoutDefaults returns b with a defaulted Model and Endpoint cleared and
// unmarked: what a layer set, without what WithLLMDefaults filled in.
func (b ProviderBackendConfig) withoutDefaults() ProviderBackendConfig {
	if b.defaulted.model {
		b.Model, b.defaulted.model = "", false
	}
	if b.defaulted.endpoint {
		b.Endpoint, b.defaulted.endpoint = "", false
	}
	return b
}

// WithLLMDefaults returns b with an empty Model and Endpoint given the
// built-in local Ollama defaults, marked as defaults. Load applies it to
// providers.llm once every layer has merged, so a backend that is not
// Ollama can tell the operator's values from Ollama's defaults.
func (b ProviderBackendConfig) WithLLMDefaults() ProviderBackendConfig {
	if b.Model == "" {
		b.Model, b.defaulted.model = DefaultLLMModel, true
	}
	if b.Endpoint == "" {
		b.Endpoint, b.defaulted.endpoint = defaultOllamaEndpoint, true
	}
	return b
}

// hostedBackends are the backends that send data to a hosted API. Their
// model names and endpoints mean nothing to a local backend and the other
// way round.
var hostedBackends = []string{"openai", "anthropic", "gemini", "openrouter"}

// ownServerBackends call a server of the operator's that is not Ollama:
// an Ollama model name or endpoint means nothing to it either.
var ownServerBackends = []string{"openai-compatible"}

// Overlay returns b with every non-empty field of o applied: a
// per-pipeline override changes only what it sets and inherits the rest.
// Exception: an override that moves the role across the hosted/local
// line, to a different hosted backend, or to or from openai-compatible,
// drops the base's model, endpoint, api_key_env, language and num_ctx, so
// they are not sent to a backend they were not written for.
// Backend-independent settings (prompt template, frame selection) are still
// inherited.
func (b ProviderBackendConfig) Overlay(o ProviderBackendConfig) ProviderBackendConfig {
	crosses := func(backend string) bool {
		return slices.Contains(hostedBackends, backend) || slices.Contains(ownServerBackends, backend)
	}
	if o.Backend != "" && o.Backend != b.Backend && (crosses(o.Backend) || crosses(b.Backend)) {
		b.Model, b.Endpoint, b.APIKeyEnv, b.Language, b.NumCtx = "", "", "", "", 0
		b.defaulted.model, b.defaulted.endpoint = false, false
	}
	if o.Backend != "" {
		b.Backend = o.Backend
	}
	if o.Model != "" {
		b.Model, b.defaulted.model = o.Model, false
	}
	if o.Endpoint != "" {
		b.Endpoint, b.defaulted.endpoint = o.Endpoint, false
	}
	if o.APIKeyEnv != "" {
		b.APIKeyEnv = o.APIKeyEnv
	}
	if o.Language != "" {
		b.Language = o.Language
	}
	if o.PromptTemplate != "" {
		b.PromptTemplate = o.PromptTemplate
	}
	if o.MinFPS != 0 {
		b.MinFPS = o.MinFPS
	}
	if o.MaxFPS != 0 {
		b.MaxFPS = o.MaxFPS
	}
	if o.SceneDetection != nil {
		v := *o.SceneDetection
		b.SceneDetection = &v
	}
	if o.SceneThreshold != 0 {
		b.SceneThreshold = o.SceneThreshold
	}
	if o.MaxFrames != 0 {
		b.MaxFrames = o.MaxFrames
	}
	if o.MaxDimension != 0 {
		b.MaxDimension = o.MaxDimension
	}
	if o.NumCtx != 0 {
		b.NumCtx = o.NumCtx
	}
	if o.Timeout != 0 {
		b.Timeout = o.Timeout
	}
	return b
}

// Load loads the configuration from file and environment variables.
//
// bin selects the per-binary config file under the shared `contexthelp/`
// namespace. Pass "ctxt" or "dpkms" — the cascade then looks for
// `contexthelp/<bin>.yaml` at every layer.
//
// cfgFile, when non-empty, takes precedence over the cascade and is loaded
// as the sole file source. When empty the legacy CTXT_CONFIG env var is
// honored, and otherwise the system → user → project cascade is walked.
//
// For -c/--config CLI integration prefer LoadWithOverrides, which lets
// callers wire kit/cli's ConfigArgs() output directly.
func Load(bin, cfgFile string) (*Config, error) {
	return LoadWithOverrides(bin, cfgFile, nil, nil)
}

// LoadWithOverrides is the full-fat entry point used by adopters wiring
// kit/cli's -c/--config global. extraPaths are loaded after the standard
// cascade (system → user → project) and before overrides; overrides win
// over every file layer. Pass paths/overrides from root.ConfigArgs().
//
// cfgFile retains the legacy single-file override semantic for tools
// that still wire it; new call sites should leave it empty and rely on
// the cascade plus extraPaths.
func LoadWithOverrides(bin, cfgFile string, extraPaths []string, overrides map[string]any) (*Config, error) {
	opts, err := LoadOptions(bin, cfgFile, extraPaths, overrides)
	if err != nil {
		return nil, err
	}
	var cfg Config
	if err := kitconfig.Load(&cfg, opts); err != nil {
		return nil, fmt.Errorf("failed to load config: %w", err)
	}
	if err := checkLoaded(&cfg); err != nil {
		return nil, err
	}
	if err := applyCaptureLayerRule(&cfg, opts); err != nil {
		return nil, err
	}
	// tags.joiner holds for the whole process: every tag comparison and
	// typed rendering reads it.
	j, err := cfg.Tags.Joiners()
	if err != nil {
		return nil, fmt.Errorf("config: tags.joiner: %w", err)
	}
	taglabel.SetJoiners(j)

	return &cfg, nil
}

// applyCaptureLayerRule drops the capture hygiene settings that lower
// protection when only the project layer sets them: it loads the config
// again without that layer and lets urlfilter.Config.LoweringFrom keep
// what the trusted layers hold. Without a project file there is nothing
// to drop; a project file that cannot be read is an error, as the
// config loader treats it.
func applyCaptureLayerRule(cfg *Config, opts kitconfig.Options) error {
	if opts.ProjectConfigPath == "" {
		return nil
	}
	switch _, err := os.Stat(opts.ProjectConfigPath); {
	case errors.Is(err, os.ErrNotExist):
		return nil
	case err != nil:
		return fmt.Errorf("project config %s: %w", opts.ProjectConfigPath, err)
	}
	trustedOpts := opts
	trustedOpts.ProjectConfigPath = ""
	trustedOpts.Finalize = nil
	var trusted Config
	if err := kitconfig.Load(&trusted, trustedOpts); err != nil {
		return fmt.Errorf("failed to load config without the project layer: %w", err)
	}
	cfg.Capture.URLFilter, cfg.Capture.ignoredHygiene = cfg.Capture.URLFilter.LoweringFrom(trusted.Capture.URLFilter)
	return nil
}

// LoadOptions builds the kit loader options LoadWithOverrides loads
// with: the built-in defaults, the file layers, the env layer, the
// overrides and the resolve step (Finalize). A Reloadable built on them
// (NewReloadable) loads every reload exactly as the start load did, so
// an unchanged file reloads to an equal config.
func LoadOptions(bin, cfgFile string, extraPaths []string, overrides map[string]any) (kitconfig.Options, error) {
	if bin == "" {
		return kitconfig.Options{}, fmt.Errorf("config.Load: bin name is required (e.g. \"ctxt\" or \"dpkms\")")
	}

	// Stage 1: viper holds defaults + env binds. Defaults seed every
	// load as a baseline; env binds resolve at viper.Get* time so they
	// are re-applied after the file merge (kit's EnvOverride hook).
	v := viper.New()
	v.SetConfigType("yaml")
	setDefaults(v)
	bindEnvVars(v)

	var defaults Config
	if err := v.Unmarshal(&defaults); err != nil {
		return kitconfig.Options{}, fmt.Errorf("failed to unmarshal defaults: %w", err)
	}
	// Listener ports carry no viper default: seeded unset here, they take
	// their built-in default in Finalize only when no layer set them,
	// so serve can tell an operator's port from its own default.
	defaults.Server.seedListenPorts()

	// Stage 2: kit/core/config layered file merge. The cascade slots are
	// explicit (no kitconfig.OptionsForTool here) because contexthelp
	// uses a per-binary file under a shared "contexthelp/" namespace
	// rather than a single tool-level config.yaml.
	system, user, project, extraPaths := layerSlots(bin, cfgFile, extraPaths)

	// envOverride re-applies env-bound viper keys to dst after files merge,
	// preserving viper's "env > file" precedence. Without this, a yaml file
	// with `server.port: 4242` would silently override `CH_SERVER_PORT=9999`.
	envOverride := func(dst any) {
		c, ok := dst.(*Config)
		if !ok {
			// kitconfig.Load hands back the dst it was given.
			panic(fmt.Sprintf("config: EnvOverride got %T, want *Config", dst))
		}
		applyEnvOverrides(v, c)
	}

	return kitconfig.Options{
		Defaults:          &defaults,
		SystemConfigPath:  system,
		UserConfigPath:    user,
		ProjectConfigPath: project,
		ExtraConfigPaths:  extraPaths,
		EnvOverride:       envOverride,
		Overrides:         overrides,
		Finalize:          kitconfig.FinalizeFor(Finalize),
	}, nil
}

// Finalize is the resolve step every load runs last, after the
// overrides: listener ports and LLM defaults no layer set, the paths
// derived from the data dir, and profile.default from the one profile
// marked default: true. It is deterministic, so a reload compares a
// resolved candidate with the resolved config it would replace.
func Finalize(cfg *Config) error {
	cfg.Server.resolveListenPorts()
	// The LLM model and endpoint carry no viper default for the same
	// reason: filled in only now, they stay marked as defaults.
	cfg.Providers.LLM = cfg.Providers.LLM.WithLLMDefaults()
	if err := cfg.Storage.resolveDataPaths(); err != nil {
		return err
	}
	// Sync FocusProfile.Default bool → ProfileConfig.Default string.
	syncProfileDefault(cfg)
	return nil
}

// checkLoaded runs the checks that must hold for any command to run,
// on every load and every reload.
func checkLoaded(cfg *Config) error {
	// At most one profile marked default, agreeing with profile.default.
	if err := profileDefaultRules(cfg.Profile); err != nil {
		return err
	}
	// server.url was removed: fail rather than silently route to the
	// default endpoint.
	if err := cfg.Server.rejectLegacyURL(); err != nil {
		return err
	}
	// Reject malformed client-routing endpoints loudly at load time — a
	// bad server.urls entry would otherwise probe as a permanently
	// "down" instance and silently shift traffic to the next instance or
	// the local fallback.
	if err := cfg.validateServerEndpoints(); err != nil {
		return err
	}
	// A malformed server.allowed_hosts entry would lock its users out
	// with a Host rejection that reads like a network fault; fail here.
	if err := cfg.validateUISession(); err != nil {
		return err
	}
	if err := cfg.validateAllowedHosts(); err != nil {
		return err
	}
	// A malformed providers.local_hosts entry would leave the host it
	// meant counted as hosted, and --budget refusing it; fail here.
	if err := cfg.Providers.validateLocalHosts(); err != nil {
		return err
	}
	// A malformed fetch allowlist entry would silently fall back to
	// blocking what the operator meant to open; fail here.
	if _, err := cfg.Fetch.Policy(); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	if err := cfg.Fetch.validateMaxResponseBytes(); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	if _, err := cfg.Tags.Joiners(); err != nil {
		return fmt.Errorf("config: tags.joiner: %w", err)
	}
	return nil
}

// layerSlots returns the file layers LoadWithOverrides hands kit's
// loader: the system/user/project slots (missing files are skipped) and
// the strict extra paths, in merge order.
func layerSlots(bin, cfgFile string, extraPaths []string) (system, user, project string, extra []string) {
	system, user, project = cascadeSlots(bin)
	extra = extraPaths
	if cfgFile != "" {
		// Legacy single-file override: replace cascade with just this file.
		// Stays in ExtraConfigPaths (strict) — a caller naming a file
		// outright means it, so a missing one is an error.
		system, user, project = "", "", ""
		extra = append([]string{cfgFile}, extraPaths...)
	} else if envCfg := os.Getenv(EnvConfigPath); envCfg != "" {
		// CTXT_CONFIG goes in the `user` SLOT, not ExtraConfigPaths:
		// kit's loader tolerates a missing cascade slot but treats a
		// missing extra path as a hard error. This env var is ambient
		// rather than per-invocation, and pointing it at a not-yet-
		// created file is the normal first-run state — `ctxt setup` is
		// the command that CREATES it.
		//
		// Explicit -c paths keep flowing through extraPaths, where
		// strictness is correct: ParseConfigArgs has already proven
		// those files exist, and -c still layers after (wins over) this.
		system, user, project = "", envCfg, ""
	}
	return system, user, project, extra
}

// cascadeSlots returns the system/user/project paths for the given bin.
// Empty strings mean "no path resolvable" (e.g. xdg failure, no project
// marker found); kit/core/config.Load skips empty slots.
func cascadeSlots(bin string) (system, user, project string) {
	return CascadeSlots(bin)
}

// CascadeSlots is the exported counterpart to [cascadeSlots], usable by
// adopters wiring `<bin> config path` / `<bin> config paths` via
// kit/console/cli/config.RegisterPathSubcommands. It is the source of
// truth for the system/user/project cascade walked by
// [LoadWithOverrides], so resolvers built on top stay in sync.
//
// Layers (highest precedence first when consumed by callers):
//
//   - project: nearest `.contexthelp/<bin>.yaml` walking up from cwd,
//     stopping at $HOME or fs root. Empty when no marker is found.
//   - user:    `$XDG_CONFIG_HOME/contexthelp/<bin>.yaml`. Empty when xdg
//     resolution fails (e.g. no $HOME).
//   - system:  `/etc/contexthelp/<bin>.yaml`. Always populated.
//
// `$CTXT_CONFIG` and `-c/--config` are not part of the cascade — they
// short-circuit it. Callers building a resolver for `config path(s)` must
// prepend those overrides before this chain.
func CascadeSlots(bin string) (system, user, project string) {
	system = filepath.Join(filepath.FromSlash("/etc"), xdgTool, bin+".yaml")
	if dir, err := configDirXDG(); err == nil && dir != "" {
		user = filepath.Join(dir, bin+".yaml")
	}
	project = walkUpForMarker(bin)
	return
}

// WalkUpForMarker is the exported counterpart to [walkUpForMarker].
// Exported so adopters building a custom `config path(s)` resolver can
// reproduce the project-layer walk-up against an explicit cwd (e.g.
// kit/console/cli/config's `--from <dir>` flag) rather than the process
// cwd.
func WalkUpForMarker(cwd, bin string) string {
	if cwd == "" {
		return walkUpForMarker(bin)
	}
	home, _ := os.UserHomeDir()
	marker := filepath.Join(".contexthelp", bin+".yaml")
	dir := cwd
	for {
		candidate := filepath.Join(dir, marker)
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
		if dir == home || dir == "/" || dir == filepath.Dir(dir) {
			return ""
		}
		dir = filepath.Dir(dir)
	}
}

// syncProfileDefault copies the one profile marked default: true into
// an empty profile.default. More than one marked default, or a marked
// default that disagrees with profile.default, is left for
// profileDefaultRules to refuse.
func syncProfileDefault(cfg *Config) {
	if cfg.Profile.Default != "" {
		return
	}
	var inline []string
	for name, p := range cfg.Profile.Profiles {
		if p.Default {
			inline = append(inline, name)
		}
	}
	if len(inline) == 1 {
		cfg.Profile.Default = inline[0]
	}
}

// setDefaults sets default configuration values
func setDefaults(v *viper.Viper) {
	// Storage defaults. storage.data_dir, storage.path and
	// storage.blob.local.path carry no viper default: they derive from
	// the merged data dir after load (StorageConfig.resolveDataPaths).
	v.SetDefault("storage.type", "sqlite")
	v.SetDefault("storage.migrate_snapshot", true)
	v.SetDefault("storage.encryption.enabled", false)
	v.SetDefault("storage.encryption.secret_name", "storage_kek")
	v.SetDefault("storage.postgres.require_tde", false)
	v.SetDefault("storage.postgres.column_encryption", ColumnEncryptionOff)
	v.SetDefault("storage.postgres.fts_on_encrypted", FTSOnEncryptedOmit)

	// Blob storage defaults
	v.SetDefault("storage.blob.backend", blobBackendLocal)
	v.SetDefault("storage.blob.threshold", int64(65536))
	v.SetDefault("storage.blob.s3.region", "us-east-1")
	v.SetDefault("storage.blob.s3.use_path_style", false)
	v.SetDefault("storage.blob.s3.presign_expiry", time.Hour)
	v.SetDefault("storage.blob.s3.max_retries", 3)

	// Server defaults. The listener ports (server.port, grpc_port,
	// cookie_bridge_port) are resolved after the merge instead; see
	// ServerConfig.resolveListenPorts.
	v.SetDefault("server.workers", DefaultServerWorkers)
	v.SetDefault("server.public", false)
	v.SetDefault("server.dev", false)
	v.SetDefault("server.reminder_interval", DefaultReminderInterval)
	v.SetDefault("server.events_heartbeat", DefaultEventsHeartbeat)
	v.SetDefault("server.events_retention", DefaultEventsRetention)
	v.SetDefault("server.max_analyze_bytes", DefaultMaxAnalyzeBytes)

	// Federation receive-side defaults
	v.SetDefault("federation.max_request_bytes", DefaultFederationMaxRequestBytes)

	// Profile defaults
	v.SetDefault("profile.default", "")

	// I18n defaults
	v.SetDefault("i18n.enabled", false)
	v.SetDefault("i18n.preferred_languages", []string{"en"})
	v.SetDefault("i18n.auto_translate", false)
	v.SetDefault("i18n.translate_tags", false)

	// Provider defaults. "auto" resolves to a local backend or to
	// unavailable (a stub); it never selects a hosted backend. A hosted
	// backend runs only when providers.<role>.backend names it.
	v.SetDefault("providers.video.backend", "auto")
	v.SetDefault("providers.document.backend", "auto")
	v.SetDefault("providers.ocr.backend", "auto")
	v.SetDefault("providers.transcription.backend", "auto")
	v.SetDefault("providers.vision.backend", "auto")
	v.SetDefault("providers.vision.endpoint", defaultOllamaEndpoint)
	v.SetDefault("providers.vision.model", DefaultVisionModel)
	v.SetDefault("providers.diarization.backend", "auto")
	v.SetDefault("providers.frames.backend", "auto")
	v.SetDefault("providers.summarization.backend", "auto")
	v.SetDefault("providers.llm.backend", "auto")
	// providers.llm.model and endpoint default after the merge, in
	// LoadWithOverrides (ProviderBackendConfig.WithLLMDefaults).

	// Jobs defaults (reproduce current hardcoded values)
	v.SetDefault("sharing.audit.retention", DefaultAuditRetention)
	v.SetDefault("approvals.pending_ttl", DefaultApprovalPendingTTL)
	v.SetDefault("approvals.steward.required", 1)
	v.SetDefault("steward.enabled", false)
	v.SetDefault("steward.max_duration", DefaultStewardMaxDuration)
	v.SetDefault("steward.min_reason_chars", DefaultStewardMinReasonChars)
	v.SetDefault("steward.elevation_idle", DefaultStewardElevationIdle)
	v.SetDefault("steward.withheld_classes", DefaultStewardWithheldClasses)
	v.SetDefault("steward.allow_withheld", false)
	v.SetDefault("steward.allow_export", false)
	v.SetDefault("steward.audit_retention", time.Duration(0))
	v.SetDefault("jobs.poll_interval", 500*time.Millisecond)
	v.SetDefault("jobs.stale_timeout", 30*time.Minute)
	v.SetDefault("jobs.max_retries", 3)
	v.SetDefault("jobs.max_hops", 5)
	v.SetDefault("jobs.executor", JobExecutorLocal)
	v.SetDefault("jobs.pod.dpkms_bin", DefaultDaemonPodDpkmsBin)
	v.SetDefault("jobs.pod.max_inflight", DefaultJobsPodMaxInflight)
	v.SetDefault("jobs.pod.max_pod_duration", DefaultJobsPodMaxPodDuration)

	// Daemon runner defaults (local by default; pod is opt-in).
	v.SetDefault("daemon.runner", DaemonRunnerLocal)
	v.SetDefault("daemon.pod.ctxd_bin", DefaultDaemonPodCtxdBin)
	v.SetDefault("daemon.pod.dpkms_bin", DefaultDaemonPodDpkmsBin)
	v.SetDefault("daemon.pod.dpkms_port", DefaultDaemonPodDpkmsPort)
	v.SetDefault("daemon.pod.timeouts.probe", DefaultDaemonPodProbeTimeout)
	v.SetDefault("daemon.pod.timeouts.query", DefaultDaemonPodQueryTimeout)
	v.SetDefault("daemon.pod.timeouts.exec", DefaultDaemonPodExecTimeout)
	v.SetDefault("daemon.pod.timeouts.lifecycle", DefaultDaemonPodLifecycleTimeout)

	// Pipelines defaults
	v.SetDefault("pipelines.overrides", map[string]any{})

	// Conventions defaults
	v.SetDefault("conventions.enforce_mention_namespaces", "off")

	// Secrets defaults
	v.SetDefault("secrets.backend", "env")
	v.SetDefault("secrets.keychain_service", "ctxt")

	// Watch defaults
	v.SetDefault("watch.enabled", false)
	v.SetDefault("watch.debounce", 500*time.Millisecond)
	v.SetDefault("watch.clipboard.enabled", false)
	v.SetDefault("watch.clipboard.poll_interval", 2*time.Second)
	v.SetDefault("watch.clipboard.min_length", 80)
	v.SetDefault("watch.clipboard.auto_ingest", true)

	// Inbox defaults — leave path empty (resolved at runtime)
	v.SetDefault("inbox.pipeline", "text.short")

	// GitHub client defaults
	v.SetDefault("github.api_url", DefaultGitHubAPIURL)
	v.SetDefault("github.credential", DefaultGitHubCredential)
	v.SetDefault("github.max_wait", DefaultGitHubMaxWait)

	// Duplicates defaults
	v.SetDefault("duplicates.policy", "warn")
	v.SetDefault("duplicates.similarity_threshold", 0.95)
	v.SetDefault("duplicates.check_exact", true)
	v.SetDefault("duplicates.check_similar", false)

	// Search defaults, reranker signal weights included.
	sd := DefaultSearchConfig()
	v.SetDefault("search.default_mode", sd.DefaultMode)
	v.SetDefault("search.rrf.k", sd.RRF.K)
	v.SetDefault("search.rrf.fts_weight", sd.RRF.FTSWeight)
	v.SetDefault("search.rrf.vector_weight", sd.RRF.VectorWeight)
	v.SetDefault("search.candidate_pool.fts", sd.CandidatePool.FTS)
	v.SetDefault("search.candidate_pool.vector", sd.CandidatePool.Vector)
	v.SetDefault("search.min_score", sd.MinScore)
	v.SetDefault("search.fallback_to_fts", sd.FallbackToFTS)
	v.SetDefault("search.history.enabled", sd.History.Enabled)
	v.SetDefault("search.reranker.mention_boost_per_mention", sd.Reranker.MentionBoostPerMention)
	v.SetDefault("search.reranker.max_mention_boost", sd.Reranker.MaxMentionBoost)
	v.SetDefault("search.reranker.direct_backlink_boost", sd.Reranker.DirectBacklinkBoost)
	v.SetDefault("search.reranker.hop_backlink_boost", sd.Reranker.HopBacklinkBoost)

	// Privacy defaults — telemetry off by default (local-first)
	v.SetDefault("privacy.telemetry", false)

	// Registries global — require_signatures is off by default (permissive).
	v.SetDefault("registries_global.require_signatures", false)

	// Upgrade defaults
	v.SetDefault("upgrade.rederive.enabled", true)
	v.SetDefault("upgrade.rederive.pause", 2*time.Second)

	// Resurfacing defaults
	v.SetDefault("resurfacing.enabled", true)
	v.SetDefault("resurfacing.max_items", 10)
	v.SetDefault("resurfacing.min_score", 0.4)
	v.SetDefault("resurfacing.run_interval", time.Hour)

	// Browser defaults — disabled by default; Playwright/Chromium is heavy.
	v.SetDefault("browser.enabled", false)
	v.SetDefault("browser.binary", "ibr")
	v.SetDefault("browser.port", 0)
	v.SetDefault("browser.max_clients", 3)
	v.SetDefault("browser.headless", true)

	// Fan-out enrichment defaults — enabled by default.
	v.SetDefault("fanout.enabled", true)
	v.SetDefault("fanout.entities", true)
	v.SetDefault("fanout.audit_log", true)

	// Fetches of captured URLs refuse private-network addresses.
	v.SetDefault("fetch.allow_private", false)
	v.SetDefault("fetch.max_response_bytes", safefetch.DefaultMaxResponseBytes)

	// Browser history capture: first-run lookback.
	v.SetDefault("capture.history.initial_lookback", DefaultCaptureHistoryInitialLookback)

	// Embedding-model lifecycle guards.
	v.SetDefault("embeddings.min_coverage", DefaultEmbeddingsMinCoverage)
	v.SetDefault("embeddings.grace_period", DefaultEmbeddingsGracePeriod)

	// Security alerting defaults
	v.SetDefault("security.alerts.auth_failure_threshold", 3)
	v.SetDefault("security.alerts.acl_denial_threshold", 10)
	v.SetDefault("security.alerts.smtp.port", 587)
	v.SetDefault("security.alerts.delivery_timeout", 10*time.Second)
}

// bindEnvVars binds environment variables to configuration keys
func bindEnvVars(v *viper.Viper) {
	v.SetEnvPrefix("CH")
	v.AutomaticEnv()

	// Single source of truth for env-binding lives in envBindings; this loop
	// wires each entry into viper so code paths still calling viper.Get* see
	// env values, and applyEnvOverrides walks the same list to enforce
	// env > file precedence on the typed Config after kit's file merge.
	for _, b := range envBindings {
		_ = v.BindEnv(b.Key, b.Env)
	}
	// AutomaticEnv reads only keys viper knows; these two lost their
	// viper default (see WithLLMDefaults) and keep their env vars here.
	_ = v.BindEnv("providers.llm.model")
	_ = v.BindEnv("providers.llm.endpoint")
}

// envBindings is the registry of (dotted_key, env_var) pairs honored by
// LoadWithOverrides for the env > file precedence layer. Keep in sync with
// bindEnvVars — the latter wires viper for code paths that still call
// viper.Get*; this list drives env > file overlay on the typed Config.
var envBindings = []struct{ Key, Env string }{
	{"storage.type", "CH_STORAGE_TYPE"},
	{"storage.data_dir", EnvDataDir},
	{"storage.blob.backend", "CTXT_BLOB_BACKEND"},
	{"storage.blob.threshold", "CTXT_BLOB_THRESHOLD"},
	{"storage.blob.s3.endpoint", "CTXT_BLOB_S3_ENDPOINT"},
	{"storage.blob.s3.region", "CTXT_BLOB_S3_REGION"},
	{"storage.blob.s3.bucket", "CTXT_BLOB_S3_BUCKET"},
	{"storage.blob.s3.prefix", "CTXT_BLOB_S3_PREFIX"},
	{"storage.blob.s3.use_path_style", "CTXT_BLOB_S3_USE_PATH_STYLE"},
	{"storage.blob.s3.access_key", "CTXT_BLOB_S3_ACCESS_KEY"},
	{"storage.blob.s3.secret_key", "CTXT_BLOB_S3_SECRET_KEY"}, // gitleaks:allow env var name
	{"server.port", "CH_SERVER_PORT"},
	{"server.grpc_port", "CH_GRPC_PORT"},
	{"server.cookie_bridge_port", "CH_COOKIE_BRIDGE_PORT"},
	{"server.workers", EnvDPKMSWorkers},
	{"server.public", "CH_PUBLIC"},
	{"server.bind", "CH_SERVER_BIND"},
	{"profile.default", EnvProfile},
	{"jobs.poll_interval", "DPKMS_POLL_INTERVAL"},
	{"jobs.stale_timeout", "DPKMS_STALE_TIMEOUT"},
	{"jobs.max_retries", "DPKMS_MAX_RETRIES"},
	{"jobs.max_hops", "DPKMS_MAX_HOPS"},
	{"secrets.backend", "CTXT_SECRETS_BACKEND"},
	{"secrets.age_file", "CTXT_AGE_FILE"},
	{"secrets.age_identity_file", "CTXT_AGE_IDENTITY"},
	{"browser.enabled", "CTXT_BROWSER_ENABLED"},
	{"browser.binary", "CTXT_BROWSER_BINARY"},
	{"browser.port", "CTXT_BROWSER_PORT"},
}

// applyEnvOverrides re-applies env-bound values on top of cfg after kit's
// file merge, so env > file precedence holds. Routes through kit's override
// machinery (ParseOverrides → ApplyOverrides) so dotted keys land in the
// same nested-map shape that file-based overrides do.
func applyEnvOverrides(_ *viper.Viper, cfg *Config) {
	pairs := make([]string, 0, len(envBindings))
	for _, b := range envBindings {
		val, ok := os.LookupEnv(b.Env)
		if !ok || val == "" {
			continue
		}
		pairs = append(pairs, b.Key+"="+val)
	}
	if len(pairs) == 0 {
		return
	}
	_, overrides, err := kitconfig.ParseConfigArgs(pairs)
	if err != nil {
		// Malformed key=value can only come from a bug in envBindings, not
		// user input — best-effort skip rather than fail Load.
		return
	}
	_ = kitconfig.ApplyOverrides(cfg, overrides)
}

// ResolveSearchConfig merges global search config with a profile-level override.
// Profile fields with zero values inherit from global.
func ResolveSearchConfig(global SearchConfig, profile ProfileSearchStrategy) SearchConfig {
	out := global
	if profile.Mode != "" {
		out.DefaultMode = profile.Mode
	}
	if profile.RRF.K != 0 {
		out.RRF.K = profile.RRF.K
	}
	if profile.RRF.FTSWeight != 0 {
		out.RRF.FTSWeight = profile.RRF.FTSWeight
	}
	if profile.RRF.VectorWeight != 0 {
		out.RRF.VectorWeight = profile.RRF.VectorWeight
	}
	if profile.CandidatePool.FTS != 0 {
		out.CandidatePool.FTS = profile.CandidatePool.FTS
	}
	if profile.CandidatePool.Vector != 0 {
		out.CandidatePool.Vector = profile.CandidatePool.Vector
	}
	if profile.MinScore < 0 {
		// negative sentinel = inherit (do nothing)
	} else if profile.MinScore > 0 {
		out.MinScore = profile.MinScore
	}
	return out
}

const xdgTool = "contexthelp"

// configDirXDG returns the XDG-resolved config directory for contexthelp,
// using kit/xdg's RawConfigDir (the guard-respecting ConfigDir is unsuitable
// here because it errors when the dir doesn't exist yet).
func configDirXDG() (string, error) {
	return xdg.RawConfigDir(xdgTool)
}

// DefaultDataDir returns the built-in data directory: the XDG data dir
// for contexthelp. It is the bottom layer of storage.data_dir
// (dpkms --data-dir > -c > CTXT_DATA_DIR > file > this); code holding a loaded
// Config reads cfg.Storage.DataDir instead.
func DefaultDataDir() (string, error) {
	dir, err := xdg.RawDataDir(xdgTool)
	if err != nil {
		return "", fmt.Errorf("data dir: %w", err)
	}
	return dir, nil
}

// walkUpForMarker walks up from cwd looking for `.contexthelp/<bin>.yaml`,
// stopping at $HOME or fs root. Returns "" if cwd is unobtainable or no
// marker is found.
func walkUpForMarker(bin string) string {
	cwd, err := os.Getwd()
	if err != nil {
		return ""
	}
	home, _ := os.UserHomeDir()
	marker := filepath.Join(".contexthelp", bin+".yaml")

	dir := cwd
	for {
		candidate := filepath.Join(dir, marker)
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
		if dir == home || dir == "/" || dir == filepath.Dir(dir) {
			return ""
		}
		dir = filepath.Dir(dir)
	}
}

// GetConfigPath returns the user-layer configuration file path for the
// given binary. Resolution: $CTXT_CONFIG > $XDG_CONFIG_HOME/contexthelp/<bin>.yaml.
func GetConfigPath(bin string) string {
	if cfgPath := os.Getenv(EnvConfigPath); cfgPath != "" {
		return cfgPath
	}
	dir, err := configDirXDG()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, bin+".yaml")
}

// EnsureConfigDir ensures the configuration directory for the given
// binary exists.
func EnsureConfigDir(bin string) error {
	configPath := GetConfigPath(bin)
	if configPath == "" {
		return fmt.Errorf("failed to determine config path")
	}
	configDir := filepath.Dir(configPath)
	return os.MkdirAll(configDir, 0o750)
}

// errNoDataDir rejects an unresolved data dir rather than falling back
// to a process-wide default the caller's config may not point at.
var errNoDataDir = errors.New("data dir: not resolved (storage.data_dir is empty)")

// EnsureDataDir creates dataDir (cfg.Storage.DataDir).
func EnsureDataDir(dataDir string) error {
	if dataDir == "" {
		return errNoDataDir
	}
	// #nosec G703 -- dataDir derives from XDG_DATA_HOME or the
	// operator's config, not from captured content or a request.
	return os.MkdirAll(dataDir, 0o750)
}

// RunDir returns <dataDir>/run, the directory for runtime files
// (pidfiles, upgrade state, the current-instance selection), creating
// it on demand: for writers. Readers use RunDirPath. Pass
// cfg.Storage.DataDir.
func RunDir(dataDir string) (string, error) {
	dir, err := RunDirPath(dataDir)
	if err != nil {
		return "", err
	}
	// #nosec G703 -- dataDir is the operator's data dir, not request input.
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", fmt.Errorf("run dir: %w", err)
	}
	return dir, nil
}

// RunDirPath returns <dataDir>/run without creating it, for readers
// (ps, restore, instance routing): a run dir that does not exist holds
// no pidfiles, and a read must not leave one behind.
func RunDirPath(dataDir string) (string, error) {
	if dataDir == "" {
		return "", errNoDataDir
	}
	return filepath.Join(dataDir, runDirName), nil
}

// CurrentInstanceFile returns the path to the state file that stores the
// user's chosen current instance name (written by `ctxt instance use`):
// <dataDir>/run/current-instance. It creates nothing; a writer creates
// the run dir first (RunDir).
func CurrentInstanceFile(dataDir string) (string, error) {
	dir, err := RunDirPath(dataDir)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "current-instance"), nil
}

// JobsConfig controls worker pool runtime parameters.
type JobsConfig struct {
	// PollInterval is how often idle workers poll for new jobs. Min 50ms.
	PollInterval time.Duration `mapstructure:"poll_interval" yaml:"poll_interval"`
	// StaleTimeout is how long a running job can be silent before it is
	// considered stale and eligible for recovery.
	StaleTimeout time.Duration `mapstructure:"stale_timeout" yaml:"stale_timeout"`
	// MaxRetries is the default retry limit for fan-out jobs.
	MaxRetries int `mapstructure:"max_retries" yaml:"max_retries"`
	// MaxHops is the maximum number of pipeline hops a job can take.
	MaxHops int `mapstructure:"max_hops" yaml:"max_hops"`
	// DrainTimeout is how long to wait for in-flight jobs to finish on
	// graceful shutdown. Defaults to 30s if zero.
	DrainTimeout time.Duration `mapstructure:"drain_timeout" yaml:"drain_timeout"`
	// Executor selects where ingestion pipeline Stage 1 runs: "local" (default)
	// or "pod" (opt-in ephemeral pod offload).
	Executor string `mapstructure:"executor" yaml:"executor,omitempty"`
	// Pod configures the opt-in ephemeral pod job executor. Ignored when
	// Executor is "local".
	Pod JobsPodConfig `mapstructure:"pod" yaml:"pod,omitempty"`
}

// PipelinesConfig holds per-pipeline overrides and global routing config.
type PipelinesConfig struct {
	// Overrides maps pipeline name to a per-pipeline override.
	Overrides map[string]PipelineOverride `mapstructure:"overrides" yaml:"overrides"`
}

// PipelineOverride allows customising a single named pipeline.
type PipelineOverride struct {
	// Providers overrides individual provider backends for this pipeline only.
	// Keys match ProvidersConfig field names in lowercase: "llm", "vision", etc.
	// An "embedding" key is ignored with a warning: each registered
	// embedding model's registry entry decides its own provider, for every
	// pipeline alike.
	Providers map[string]ProviderBackendConfig `mapstructure:"providers" yaml:"providers"`
	// SkipSteps is an ordered list of step names to remove from the pipeline.
	// "dedup" removes the near-duplicate check that duplicates.check_similar
	// inserts.
	SkipSteps []string `mapstructure:"skip_steps" yaml:"skip_steps"`
	// InsertSteps adds steps to the pipeline, in order, each before or
	// after a named step (or appended when it names neither). A step is
	// a built-in step or one installed with `dpkms pipeline step install`.
	InsertSteps []StepInsert `mapstructure:"insert_steps" yaml:"insert_steps"`
}

// Step failure policies for an inserted step (StepInsert.OnError).
const (
	StepOnErrorFail     = "fail"
	StepOnErrorContinue = "continue"
)

// StepInsert places one step in a pipeline. Before and After name a step
// already in the pipeline (after skip_steps and earlier inserts apply);
// at most one is set. OnError, Timeout, Isolation and Config apply to
// installed steps only.
type StepInsert struct {
	// Step is the step's name.
	Step string `mapstructure:"step" yaml:"step"`
	// Before inserts the step right before the named step.
	Before string `mapstructure:"before" yaml:"before,omitempty"`
	// After inserts the step right after the named step.
	After string `mapstructure:"after" yaml:"after,omitempty"`
	// OnError is what a failed run does: "fail" (default) fails the
	// object's job, nothing stored; "continue" logs the failure and
	// passes the object on unchanged.
	OnError string `mapstructure:"on_error" yaml:"on_error,omitempty"`
	// Timeout overrides the step's own resource_requirements.timeout.
	Timeout time.Duration `mapstructure:"timeout" yaml:"timeout,omitempty"`
	// Isolation raises the step's isolation to "container"; it never
	// lowers what the step or its registry requires.
	Isolation string `mapstructure:"isolation" yaml:"isolation,omitempty"`
	// Config is written to the file DPKMS_STEP_CONFIG_PATH names, after
	// a check against the step's config_schema. config show prints it
	// as is: it is not a place for credentials.
	Config map[string]any `mapstructure:"config" yaml:"config,omitempty" secret:"false"`
	// Restrict tightens the step beyond its own manifest; only a stored
	// pipeline's sandbox sets it. It is never read from a config file.
	Restrict *StepRestrict `mapstructure:"-" yaml:"-"`
}

// StepRestrict are the limits a stored pipeline's sandbox puts on an
// installed step. Each only tightens: the step runs under the stricter of
// this and its manifest.
type StepRestrict struct {
	// NoNetwork cuts outbound network whatever the manifest declares.
	NoNetwork bool
	// MaxMemory and MaxCPU are limits in the manifest's notation ("256MB",
	// "0.5"); empty sets none.
	MaxMemory string
	MaxCPU    string
	// Timeout caps the step's timeout; 0 sets none.
	Timeout time.Duration
}

// ConventionsConfig enforces naming rules across the system.
type ConventionsConfig struct {
	// EnforceMentionNamespaces controls @namespace validation.
	// Valid values: "off" (default), "warn", "error".
	EnforceMentionNamespaces string `mapstructure:"enforce_mention_namespaces" yaml:"enforce_mention_namespaces"`
	// AllowedMentionNamespaces is the set of valid @namespace prefixes.
	// Empty means all namespaces are allowed.
	AllowedMentionNamespaces []string `mapstructure:"allowed_mention_namespaces" yaml:"allowed_mention_namespaces"`
	// TagVocabulary is the canonical set of tags. When non-empty, tags outside
	// this set trigger fuzzy suggestions.
	TagVocabulary []string `mapstructure:"tag_vocabulary" yaml:"tag_vocabulary"`
}

// SecretsConfig controls where API keys and other secrets are read from.
type SecretsConfig struct {
	// Backend selects the secrets provider.
	//
	// Canonical values (preferred, match hop.top/kit/go/storage/secret):
	//   "env" (default), "keyring", "agefile", "onepassword", "ghsecrets".
	//
	// Deprecated aliases (still accepted with one-time deprecation warning):
	//   "keychain"  -> "keyring"
	//   "age-file"  -> "agefile"
	//   "1password" -> "onepassword"
	//   "gh-secrets" -> "ghsecrets"
	Backend string `mapstructure:"backend" yaml:"backend"`
	// AgeFile is the path to an age-encrypted YAML secrets file.
	// Only used when Backend == "agefile".
	AgeFile string `mapstructure:"age_file" yaml:"age_file"`
	// AgeIdentityFile is the path to the age identity (private key) file.
	AgeIdentityFile string `mapstructure:"age_identity_file" yaml:"age_identity_file"`
	// KeychainService is the macOS/Linux keychain service name.
	// Defaults to "ctxt".
	KeychainService string `mapstructure:"keychain_service" yaml:"keychain_service" secret:"false"`
	// OnePasswordVault is the 1Password vault name to read secrets from.
	// Only used when Backend == "onepassword". Requires `op` CLI.
	OnePasswordVault string `mapstructure:"onepassword_vault" yaml:"onepassword_vault" secret:"false"`
	// GHRepo is the GitHub repository (owner/repo) for the ghsecrets backend.
	// Only used when Backend == "ghsecrets". Defaults to current repo if empty.
	// Requires `gh` CLI. Get() falls back to env; Set() writes to GitHub Actions secrets.
	GHRepo string `mapstructure:"gh_repo" yaml:"gh_repo"`
}

// WatchConfig configures the filesystem watcher.
type WatchConfig struct {
	// Enabled activates the watcher on startup.
	Enabled bool `mapstructure:"enabled" yaml:"enabled"`
	// Dirs is the list of directories to watch (supersedes Paths).
	Dirs []string `mapstructure:"dirs" yaml:"dirs"`
	// Paths is the legacy list of directories to watch (kept for backwards compat).
	Paths []string `mapstructure:"paths" yaml:"paths"`
	// Debounce is how long to wait after a change before processing.
	Debounce time.Duration `mapstructure:"debounce" yaml:"debounce"`
	// Patterns is a list of glob patterns to include (e.g. "*.md").
	Patterns []string `mapstructure:"patterns" yaml:"patterns"`
	// ExpiryTTL optionally expires every object captured by this watch after
	// the given duration (e.g. "7d", "24h").
	ExpiryTTL string `mapstructure:"expiry_ttl" yaml:"expiry_ttl"`
	// ExpiryScope optionally describes in natural language which data to expire
	// when ExpiryTTL elapses (empty = erase the entire object). Switched off:
	// ctxt watch start refuses a non-empty one.
	ExpiryScope string `mapstructure:"expiry_scope" yaml:"expiry_scope"`
	// Encrypt requests per-capture encryption for every item ingested by this watch.
	Encrypt bool `mapstructure:"encrypt" yaml:"encrypt"`
	// EncryptScope optionally describes in natural language which data to encrypt
	// on watched captures (empty = whole content). Implies Encrypt when non-empty.
	EncryptScope string `mapstructure:"encrypt_scope" yaml:"encrypt_scope"`
	// Clipboard configures the clipboard watcher.
	Clipboard ClipboardWatchConfig `mapstructure:"clipboard" yaml:"clipboard"`
}

// ClipboardWatchConfig configures passive clipboard monitoring.
type ClipboardWatchConfig struct {
	// Enabled activates clipboard polling. CTXT_NO_CLIPBOARD=1 overrides to off.
	Enabled bool `mapstructure:"enabled" yaml:"enabled"`
	// PollInterval is how often to sample the clipboard. Defaults to 2s.
	PollInterval time.Duration `mapstructure:"poll_interval" yaml:"poll_interval"`
	// MinLength is the minimum rune count for plain-text content to qualify.
	// Defaults to 80.
	MinLength int `mapstructure:"min_length" yaml:"min_length"`
	// AutoIngest enqueues detected content without user prompt.
	AutoIngest bool `mapstructure:"auto_ingest" yaml:"auto_ingest"`
}

// InboxConfig configures the default inbox for new content.
type InboxConfig struct {
	// Path is the directory to use as the inbox. Defaults to ~/ctxt-inbox.
	Path string `mapstructure:"path" yaml:"path"`
	// Pipeline is the pipeline to use for inbox items. Defaults to "text.short".
	Pipeline string `mapstructure:"pipeline" yaml:"pipeline"`
	// Tags are auto-applied tags for inbox items.
	Tags []string `mapstructure:"tags" yaml:"tags"`
}

// ServerLimits is server.limits.
type ServerLimits struct {
	// Reader limits the reads of non-owner principals (ADR-089 D10).
	Reader ReaderLimits `mapstructure:"reader" yaml:"reader,omitempty"`
}
