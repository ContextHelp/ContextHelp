package urlfilter

import (
	"bytes"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const secret = "s3cr3t-value-41"

func mustFor(t *testing.T, c Config, browser string, profiles ...string) *Filter {
	t.Helper()
	f, err := c.For(browser, profiles...)
	if err != nil {
		t.Fatalf("For: %v", err)
	}
	return f
}

func level(l string) Config { return Config{Hygiene: Hygiene{Preset: l}} }

func TestHygiene_LevelsEnableTheirCategories(t *testing.T) {
	want := map[string][]string{
		LevelOff:     nil,
		LevelMinimal: {CategoryAuth, CategoryCheckout, CategoryFinance},
		LevelDefault: {CategoryAuth, CategoryCheckout, CategoryFinance, CategoryWebmail, CategoryCalendar},
		LevelStrict:  {CategoryAuth, CategoryCheckout, CategoryFinance, CategoryWebmail, CategoryCalendar, CategoryAdminConsoles},
	}
	for lvl, cats := range want {
		got := LevelCategories(lvl)
		if strings.Join(sorted(got), ",") != strings.Join(sorted(cats), ",") {
			t.Errorf("%s: categories %v, want %v", lvl, got, cats)
		}
	}
}

func TestHygiene_ZeroConfigIsTheShippedDefaultLevel(t *testing.T) {
	f := mustFor(t, Config{}, "")
	d := f.Evaluate("https://mail.google.com/mail/u/0/#inbox")
	if d.Allowed || d.Rule.Scope != "preset:default/webmail" {
		t.Fatalf("zero config: %s, want denied by preset:default/webmail", d)
	}
	if d := f.Evaluate("https://console.aws.amazon.com/ec2/home"); !d.Allowed {
		t.Fatalf("admin console under default: %s, want allowed", d)
	}
	if d := f.Evaluate("https://app.example.com/reset?token=" + secret); !d.Allowed {
		t.Fatalf("credential key under default: %s, want allowed", d)
	}
}

func TestHygiene_Strict(t *testing.T) {
	f := mustFor(t, level(LevelStrict), "")
	for _, tc := range []struct{ url, reason, scope string }{
		{"https://app.example.com/reset?token=" + secret, string(ReasonCredentialQueryKey), "preset:strict"},
		{"https://files.example.com/dl?id=7&key=" + secret, string(ReasonCredentialQueryKey), "preset:strict"},
		{"https://sso.example.org/callback?code=" + secret, string(ReasonCredentialQueryKey), "preset:strict"},
		{"https://app.example.net/view?session=" + secret, string(ReasonCredentialQueryKey), "preset:strict"},
		{"https://app.example.net/view?Session=" + secret, string(ReasonCredentialQueryKey), "preset:strict"},
		{"https://app.example.net/view?a=1;token=" + secret, string(ReasonCredentialQueryKey), "preset:strict"},
		{"https://app.example.net/view?%74oken=" + secret, string(ReasonCredentialQueryKey), "preset:strict"},
		{"https://app.example.net/view?token", string(ReasonCredentialQueryKey), "preset:strict"},
		{"https://console.aws.amazon.com/ec2/home?region=eu-west-1", string(ReasonDenyRule), "preset:strict/admin_consoles"},
		{"https://eu-west-1.console.aws.amazon.com/ec2/home", string(ReasonDenyRule), "preset:strict/admin_consoles"},
		{"https://portal.azure.com/#home", string(ReasonDenyRule), "preset:strict/admin_consoles"},
		{"https://admin.example.com/users", string(ReasonDenyRule), "preset:strict/admin_consoles"},
		{"https://mail.google.com/mail/u/0/", string(ReasonDenyRule), "preset:default/webmail"},
		{"https://accounts.google.com/signin", string(ReasonDenyRule), "preset:minimal/auth"},
	} {
		d := f.Evaluate(tc.url)
		if d.Allowed || string(d.Reason) != tc.reason || d.Rule.Scope != tc.scope {
			t.Errorf("%s: %s (reason %s, scope %s), want %s by %s", tc.url, d, d.Reason, d.Rule.Scope, tc.reason, tc.scope)
		}
	}
	for _, u := range []string{
		"https://example.com/a",
		"https://example.com/search?q=token",
		"https://example.com/page?tokens=2&keycode=13&zipcode=1&session_count=3",
		"https://example.com/docs/token#key=1",
	} {
		if d := f.Evaluate(u); !d.Allowed {
			t.Errorf("%s: %s, want allowed under strict", u, d)
		}
	}
}

func TestHygiene_CredentialDecisionNeverCarriesKeyOrValue(t *testing.T) {
	f := mustFor(t, level(LevelStrict), "")
	d := f.Evaluate("https://app.example.com/reset?token=" + secret)
	var buf bytes.Buffer
	slog.New(slog.NewTextHandler(&buf, nil)).Info("decision", "d", d)
	for _, s := range []string{d.String(), buf.String()} {
		if !strings.Contains(s, string(ReasonCredentialQueryKey)) {
			t.Errorf("%q does not name %s", s, ReasonCredentialQueryKey)
		}
		for _, leak := range []string{secret, "token", "app.example.com"} {
			if strings.Contains(s, leak) {
				t.Errorf("%q carries %q", s, leak)
			}
		}
	}
}

func TestDisplayURL_WithholdsTheQueryOfACredentialDecision(t *testing.T) {
	f := mustFor(t, level(LevelStrict), "")
	raw := "https://app.example.com/reset?a=1&token=" + secret + "#frag"
	got := DisplayURL(raw, f.Evaluate(raw))
	if strings.Contains(got, secret) || strings.Contains(got, "token") || strings.Contains(got, "frag") {
		t.Fatalf("DisplayURL = %q, carries the query or fragment", got)
	}
	if !strings.HasPrefix(got, "https://app.example.com/reset") {
		t.Fatalf("DisplayURL = %q, want the page without its query", got)
	}
	other := "https://example.com/a?x=1"
	if got := DisplayURL(other, f.Evaluate(other)); got != other {
		t.Fatalf("DisplayURL(allowed) = %q, want unchanged", got)
	}
}

func TestHygiene_OffAndMinimal(t *testing.T) {
	off := mustFor(t, level(LevelOff), "")
	for _, u := range []string{"https://mail.google.com/mail/", "https://accounts.google.com/", "https://example.com/cart"} {
		if d := off.Evaluate(u); !d.Allowed {
			t.Errorf("off: %s: %s, want allowed", u, d)
		}
	}
	if d := off.Evaluate("http://localhost:3000/"); d.Allowed {
		t.Errorf("off still keeps the builtin layer: %s", d)
	}
	min := mustFor(t, level(LevelMinimal), "")
	if d := min.Evaluate("https://mail.google.com/mail/"); !d.Allowed {
		t.Errorf("minimal: webmail %s, want allowed", d)
	}
	if d := min.Evaluate("https://shop.example.com/cart"); d.Allowed || d.Rule.Scope != "preset:minimal/checkout" {
		t.Errorf("minimal: cart %s, want preset:minimal/checkout", d)
	}
}

func TestHygiene_FinanceCanadianBanksAndWise(t *testing.T) {
	signedIn := []string{
		"https://accweb.mouv.desjardins.com/identifiantunique/securite-garantie/authentification?langueCible=fr",
		"https://secure.royalbank.com/signin.html",
		"https://easyweb.td.com/ui/gateway",
		"https://authentication.td.com/uap-ui/?consumer=easyweb&locale=en_CA",
		"https://secure.scotiabank.com/my-accounts",
		"https://auth.scotiaonline.scotiabank.com/online",
		"https://app.bnc.ca/",
		"https://www.cibconline.cibc.com/ebm-resources/public/auth-gateway/main/client/index.html",
		"https://www.tangerine.ca/app/#/login/login-id?locale=en_CA",
		"https://wise.com/home",
		"https://wise.com/balances/1234",
		"https://wise.com/account",
		"https://wise.com/activity",
		"https://wise.com/all-transactions",
		"https://wise.com/recipients",
		"https://wise.com/send",
		"https://wise.com/cards/",
		"https://wise.com/flows/send",
		"https://wise.com/settings/",
		"https://wise.com/your-account/",
	}
	public := []string{
		"https://www.desjardins.com/",
		"https://www.rbcroyalbank.com/personal.html",
		"https://www.td.com/ca/en/personal-banking",
		"https://www.scotiabank.com/ca/en/personal.html",
		"https://www.nbc.ca/",
		"https://www.cibc.com/en/personal-banking.html",
		"https://www.tangerine.ca/en/personal",
		"https://www.tangerine.ca/applications-overview",
		"https://wise.com/",
		"https://wise.com/ca/",
		"https://wise.com/help",
		"https://wise.com/send-money",
	}
	for _, lvl := range []string{LevelMinimal, LevelDefault, LevelStrict} {
		f := mustFor(t, level(lvl), "")
		for _, u := range signedIn {
			if d := f.Evaluate(u); d.Allowed || d.Rule.Scope != "preset:minimal/finance" {
				t.Errorf("%s: %s: %s, want denied by preset:minimal/finance", lvl, u, d)
			}
		}
		for _, u := range public {
			if d := f.Evaluate(u); !d.Allowed {
				t.Errorf("%s: %s: %s, want allowed", lvl, u, d)
			}
		}
	}
}

func TestHygiene_AdminConsolesMatchAFirstLabelOfAdmin(t *testing.T) {
	f := mustFor(t, level(LevelStrict), "")
	for _, u := range []string{"https://admin.example.com/", "https://admin.example.co.uk/users"} {
		if d := f.Evaluate(u); d.Allowed || d.Rule.Scope != "preset:strict/admin_consoles" {
			t.Errorf("%s: %s, want denied by preset:strict/admin_consoles", u, d)
		}
	}
	for _, u := range []string{
		"https://myadmin.example.com/", "https://www.admin-tools.com/",
		"https://foo.admin.example.com/", "https://example.com/admin.html",
	} {
		if d := f.Evaluate(u); !d.Allowed {
			t.Errorf("%s: %s, want allowed", u, d)
		}
	}
}

func TestHygiene_PathRulesMatchWholeSegments(t *testing.T) {
	f := mustFor(t, Config{}, "")
	for _, u := range []string{
		"https://shop.example.com/cart", "https://shop.example.com/cart/", "https://shop.example.com/cart/items",
		"https://shop.example.com/cart?step=2", "https://shop.example.com/checkout", "https://example.org/login",
		"https://example.org/oauth/authorize?client_id=1",
	} {
		if d := f.Evaluate(u); d.Allowed {
			t.Errorf("%s: allowed, want denied by a preset", u)
		}
	}
	for _, u := range []string{
		"https://maps.example.com/cartography", "https://shop.example.com/carts-and-wagons",
		"https://example.org/loginhelp-faq", "https://example.org/checkouts-history",
	} {
		if d := f.Evaluate(u); !d.Allowed {
			t.Errorf("%s: %s, want allowed", u, d)
		}
	}
}

func TestHygiene_CategoryOverridesAndCustom(t *testing.T) {
	c := Config{Hygiene: Hygiene{
		Preset:     LevelDefault,
		Categories: map[string]bool{CategoryWebmail: false, CategoryAdminConsoles: true},
		Custom:     map[string]CustomCategory{"work_crm": {Deny: []string{"crm.example.net"}}},
	}}
	f := mustFor(t, c, "")
	if d := f.Evaluate("https://mail.google.com/mail/"); !d.Allowed {
		t.Errorf("webmail turned off: %s, want allowed", d)
	}
	if d := f.Evaluate("https://console.aws.amazon.com/"); d.Allowed || d.Rule.Scope != "preset:strict/admin_consoles" {
		t.Errorf("admin_consoles turned on: %s", d)
	}
	if d := f.Evaluate("https://crm.example.net/deal/1"); d.Allowed || d.Rule.Scope != "custom:work_crm" {
		t.Errorf("custom category: %s", d)
	}
}

func TestHygiene_BrowserAndProfileScopes(t *testing.T) {
	c := Config{
		Hygiene: Hygiene{Preset: LevelStrict},
		Browsers: map[string]BrowserConfig{"brave": {
			Profiles: map[string]ProfileConfig{"Work": {Hygiene: Hygiene{Preset: LevelMinimal}}},
		}},
	}
	work := mustFor(t, c, "brave", "Profile 1", "Work")
	if d := work.Evaluate("https://mail.google.com/mail/"); !d.Allowed {
		t.Errorf("Work at minimal: webmail %s, want allowed", d)
	}
	other := mustFor(t, c, "brave", "Default")
	if d := other.Evaluate("https://mail.google.com/mail/"); d.Allowed {
		t.Errorf("other profile at strict: webmail allowed")
	}
}

func TestHygiene_InvalidSettingsAreErrors(t *testing.T) {
	for name, c := range map[string]Config{
		"unknown level":    level("paranoid"),
		"unknown category": {Hygiene: Hygiene{Categories: map[string]bool{"webmial": false}}},
		"bad custom rule":  {Hygiene: Hygiene{Custom: map[string]CustomCategory{"x": {Deny: []string{"a.example/path"}}}}},
		"profile level": {Browsers: map[string]BrowserConfig{"brave": {
			Profiles: map[string]ProfileConfig{"Work": {Hygiene: Hygiene{Preset: "nope"}}},
		}}},
	} {
		if _, err := c.For("brave", "Work"); err == nil {
			t.Errorf("%s: For succeeded, want an error", name)
		}
	}
}

func TestPresets_ShippedListsAreSound(t *testing.T) {
	seen := map[string]string{}
	for _, cat := range Categories() {
		rules := CategoryRules(cat)
		if len(rules) == 0 {
			t.Errorf("%s: no rules", cat)
		}
		if _, err := New(Layer{Scope: cat, Rules: Rules{Deny: rules}}); err != nil {
			t.Errorf("%s: %v", cat, err)
		}
		for _, r := range rules {
			if other, dup := seen[r]; dup {
				t.Errorf("rule %q is in both %s and %s", r, other, cat)
			}
			seen[r] = cat
		}
		if CategoryLevel(cat) == "" {
			t.Errorf("%s: no level", cat)
		}
	}
}

func TestHygiene_MergeAcrossLayers(t *testing.T) {
	var c Config
	for _, doc := range []string{
		"hygiene: {preset: strict, categories: {calendar: false}, custom: {a: {deny: [a.example.net]}}}",
		"hygiene: {categories: {webmail: false}, custom: {a: {deny: [b.example.net]}}}",
		"hygiene: {preset: minimal}",
	} {
		if err := yaml.Unmarshal([]byte(doc), &c); err != nil {
			t.Fatal(err)
		}
	}
	h := c.Hygiene
	if h.Preset != LevelMinimal {
		t.Errorf("preset %q, want the later layer's minimal", h.Preset)
	}
	if h.Categories[CategoryCalendar] || h.Categories[CategoryWebmail] || len(h.Categories) != 2 {
		t.Errorf("categories %v, want both overrides kept", h.Categories)
	}
	if got := strings.Join(h.Custom["a"].Deny, ","); got != "a.example.net,b.example.net" {
		t.Errorf("custom deny %q, want the union", got)
	}
}

func TestLoweringFrom_KeepsOnlyTrustedLoweringKnobs(t *testing.T) {
	// merged holds every layer; trusted holds every layer but the
	// project file a cloned repository can supply.
	merged := Config{
		Hygiene: Hygiene{Preset: LevelOff, Categories: map[string]bool{CategoryWebmail: false, CategoryAdminConsoles: true}},
		Browsers: map[string]BrowserConfig{"brave": {
			Hygiene:  Hygiene{Preset: LevelMinimal},
			Profiles: map[string]ProfileConfig{"Work": {Hygiene: Hygiene{Categories: map[string]bool{CategoryAuth: false}}}},
		}},
	}
	trusted := Config{Hygiene: Hygiene{Preset: LevelStrict}}

	got, ignored := merged.LoweringFrom(trusted)
	if got.Hygiene.Preset != LevelStrict {
		t.Errorf("global preset %q, want the trusted strict", got.Hygiene.Preset)
	}
	if v, ok := got.Hygiene.Categories[CategoryWebmail]; ok {
		t.Errorf("webmail override kept (%v), want dropped", v)
	}
	if !got.Hygiene.Categories[CategoryAdminConsoles] {
		t.Errorf("raising override dropped")
	}
	if p := got.Browsers["brave"].Hygiene.Preset; p != "" {
		t.Errorf("browser preset %q, want dropped", p)
	}
	if _, ok := got.Browsers["brave"].Profiles["Work"].Hygiene.Categories[CategoryAuth]; ok {
		t.Errorf("profile category override kept")
	}
	want := []string{
		"capture.url_filter.browsers.brave.hygiene.preset",
		"capture.url_filter.browsers.brave.profiles.Work.hygiene.categories.auth",
		"capture.url_filter.hygiene.categories.webmail",
		"capture.url_filter.hygiene.preset",
	}
	if strings.Join(ignored, "\n") != strings.Join(want, "\n") {
		t.Errorf("ignored keys\n%s\nwant\n%s", strings.Join(ignored, "\n"), strings.Join(want, "\n"))
	}
	if merged.Hygiene.Categories[CategoryWebmail] != false || len(merged.Hygiene.Categories) != 2 {
		t.Errorf("LoweringFrom changed its receiver")
	}

	// The same lowering knobs from a trusted layer stay.
	same, ignored := merged.LoweringFrom(merged)
	if len(ignored) != 0 || same.Hygiene.Preset != LevelOff {
		t.Errorf("trusted lowering knobs: preset %q, ignored %v", same.Hygiene.Preset, ignored)
	}
}

func sorted(s []string) []string { return slices.Sorted(slices.Values(s)) }
