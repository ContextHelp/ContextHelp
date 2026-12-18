package urlfilter

import "slices"

// Hygiene levels, lowest protection first. ShippedLevel applies when no
// config layer names one.
const (
	LevelOff     = "off"
	LevelMinimal = "minimal"
	LevelDefault = "default"
	LevelStrict  = "strict"

	ShippedLevel = LevelDefault
)

// Levels lists the hygiene levels, lowest protection first.
func Levels() []string { return []string{LevelOff, LevelMinimal, LevelDefault, LevelStrict} }

// Shipped noise categories. A host belongs to exactly one category.
const (
	CategoryAuth          = "auth"
	CategoryCheckout      = "checkout"
	CategoryFinance       = "finance"
	CategoryWebmail       = "webmail"
	CategoryCalendar      = "calendar"
	CategoryAdminConsoles = "admin_consoles"
)

// credentialQueryKeys are the query keys the strict level refuses. The
// check compares whole keys, case-insensitively, after unescaping.
var credentialQueryKeys = []string{"token", "key", "code", "session"}

// category is one shipped preset: the lowest level that enables it and
// its deny rules. Rules use the url_filter syntax with one difference:
// a URL-form path without * matches whole path segments, so
// "*://*/cart" matches /cart, /cart/x and /cart?x but not /cartography.
// A host glob is anchored, so "admin.*" matches hosts whose first label
// is admin and nothing else.
// Only generic entries belong here, never user- or organization-specific
// ones; a list change is a release-note item.
type category struct {
	name  string
	level string
	deny  []string
}

var categories = []category{
	{CategoryAuth, LevelMinimal, []string{
		"accounts.google.com",
		"login.microsoftonline.com",
		"login.live.com",
		"*.okta.com",
		"*.auth0.com",
		"appleid.apple.com",
		"*://*/login",
		"*://*/signin",
		"*://*/oauth/authorize",
	}},
	{CategoryCheckout, LevelMinimal, []string{
		"*://*/checkout",
		"*://*/cart",
		"checkout.stripe.com",
		"*://*.paypal.com/checkoutnow*",
	}},
	{CategoryFinance, LevelMinimal, []string{
		"secure.chase.com",
		"secure.bankofamerica.com",
		"connect.secure.wellsfargo.com",
		"online.citi.com",
		"client.schwab.com",
		"digital.fidelity.com",
		"app.revolut.com",
		"app.n26.com",
		"app.monzo.com",
		"*://www.paypal.com/myaccount",
		"accweb.mouv.desjardins.com",
		"secure.royalbank.com",
		"easyweb.td.com",
		"authentication.td.com",
		"secure.scotiabank.com",
		"auth.scotiaonline.scotiabank.com",
		"app.bnc.ca",
		"www.cibconline.cibc.com",
		"*://www.tangerine.ca/app",
		"*://wise.com/home",
		"*://wise.com/balances",
		"*://wise.com/account",
		"*://wise.com/activity",
		"*://wise.com/all-transactions",
		"*://wise.com/recipients",
		"*://wise.com/send",
		"*://wise.com/cards",
		"*://wise.com/flows",
		"*://wise.com/settings",
		"*://wise.com/your-account",
	}},
	{CategoryWebmail, LevelDefault, []string{
		"mail.google.com",
		"outlook.live.com",
		"mail.yahoo.com",
		"*://outlook.office.com/mail",
		"*://outlook.office365.com/mail",
		"mail.proton.me",
		"mail.zoho.com",
		"mail.aol.com",
		"app.fastmail.com",
		"*://www.icloud.com/mail",
	}},
	{CategoryCalendar, LevelDefault, []string{
		"calendar.google.com",
		"calendar.proton.me",
		"*://outlook.office.com/calendar",
		"*://outlook.office365.com/calendar",
		"*://www.icloud.com/calendar",
	}},
	{CategoryAdminConsoles, LevelStrict, []string{
		"*.console.aws.amazon.com",
		"console.cloud.google.com",
		"portal.azure.com",
		"admin.google.com",
		"admin.microsoft.com",
		"dash.cloudflare.com",
		"admin.*",
	}},
}

// Categories lists the shipped category names in evaluation order.
func Categories() []string {
	out := make([]string, len(categories))
	for i, c := range categories {
		out[i] = c.name
	}
	return out
}

// CategoryRules returns a copy of a shipped category's deny rules; nil
// for an unknown name.
func CategoryRules(name string) []string {
	if c, ok := lookupCategory(name); ok {
		return slices.Clone(c.deny)
	}
	return nil
}

// CategoryLevel is the lowest level that enables a shipped category;
// "" for an unknown name.
func CategoryLevel(name string) string {
	c, _ := lookupCategory(name)
	return c.level
}

// LevelCategories lists the categories a level enables, in evaluation
// order; nil for off or an unknown level.
func LevelCategories(level string) []string {
	rank := levelRank(level)
	if rank <= 0 {
		return nil
	}
	var out []string
	for _, c := range categories {
		if levelRank(c.level) <= rank {
			out = append(out, c.name)
		}
	}
	return out
}

// LevelChecksCredentialKeys reports whether a level refuses URLs whose
// query carries a credential key.
func LevelChecksCredentialKeys(level string) bool { return level == LevelStrict }

// CredentialQueryKeys returns a copy of the query keys strict refuses.
func CredentialQueryKeys() []string { return slices.Clone(credentialQueryKeys) }

func lookupCategory(name string) (category, bool) {
	for _, c := range categories {
		if c.name == name {
			return c, true
		}
	}
	return category{}, false
}

// levelRank orders levels; -1 for an unknown one.
func levelRank(level string) int { return slices.Index(Levels(), level) }
