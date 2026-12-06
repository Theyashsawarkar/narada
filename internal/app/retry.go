package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"github.com/Theyashsawarkar/narada/internal/google"
	"github.com/Theyashsawarkar/narada/internal/store"
)

// A send that fails for a passing reason (Gmail too busy, Google having a
// bad moment, no network) is not given up: it goes back in the outbox,
// still ◷, and goes again by itself, later after each miss. One that
// fails for good (a bad address, a refusal) fails at once with the reason.
// A try that may have reached Google before it failed is safe to repeat:
// a mail carries narada's own Message-ID, looked for in Sent first, and a
// chat message a request id, which Chat answers with the message it
// already made.

// signInWait is how long a send waits for a new sign-in before it fails
// (a message a week late may say the wrong thing).
var signInWait = 24 * time.Hour

// sendTries is how many tries a send gets (about two hours of them).
var sendTries = 8

// sendBackoff is the wait before try n+1 after n tries:
// 30 s, 1, 2, 5, 10, 20, 30 m, then every hour.
func sendBackoff(n int) time.Duration {
	steps := []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 20 * time.Minute, 30 * time.Minute}
	if n >= 1 && n-1 < len(steps) {
		return steps[n-1]
	}
	return time.Hour
}

// permanentError marks a failure that won't get better by trying again,
// whatever it looks like (a message that can't be built).
type permanentError struct{ error }

func (p permanentError) Unwrap() error { return p.error }

func permanent(err error) error {
	if err == nil {
		return nil
	}
	return permanentError{err}
}

// retryLater decides what a failed send does next: again (at at, saying
// why) or not. When it gives up, why is the reason to show ("" keeps the
// error as it is).
func (a *App) retryLater(_ context.Context, it store.OutboxItem, err error) (at time.Time, why string, again bool) {
	if google.IsAuthExpired(err) && it.Kind != "whatsapp" && time.Since(time.UnixMilli(max(it.Created, it.Out.ScheduledFor))) > signInWait {
		// waited a day: by now it may say the wrong thing; you decide
		return time.Time{}, a.explain(it.Account, err) + "; not sent after a day waiting (send it again if it still fits)", false
	}
	if google.IsAuthExpired(err) && it.Kind != "whatsapp" {
		// only signing in again helps: it waits for that (and goes the
		// moment it happens: SignedInOrOut), not counted as a try
		a.ForgetClient(it.Account)
		return time.Now().Add(30 * time.Minute), a.explain(it.Account, err) + "; it goes once you have", true
	}
	var p permanentError
	var apiErr *google.APIError
	passing := google.IsTransient(err) || !errors.As(err, &apiErr) // not Gmail's answer: can't be a refusal
	if errors.As(err, &p) || it.Kind == "whatsapp" || !passing {
		return time.Time{}, "", false // WhatsApp keeps its own retries (its receipts and acks)
	}
	tries := a.Store.OutboxAttempts(it.ID) + 1
	reason := google.Explain(err)
	if tries >= sendTries {
		return time.Time{}, fmt.Sprintf("gave up after %d tries: %s", tries, reason), false
	}
	at = time.Now().Add(sendBackoff(tries))
	if c, cerr := a.Client(it.Account); cerr == nil && google.IsRateLimit(err) {
		if _, until := c.Throttled(); until.After(at) {
			at = until
		}
	}
	what := "didn't go"
	if mayHaveGone(err) {
		what = "wasn't confirmed" // Gmail may have it: the next try checks first
	}
	return at, fmt.Sprintf("try %d %s (%s); trying again at %s", tries, what, reason, at.Format("15:04")), true
}

// newMessageID is a Message-ID for a mail from addr, unique to it.
func newMessageID(addr string) string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	domain := "narada.local"
	if i := strings.LastIndex(addr, "@"); i >= 0 && i < len(addr)-1 {
		domain = addr[i+1:]
	}
	return fmt.Sprintf("<narada.%d.%s@%s>", time.Now().UnixMilli(), hex.EncodeToString(b), domain)
}

// sendRequestID is a chat send's request id: the same for every try of it.
func sendRequestID(it store.OutboxItem) string {
	return fmt.Sprintf("narada-%d-%d", it.Created, it.ID)
}

// mayHaveGone: the try reached Google and failed after (a server error,
// no answer in time), so it may have taken effect; a rate limit or a
// network that never got there means it didn't.
func mayHaveGone(err error) bool {
	if google.IsRateLimit(err) {
		return false
	}
	var e *google.APIError
	if errors.As(err, &e) {
		return e.Status >= 500
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return false
	}
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "dial" {
		return false
	}
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF)
}
