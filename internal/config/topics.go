package config

import (
	"fmt"
	"net/mail"
	"regexp"
	"slices"
	"strings"
	"time"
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

var topicSlugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,56}$`)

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
