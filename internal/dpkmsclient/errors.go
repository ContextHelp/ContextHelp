package dpkmsclient

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"hop.top/kit/go/console/output"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/config"
)

// credentialForOtherFix is the suggested fix of a refused credential
// delivery: an admin other than the owner asking for a key, a sign-in
// link, an invite or an identity for another principal.
const credentialForOtherFix = "Only the owner can issue a key, a sign-in link, an invite or an identity for another principal. " +
	"Ask the owner to run this command, or create a key for yourself with 'ctxt auth key create' without --principal."

// codeContentProviderUnavailable is the dpkms error code of a content
// request no usable model can answer (internal/server/http mirrors it).
const codeContentProviderUnavailable = "CONTENT_PROVIDER_UNAVAILABLE"

// codeKeyUnavailable is the dpkms error code of a write the instance
// refused because its key provider is unavailable (a sealed page set
// note, say): nothing was written.
const codeKeyUnavailable = "KEY_UNAVAILABLE"

// keyUnavailableFix is the suggested fix of a write refused for want of
// the instance's key.
const keyUnavailableFix = "the dpkms instance's key provider is unavailable: restore it (the instance's keys settings, " +
	"or the key service they name), then run the command again"

// codeHoldInForce is the dpkms error code of a change refused because
// an active hold covers what it would change: nothing was changed.
const codeHoldInForce = "hold_in_force"

// holdInForceFix is the suggested fix of a change refused by a hold.
const holdInForceFix = "an active hold covers this: see it with 'ctxt hold list'; once the hold may end, " +
	"release it with 'ctxt hold release' (a hold placed by an authority only it can release), then run the command again"

// CodeContentNoObjects is the dpkms error code of a content request whose
// scope selected no object.
const CodeContentNoObjects = "CONTENT_NO_OBJECTS"

// codeContentUncited and codeContentBadReply are model failures worth
// retrying: the next generation may cite or answer in shape.
const (
	codeContentUncited  = "CONTENT_UNCITED"
	codeContentBadReply = "CONTENT_BAD_REPLY"
)

// maxErrorBody caps how much of a non-2xx body is read and kept.
const maxErrorBody = 64 << 10

// maxMessageBody caps a non-envelope body quoted in an error message.
const maxMessageBody = 512

// RemoteError is a non-2xx answer from dpkms. The envelope Do returns
// retains it, so callers can branch on the dpkms error code (for example
// POLICY_DENIED or ENTITLEMENT_REQUIRED) or decode Body (a 503 from
// /healthz still carries the health report).
type RemoteError struct {
	// URL is the endpoint's base URL as Client.URL shows it: any
	// credential it embeds is masked.
	URL string
	// StatusCode is the HTTP status.
	StatusCode int
	// Code and Message come from the dpkms error envelope
	// ({"error":{"code","message"}}); both are empty when the body is not
	// one.
	Code    string
	Message string
	// Body is the raw response body, capped at 64 KiB.
	Body []byte
	// RetryAfter is the answer's Retry-After (whole seconds); zero when
	// it sent none.
	RetryAfter time.Duration
}

// CodeNotAuthority is the dpkms error code of the 403 a caller gets for
// acting as the access authority without being it: under its source, or
// on one of its records (internal/server/http mirrors it). It refuses
// that one request; the caller's other requests are unaffected.
const CodeNotAuthority = "NOT_AUTHORITY"

// IsEraseRefusal reports whether err is a refusal of an erasure by
// source key that erased nothing: NOT_AUTHORITY (an authority record),
// NOT_SHARED (a change the caller may not make) or hold_in_force.
func IsEraseRefusal(err error) bool {
	var re *RemoteError
	if !errors.As(err, &re) {
		return false
	}
	switch re.Code {
	case CodeNotAuthority, codeNotShared, codeHoldInForce:
		return true
	}
	return false
}

// codeNotShared is the dpkms error code of a request refused because
// what it names is not shared with the caller, or is a change it may
// not make.
const codeNotShared = "NOT_SHARED"

// IsNotAuthority reports whether err is dpkms's NOT_AUTHORITY refusal.
func IsNotAuthority(err error) bool {
	var re *RemoteError
	return errors.As(err, &re) && re.Code == CodeNotAuthority
}

// RetryAfterOf is the Retry-After of a 429 or 503 answer in err's
// chain; false for any other error or when the server sent none.
func RetryAfterOf(err error) (time.Duration, bool) {
	var re *RemoteError
	if !errors.As(err, &re) || re.RetryAfter <= 0 {
		return 0, false
	}
	if re.StatusCode != http.StatusTooManyRequests && re.StatusCode != http.StatusServiceUnavailable {
		return 0, false
	}
	return re.RetryAfter, true
}

// parseRetryAfter reads a Retry-After header given in seconds; an
// HTTP-date or anything else is zero.
func parseRetryAfter(h http.Header) time.Duration {
	secs, err := strconv.Atoi(strings.TrimSpace(h.Get("Retry-After")))
	if err != nil || secs < 0 {
		return 0
	}
	return time.Duration(secs) * time.Second
}

// Error renders the status with the dpkms code and message.
func (e *RemoteError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "dpkms at %s returned %d", e.URL, e.StatusCode)
	if e.Code != "" {
		b.WriteString(" " + e.Code)
	}
	msg := e.Message
	if msg == "" && e.Code == "" {
		msg = strings.TrimSpace(string(e.Body))
		if len(msg) > maxMessageBody {
			msg = msg[:maxMessageBody] + "…"
		}
	}
	if msg == "" {
		msg = http.StatusText(e.StatusCode)
	}
	b.WriteString(": " + msg)
	return b.String()
}

