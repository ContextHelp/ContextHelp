package dpkmsclient

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
)

// ObligationStatus is the status document of an obligation
// (bos.obligations/v1) as dpkms answers it: state "applied" with a
// receipt once done, "accepted" with a message and no receipt while it
// is pending, "failed" with a code and message when refused.
type ObligationStatus struct {
	ID      string             `json:"id"`
	State   string             `json:"state"`
	Receipt *ObligationReceipt `json:"receipt,omitempty"`
	Code    string             `json:"code,omitempty"`
	Message string             `json:"message,omitempty"`
}

// ObligationReceipt is the receipt of an applied obligation: what it
// acted on and the SHA-256 digest of its subjects.
type ObligationReceipt struct {
	CompletedAt string `json:"completed_at"`
	Counts      struct {
		Objects int64            `json:"objects"`
		Derived map[string]int64 `json:"derived,omitempty"`
	} `json:"counts"`
	Absent []string `json:"absent,omitempty"`
	Digest string   `json:"digest"`
}

// Obligation states dpkms answers.
const (
	ObligationApplied  = "applied"
	ObligationAccepted = "accepted"
)

// ApplyObligation sends doc, a bos.obligations/v1 obligation document
// (JSON: id, kind, subjects, effective_at, ...), to POST
// /api/v1/obligations (scope delete:objects, owner only) and returns the
// served status document and its decoded form. 200 is a done (or
// replayed) obligation; 202 is an erase accepted and pending, with no
// receipt: sending the same document again runs it again. A refusal
// (400 obligation_invalid, 409 hold_in_force or id_reused, 503
// unavailable) is an error carrying the document's code and message.
func (c *Client) ApplyObligation(ctx context.Context, doc json.RawMessage) (json.RawMessage, ObligationStatus, error) {
	var raw json.RawMessage
	req := Request{Method: http.MethodPost, Path: "/api/v1/obligations", Body: doc}
	_, err := c.DoAccepted(ctx, req, &raw, &raw)
	if err != nil {
		var re *RemoteError
		if errors.As(err, &re) && re.Code == "" {
			var st ObligationStatus
			if json.Unmarshal(re.Body, &st) == nil && st.Code != "" {
				re.Code, re.Message = st.Code, st.Message
			}
		}
		return nil, ObligationStatus{}, err
	}
	var st ObligationStatus
	if err := c.decode(req, raw, &st); err != nil {
		return nil, ObligationStatus{}, err
	}
	return raw, st, nil
}
