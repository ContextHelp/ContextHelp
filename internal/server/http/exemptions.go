package http

import "time"

// ExemptReason says why an apiRoutes row has no command behind it
// (ADR-093 §2). It is a closed set of typed values, never free text:
// ExemptOwnerWaiver, ExemptPermanent and ExemptPendingCommand. Every
// exempt row is pinned, row by row, in exemptions_pinned.go.
type ExemptReason interface {
	// ExemptKind names the kind: "waiver", "permanent" or "pending".
	ExemptKind() string
}

// ExemptOwnerWaiver is the owner's dated waiver for a route that
// predates the rule (ADR-093 Attachment A). Until is the end date: on
// that day the waiver has expired and the guard fails until the command
// ships or the owner records an extension. FollowUp is a plain
// description of the commands that clear it.
type ExemptOwnerWaiver struct {
	Group    string
	Until    time.Time
	FollowUp string
}

// ExemptKind implements ExemptReason.
func (ExemptOwnerWaiver) ExemptKind() string { return "waiver" }

// PermanentCategory is one of the closed set of permanent exemption
// categories (ADR-093 §5).
type PermanentCategory string

// The permanent exemption categories. Nothing else is permanently
// exempt; a new category fails the guard.
const (
	PermanentFederationPush   PermanentCategory = "federation peer push"
	PermanentUISession        PermanentCategory = "UI browser session"
	PermanentMCP              PermanentCategory = "MCP"
	PermanentStewardElevation PermanentCategory = "steward elevation"
)

// ExemptPermanent is a route that keeps no command by design (ADR-093
// §5), with the reason recorded there.
type ExemptPermanent struct {
	Category PermanentCategory
	Reason   string
}

// ExemptKind implements ExemptReason.
func (ExemptPermanent) ExemptKind() string { return "permanent" }

// ExemptPendingCommand marks a route whose command lands later on the
// same branch. Command names that command in plain words. It never
// reaches a merge: the branch adds a test that no pending row remains
// before it merges.
type ExemptPendingCommand struct {
	Command string
}

// ExemptKind implements ExemptReason.
func (ExemptPendingCommand) ExemptKind() string { return "pending" }

// PinnedExemption is one pinned exempt row: method, pattern and reason.
type PinnedExemption struct {
	Method  string
	Pattern string
	Reason  ExemptReason
}

// MessageTextWaiver is the one non-route waiver (ADR-093 Attachment B):
// handler functions that still put error text in a 500 body, and the
// search 400 that carries internal text. Sites only shrinks.
type MessageTextWaiver struct {
	Until    time.Time
	FollowUp string
	Sites    []MessageTextSite
}

// MessageTextSite is one handler function, by file and function name
// (no line numbers, so edits elsewhere in the file do not move it).
type MessageTextSite struct {
	File string
	Func string
}

// PinnedExemptions returns the pinned exempt rows, in table order.
func PinnedExemptions() []PinnedExemption {
	return append([]PinnedExemption(nil), pinnedExemptions...)
}

// PinnedMessageTextWaiver returns the pinned message-text waiver.
func PinnedMessageTextWaiver() MessageTextWaiver {
	w := messageTextWaiver
	w.Sites = append([]MessageTextSite(nil), w.Sites...)
	return w
}

// day is a calendar date at midnight UTC.
func day(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}
