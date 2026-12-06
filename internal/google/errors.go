package google

import (
	"context"
	"errors"
	"io"
	"net"
	"net/url"
	"strings"
	"syscall"

	"golang.org/x/oauth2"
)

// SignedOut starts the words for an expired sign-in (what waits for a new
// sign-in is found by it).
const SignedOut = "Google signed narada out of this account"

// IsAuthExpired: Google no longer accepts the account's sign-in (the
// refresh token expired or was revoked, or the access was refused as
// unauthenticated). Only signing in again helps; nothing to retry.
func IsAuthExpired(err error) bool {
	var re *oauth2.RetrieveError
	if errors.As(err, &re) {
		return re.ErrorCode == "invalid_grant" || re.ErrorCode == "unauthorized_client" || re.Response != nil && re.Response.StatusCode == 401
	}
	var e *APIError
	if errors.As(err, &e) {
		return e.Status == 401
	}
	return strings.Contains(err.Error(), "invalid_grant")
}

// IsRateLimit: Google said narada is going too fast (429, or 403 with a
// quota or rate-limit reason).
func IsRateLimit(err error) bool {
	var e *APIError
	if !errors.As(err, &e) {
		return false
	}
	return e.Status == 429 || strings.Contains(e.Message, "Quota exceeded") || strings.Contains(e.Message, "ateLimitExceeded") ||
		strings.Contains(e.Message, "Rate Limit Exceeded") || strings.Contains(e.Message, "Too many concurrent requests")
}

// IsTooBig: Google refused a call for carrying too much at once (too many
// ids, a request too large): the same work in smaller pieces may go.
func IsTooBig(err error) bool {
	var e *APIError
	if !errors.As(err, &e) {
		return false
	}
	if e.Status == 413 {
		return true
	}
	m := strings.ToLower(e.Message)
	return e.Status == 400 && (strings.Contains(m, "too many") || strings.Contains(m, "too large") ||
		strings.Contains(m, "exceeds") || strings.Contains(m, "maximum"))
}

// IsTransient: the error is a passing one (a rate limit, Google having a
// bad moment, the network down, a timeout), so the same call may well go
// through later. Anything else (a 4xx refusal, a bad sign-in) won't get
// better by trying again.
func IsTransient(err error) bool {
	if err == nil || IsAuthExpired(err) {
		return false
	}
	// Google's sign-in server having a bad moment while renewing the
	// access token
	var re *oauth2.RetrieveError
	if errors.As(err, &re) {
		if re.ErrorCode == "temporarily_unavailable" || re.ErrorCode == "server_error" {
			return true
		}
		if re.Response != nil && (re.Response.StatusCode >= 500 || re.Response.StatusCode == 429) {
			return true
		}
	}
	if IsRateLimit(err) {
		return true
	}
	var e *APIError
	if errors.As(err, &e) {
		return e.Status >= 500 || e.Status == 408
	}
	if errors.Is(err, context.Canceled) {
		return false // we stopped it; not Google's answer
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) ||
		errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ENETUNREACH) ||
		errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.ETIMEDOUT) || errors.Is(err, syscall.EPIPE) {
		return true
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return true
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return true
	}
	var op *net.OpError
	if errors.As(err, &op) {
		return true
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		// a token refresh that couldn't reach Google comes wrapped like this
		s := ue.Err.Error()
		return strings.Contains(s, "no such host") || strings.Contains(s, "connection") || strings.Contains(s, "timeout") ||
			strings.Contains(s, "Temporary failure")
	}
	s := err.Error()
	return strings.Contains(s, "Temporary failure in name resolution") || strings.Contains(s, "connection reset") ||
		strings.Contains(s, "Client.Timeout exceeded")
}

// Explain is an error in a few words for a person: why a change or a send
// waits or failed.
func Explain(err error) string {
	switch {
	case err == nil:
		return ""
	case IsRateLimit(err):
		return "Gmail asked narada to slow down"
	case IsAuthExpired(err):
		return SignedOut + ": run narada auth add <account>"
	}
	var e *APIError
	if errors.As(err, &e) {
		switch {
		case e.Status >= 500:
			return "Google had a problem on its side"
		case e.Status == 400 || e.Status == 404 || e.Status == 409 || e.Status == 413:
			return "Gmail refused it: " + e.Message
		}
		return e.Error()
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return "no internet (can't reach Google)"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "Google took too long to answer"
	}
	if IsTransient(err) {
		return "couldn't reach Google (" + err.Error() + ")"
	}
	return err.Error()
}