// statusClass maps a dpkms HTTP status to kit's class and exit code.
func statusClass(status int) (code string, exit int) {
	switch {
	case status == http.StatusUnauthorized, status == http.StatusForbidden:
		return output.CodeUnauthorized, output.ExitUnauthorized
	case status == http.StatusNotFound:
		return output.CodeNotFound, output.ExitNotFound
	case status == http.StatusConflict, status == http.StatusPreconditionFailed:
		// 412: a conditional write (If-Match) lost to a newer version.
		return output.CodeConflict, output.ExitConflict
	case status == http.StatusBadRequest, status == http.StatusUnprocessableEntity,
		status == http.StatusRequestEntityTooLarge:
		// 413: the request is too large to send as given; the caller
		// changes it.
		return output.CodeUsage, output.ExitUsage
	case status == http.StatusTooManyRequests:
		return output.CodeRateLimited, output.ExitRateLimited
	case status >= http.StatusInternalServerError:
		return output.CodeTransient, output.ExitTransient
	default:
		return output.CodeGeneric, output.ExitGeneric
	}
}

// statusError builds the envelope for a non-2xx answer.
func (c *Client) statusError(status int, header http.Header, body []byte) error {
	re := &RemoteError{URL: c.shown, StatusCode: status, Body: body, RetryAfter: parseRetryAfter(header)}
	var env struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &env) == nil {
		re.Code, re.Message = env.Error.Code, env.Error.Message
	}
	code, exit := statusClass(status)
	if re.Code == codeContentProviderUnavailable || re.Code == codeKeyUnavailable {
		// No model can answer a mode that must not invent text: the
		// instance lacks a prerequisite, as for an unreachable one.
		code, exit = output.CodePrerequisite, output.ExitPrerequisite
	}
	if re.Code == codeContentUncited || re.Code == codeContentBadReply {
		code, exit = output.CodeTransient, output.ExitTransient
	}
	e := output.WrapError(re, code, exit)
	switch {
	case re.Code == authn.CodeCredentialForOtherPrincipal:
		// The key is genuine; only the owner may ask for this.
		e.SuggestedFix = credentialForOtherFix
	case re.Code == CodeEventIDExpired:
		e.SuggestedFix = "re-read current state (ctxt find, ctxt list), then follow again without --last-event-id"
	case re.Code == codeKeyUnavailable:
		e.SuggestedFix = keyUnavailableFix
	case re.Code == codeHoldInForce:
		e.SuggestedFix = holdInForceFix
	case re.Code == codeContentProviderUnavailable:
		e.SuggestedFix = "set providers.content (or providers.llm) on the dpkms instance to a model that can run, " +
			"or use a named type (brief, plan, summary, draft), which lists sources without one"
	case code == output.CodeUnauthorized:
		e.SuggestedFix = "check the token configured for " + c.shown +
			" (server.token, or the token of its server.urls entry), and that it grants this operation"
	}
	return e
}

// transportError classifies a request that got no HTTP answer. Without a
// connection nothing answered at the endpoint: PREREQUISITE. Once a
// connection was up, the request may have reached dpkms and the failure
// (timeout, dropped connection) is TRANSIENT.
func (c *Client) transportError(ctx context.Context, err error, connected bool) error {
	// The transport's *url.Error quotes the request URL, which carries
	// whatever credential the endpoint URL embeds.
	err = config.RedactURLError(err)
	if errors.Is(ctx.Err(), context.Canceled) {
		return err
	}
	if tlsFailure(err) {
		e := output.WrapError(fmt.Errorf("dpkms at %s: TLS failed: %w", c.shown, err),
			output.CodePrerequisite, output.ExitPrerequisite)
		e.SuggestedFix = "check the URL scheme (http or https) and that the host's certificate is trusted"
		return e
	}
	if !connected || dialFailure(err) {
		e := output.WrapError(fmt.Errorf("dpkms at %s unreachable: %w", c.shown, err),
			output.CodePrerequisite, output.ExitPrerequisite)
		e.SuggestedFix = "start dpkms (`dpkms serve`) or check the host is reachable; " +
			"ctxt never falls back to another instance"
		return e
	}
	return output.WrapError(fmt.Errorf("request to dpkms at %s failed after connecting: %w", c.shown, err),
		output.CodeTransient, output.ExitTransient)
}

// dialFailure reports a failure while connecting: refused, unroutable or
// an unknown host. It covers transports that skip the httptrace hooks.
func dialFailure(err error) bool {
	var opErr *net.OpError
	var dnsErr *net.DNSError
	return (errors.As(err, &opErr) && opErr.Op == "dial") || errors.As(err, &dnsErr)
}

// tlsFailure reports a failed handshake or certificate check.
func tlsFailure(err error) bool {
	var verifyErr *tls.CertificateVerificationError
	var recordErr tls.RecordHeaderError
	var authorityErr x509.UnknownAuthorityError
	var hostErr x509.HostnameError
	var invalidErr x509.CertificateInvalidError
	return errors.As(err, &verifyErr) || errors.As(err, &recordErr) ||
		errors.As(err, &authorityErr) || errors.As(err, &hostErr) || errors.As(err, &invalidErr)
}
