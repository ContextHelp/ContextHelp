package config

import (
	"fmt"
	"net/mail"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

// AuthSignInSignup is the self-registration ceremony (ADR-089 §4): a
// public route that takes an email and a signup ticket and mails a
// verification link. It runs only when server.topics declares topics.
const AuthSignInSignup = "signup"

// Approval modes of a signup ticket (ADR-089 §6).
const (
	// ApprovalAuto places the verified person in the ticket's audiences.
	ApprovalAuto = "auto"
	// ApprovalManual creates the person with no audience; the owner adds
	// them.
	ApprovalManual = "manual"
)

// Bot challenge providers of the signup route (ADR-089 §5).
const (
	ChallengeDisabled  = "disabled"
	ChallengeTurnstile = "turnstile"
)

// Defaults of the signup abuse controls (ADR-089 §5).
const (
	DefaultMaxPendingPerTicket = 500
	DefaultMailBudgetPerHour   = 100
	DefaultVerifyTTL           = 24 * time.Hour
	DefaultReaderRatePerMinute = 60
	DefaultReaderStreams       = 2
)

// TopicsConfig is server.topics: what a publisher instance distributes
// and how readers register for it (ADR-089).
type TopicsConfig struct {
	// DefaultApproval is the approval mode of a signup ticket that sets
	// none: auto or manual. Unset means manual (fail closed).
	DefaultApproval string `mapstructure:"default_approval" yaml:"default_approval,omitempty"`
	// Items declares the topics: each one an audience plus a share policy.
	Items []TopicConfig `mapstructure:"items" yaml:"items,omitempty"`
	// Signup configures the public signup route.
	Signup SignupConfig `mapstructure:"signup" yaml:"signup,omitempty"`
	// Exclude keeps objects out of every topic, tagged or not: the
	// leak guard of an instance whose store also holds private captures.
	Exclude TopicExclude `mapstructure:"exclude" yaml:"exclude,omitempty"`
	// RequireTags are tag labels an object must carry besides a topic's
	// slug to be shared (an allowlist marker such as shareable); they
	// apply to every topic, and a topic's own list adds to them.
	RequireTags []string `mapstructure:"require_tags" yaml:"require_tags,omitempty"`
}

// TopicExclude names what a topic's share policy keeps out even when
// the object carries the topic tag: the policy is the tag AND NOT any
// of these. Profiles, sources and tags match exactly.
type TopicExclude struct {
	// Profiles are profile ids whose objects are never shared.
	Profiles []string `mapstructure:"profiles" yaml:"profiles,omitempty"`
	// Sources are object sources (file, stdin, a watch or URL source)
	// whose objects are never shared.
	Sources []string `mapstructure:"sources" yaml:"sources,omitempty"`
	// Classes are content classes (ADR-080 §3, such as personal) whose
	// objects and parts are never shared.
	Classes []string `mapstructure:"classes" yaml:"classes,omitempty"`
	// Tags are tag labels whose objects are never shared.
	Tags []string `mapstructure:"tags" yaml:"tags,omitempty"`
}

// Empty reports whether nothing is excluded.
func (e TopicExclude) Empty() bool {
	return len(e.Profiles)+len(e.Sources)+len(e.Classes)+len(e.Tags) == 0
}

// Merge returns e plus o, without duplicates, order kept.
func (e TopicExclude) Merge(o TopicExclude) TopicExclude {
	union := func(a, b []string) []string {
		var out []string
		for _, v := range append(append([]string(nil), a...), b...) {
			if !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
		return out
	}
	return TopicExclude{
		Profiles: union(e.Profiles, o.Profiles),
		Sources:  union(e.Sources, o.Sources),
		Classes:  union(e.Classes, o.Classes),
		Tags:     union(e.Tags, o.Tags),
	}
}

// TopicConfig declares one topic. Its slug is the blog tag slug; the
// policy filters on the tag, so only objects carrying it are shared.
type TopicConfig struct {
	Slug string `mapstructure:"slug" yaml:"slug"`
	// Fields is the share policy's per-type field projection. Unset
	// means every field ("*": ["*"]), content included.
	Fields map[string][]string `mapstructure:"fields" yaml:"fields,omitempty"`
	// Search lists the search modes the topic opens (fts, vector, rsql,
	// graph). Unset means fts and vector.
	Search []string `mapstructure:"search" yaml:"search,omitempty"`
	// MCP opens the MCP mount to the topic's readers.
	MCP bool `mapstructure:"mcp" yaml:"mcp,omitempty"`
	// Groups names the registrant groups (blog, customers) a signup
	// ticket may carry this topic for. A ticket of group G may bind only
	// topics listing G.
	Groups []string `mapstructure:"groups" yaml:"groups,omitempty"`
	// Exclude narrows this topic further; server.topics.exclude applies
	// to every topic as well (see TopicsConfig.EffectiveItems).
	Exclude TopicExclude `mapstructure:"exclude" yaml:"exclude,omitempty"`
	// RequireTags are further tags the topic's objects must carry;
	// server.topics.require_tags applies as well.
	RequireTags []string `mapstructure:"require_tags" yaml:"require_tags,omitempty"`
}

// SignupConfig is server.topics.signup.
type SignupConfig struct {
	// Challenge is the bot challenge the signup request must pass.
	Challenge ChallengeConfig `mapstructure:"challenge" yaml:"challenge,omitempty"`
	// MaxPendingPerTicket caps the unverified signups one ticket holds.
	MaxPendingPerTicket int `mapstructure:"max_pending_per_ticket" yaml:"max_pending_per_ticket,omitempty"`
	// MailBudgetPerHour caps the verification mails sent per hour; past
	// it signup still answers 202 and sends nothing.
	MailBudgetPerHour int `mapstructure:"mail_budget_per_hour" yaml:"mail_budget_per_hour,omitempty"`
	// AllowedOrigins are the browser origins (the blog) whose forms may
	// POST to the signup route cross-origin.
	AllowedOrigins []string `mapstructure:"allowed_origins" yaml:"allowed_origins,omitempty"`
}

// ChallengeConfig selects the bot challenge provider.
type ChallengeConfig struct {
	// Provider is disabled (the default: no token required) or turnstile.
	Provider string `mapstructure:"provider" yaml:"provider,omitempty"`
	// Secret is the provider's server-side secret.
	Secret string `mapstructure:"secret" yaml:"secret,omitempty" secret:"true"`
}

// LinksConfig is server.auth.links (ADR-079 §2 sketch, ADR-089 §8).
type LinksConfig struct {
	// VerifyTTL is how long an emailed verification link can be
	// followed. Unset means 24h.
	VerifyTTL time.Duration `mapstructure:"verify_ttl" yaml:"verify_ttl,omitempty"`
	// Email delivers verification links; absent means signup is not
	// available.
	Email MailerConfig `mapstructure:"email" yaml:"email,omitempty"`
}

// MailerConfig is the SMTP relay verification mail goes through. It is
// separate from security.alerts.smtp, which has a fixed recipient.
type MailerConfig struct {
	Host     string `mapstructure:"host" yaml:"host,omitempty"`
	Port     int    `mapstructure:"port" yaml:"port,omitempty"`
	Username string `mapstructure:"username" yaml:"username,omitempty"`
	Password string `mapstructure:"password" yaml:"password,omitempty" secret:"true"`
	// From is the sender, a bare address or "Name <address>".
	From string `mapstructure:"from" yaml:"from,omitempty"`
	// StartTLS upgrades the connection before authenticating.
	StartTLS bool `mapstructure:"starttls" yaml:"starttls,omitempty"`
}

// Configured reports whether a relay is set.
func (m MailerConfig) Configured() bool { return m.Host != "" && m.From != "" }

// ReaderLimits is server.limits.reader: per-principal read limits for
// non-owner callers (ADR-089 D10).
type ReaderLimits struct {
	// RatePerMinute caps object, search and MCP reads per principal.
	// Unset means 60; negative disables.
	RatePerMinute int `mapstructure:"rate_per_minute" yaml:"rate_per_minute,omitempty"`
	// Streams caps concurrent /events connections per principal. Unset
	// means 2; negative disables.
	Streams int `mapstructure:"streams" yaml:"streams,omitempty"`
}

// EffectiveRate is RatePerMinute with its default; 0 means no limit.
func (l ReaderLimits) EffectiveRate() int {
	switch {
	case l.RatePerMinute < 0:
		return 0
	case l.RatePerMinute == 0:
		return DefaultReaderRatePerMinute
	}
	return l.RatePerMinute
}

// EffectiveStreams is Streams with its default; 0 means no limit.
func (l ReaderLimits) EffectiveStreams() int {
	switch {
	case l.Streams < 0:
		return 0
	case l.Streams == 0:
		return DefaultReaderStreams
	}
	return l.Streams
}

// EffectiveApproval is DefaultApproval, manual when unset.
func (t TopicsConfig) EffectiveApproval() string {
	if t.DefaultApproval == "" {
		return ApprovalManual
	}
	return t.DefaultApproval
}

// EffectiveItems returns the declared topics, each with the global
// server.topics.exclude merged into its own. Reconcile takes this, so a
// topic never shares what the instance excludes.
func (t TopicsConfig) EffectiveItems() []TopicConfig {
	out := make([]TopicConfig, len(t.Items))
	for i, it := range t.Items {
		it.Exclude = t.Exclude.Merge(it.Exclude)
		it.RequireTags = TopicExclude{Tags: t.RequireTags}.Merge(TopicExclude{Tags: it.RequireTags}).Tags
		out[i] = it
	}
	return out
}

// Slugs returns the declared slugs.
func (t TopicsConfig) Slugs() []string {
	out := make([]string, len(t.Items))
	for i, it := range t.Items {
		out[i] = it.Slug
	}
	return out
}

// SignupEnabled reports whether the signup route is mounted: topics
// declared and signup listed in server.auth.sign_in.
func (c *Config) SignupEnabled() bool {
	return len(c.Server.Topics.Items) > 0 && slices.Contains(c.Server.Auth.EffectiveSignIn(), AuthSignInSignup)
}

var topicClassRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

var topicSlugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,56}$`)

// validateTopicExclude checks one exclude block: class names, and
// profile, source and tag values the policy filter can carry.
func validateTopicExclude(field string, e TopicExclude) []ValidationError {
	var errs []ValidationError
	for _, c := range e.Classes {
		if !topicClassRe.MatchString(c) {
			errs = append(errs, ValidationError{Field: field + ".classes", Message: fmt.Sprintf("class %q: want 1-64 chars of [a-z0-9_-], starting with a letter", c)})
		}
	}
	for name, vals := range map[string][]string{"profiles": e.Profiles, "sources": e.Sources, "tags": e.Tags} {
		for _, v := range vals {
			if v == "" || len(v) > 512 || strings.ContainsAny(v, "\"'") || strings.IndexFunc(v, unicode.IsControl) >= 0 {
				errs = append(errs, ValidationError{Field: field + "." + name, Message: fmt.Sprintf("value %q: must be non-empty, without quotes or control characters", v)})
			}
		}
	}
	return errs
}

// validateTopics checks server.topics and the signup prerequisites.
func validateTopics(c *Config) []ValidationError {
	var errs []ValidationError
	t := c.Server.Topics
	add := func(field, msg string) { errs = append(errs, ValidationError{Field: field, Message: msg}) }

	switch t.DefaultApproval {
	case "", ApprovalAuto, ApprovalManual:
	default:
		add("server.topics.default_approval", fmt.Sprintf("must be %s or %s", ApprovalAuto, ApprovalManual))
	}
	seen := map[string]bool{}
	for i, it := range t.Items {
		f := fmt.Sprintf("server.topics.items[%d]", i)
		switch {
		case !topicSlugRe.MatchString(it.Slug):
			add(f+".slug", "must be a lowercase blog tag slug: letters, digits and hyphens")
		case seen[it.Slug]:
			add(f+".slug", fmt.Sprintf("%q is declared twice", it.Slug))
		}
		seen[it.Slug] = true
		for _, m := range it.Search {
			if !slices.Contains([]string{"fts", "vector", "rsql", "graph"}, m) {
				add(f+".search", fmt.Sprintf("unknown search mode %q", m))
			}
		}
	}
	errs = append(errs, validateTopicExclude("server.topics.exclude", t.Exclude)...)
	errs = append(errs, validateTopicExclude("server.topics.require_tags", TopicExclude{Tags: t.RequireTags})...)
	for i, it := range t.Items {
		errs = append(errs, validateTopicExclude(fmt.Sprintf("server.topics.items[%d].exclude", i), it.Exclude)...)
		errs = append(errs, validateTopicExclude(fmt.Sprintf("server.topics.items[%d].require_tags", i), TopicExclude{Tags: it.RequireTags})...)
	}
	switch t.Signup.Challenge.Provider {
	case "", ChallengeDisabled:
	case ChallengeTurnstile:
		if t.Signup.Challenge.Secret == "" {
			add("server.topics.signup.challenge.secret", "the turnstile provider needs its secret")
		}
	default:
		add("server.topics.signup.challenge.provider", fmt.Sprintf("must be %s or %s", ChallengeDisabled, ChallengeTurnstile))
	}
	for i, o := range t.Signup.AllowedOrigins {
		if !strings.HasPrefix(o, "https://") && !strings.HasPrefix(o, "http://") {
			add(fmt.Sprintf("server.topics.signup.allowed_origins[%d]", i), "must be an origin such as https://blog.example.net")
		}
	}
	if slices.Contains(c.Server.Auth.SignIn, AuthSignInSignup) {
		if len(t.Items) == 0 {
			add("server.auth.sign_in", "signup needs at least one topic in server.topics.items")
		}
		m := c.Server.Auth.Links.Email
		if !m.Configured() {
			add("server.auth.links.email", "signup needs a mail relay: set host and from")
		} else if _, err := mail.ParseAddress(m.From); err != nil {
			add("server.auth.links.email.from", "not an email address: "+err.Error())
		}
	}
	return errs
}
