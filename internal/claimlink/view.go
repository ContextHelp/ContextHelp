package claimlink

// LinkEnd is one end of a claim link: the claim, as the viewer reads
// it.
type LinkEnd struct {
	ClaimID     string `json:"claim_id"`
	ObjectID    string `json:"object_id"`
	Lang        string `json:"lang,omitempty"`
	AsOf        string `json:"as_of,omitempty"`
	Proposition string `json:"proposition"`
	Quote       string `json:"quote,omitempty"`
}

// LinkView is one typed link between two claims, with the provenance
// the linker recorded. The link reads From -[Type]-> To; for duplicates
// and complements the order carries no meaning, and for supersedes From is
// the newer claim.
type LinkView struct {
	Type       string  `json:"type"`
	From       LinkEnd `json:"from"`
	To         LinkEnd `json:"to"`
	Confidence float64 `json:"confidence"`
	Reason     string  `json:"reason,omitempty"`
	DetectedBy string  `json:"detected_by,omitempty"`
	Model      string  `json:"model,omitempty"`
	DetectedAt string  `json:"detected_at,omitempty"`
	// OrderUnknown: the model saw an update but the dates did not order
	// the two claims, so the link is contradicts. NumberMismatch: the two
	// quotes state different figures.
	OrderUnknown   bool `json:"order_unknown,omitempty"`
	NumberMismatch bool `json:"number_mismatch,omitempty"`
}
