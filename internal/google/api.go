package google

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Theyashsawarkar/narada/internal/chatfmt"
	"github.com/Theyashsawarkar/narada/internal/mime"
)

// Client calls Google's REST APIs for one account.
type Client struct {
	HTTP  *http.Client
	gmail string
	chat  string
	ppl   string
	quota *bucket
}

// Gmail allows 15,000 "quota units" a minute per user on paper
// (threads.get is 10, history.list 2, send 100), but a Cloud project can
// have less, and Google enforces it over short windows. narada starts at
// 40 a second with a burst of 200 and adapts: every rate-limit answer
// halves the rate (down to 2 a second, once per refusal) and pauses Gmail
// calls for the rest of Google's minute, for every narada of the account;
// ten seconds without one earn 1 unit a second back. It never needs tuning
// and never hammers a limit it has already hit.
type bucket struct {
	mu     sync.Mutex
	tokens float64
	last   time.Time
	rate   float64   // units a second now; 0 = not started (maxRate)
	calm   time.Time // since when no rate limit (the rate recovers from it)
	// normalWaiting counts your own calls waiting for their turn: while
	// any waits, background calls take nothing (a 100-unit send is never
	// starved by 10-unit downloads)
	normalWaiting int
	until         time.Time // no Gmail calls before this (after a rate limit)
	hits          int       // rate limits seen, for Throttled
	// shared, when set, is a small file every narada for this account
	// reads and writes: Google's "rest" holds for all of them, not just
	// the process that heard it
	shared  string
	sharedM time.Time // its mtime when last read
}

// readShared takes up a rest (and the rate) another narada wrote. Called
// with b.mu held.
func (b *bucket) readShared() {
	if b.shared == "" {
		return
	}
	st, err := os.Stat(b.shared)
	if err != nil || !st.ModTime().After(b.sharedM) {
		return
	}
	b.sharedM = st.ModTime()
	data, err := os.ReadFile(b.shared)
	if err != nil {
		return
	}
	var until int64
	var rate float64
	if _, err := fmt.Sscan(string(data), &until, &rate); err != nil {
		return
	}
	if u := time.UnixMilli(until); u.After(b.until) {
		b.until = u
		b.tokens = 0
	}
	if rate >= minRate && (b.rate == 0 || rate < b.rate) && time.Now().Before(time.UnixMilli(until).Add(10*time.Minute)) {
		b.rate = rate
		b.calm = time.UnixMilli(until) // it earns the rate back from the rest's end, as the one that heard it
	}
}

// writeShared tells the other naradas. Called with b.mu held.
func (b *bucket) writeShared() {
	if b.shared == "" {
		return
	}
	tmp := b.shared + ".new"
	if os.WriteFile(tmp, []byte(fmt.Sprintf("%d %g\n", b.until.UnixMilli(), b.rate)), 0o600) == nil && os.Rename(tmp, b.shared) == nil {
		if st, err := os.Stat(b.shared); err == nil {
			b.sharedM = st.ModTime()
		}
	}
}

// ReadPace reads a shared pace file (ShareQuota) without a client: until
// when Gmail rests (zero when it doesn't).
func ReadPace(path string) (until time.Time) {
	data, err := os.ReadFile(path)
	if err != nil {
		return time.Time{}
	}
	var ms int64
	var rate float64
	if _, err := fmt.Sscan(string(data), &ms, &rate); err != nil {
		return time.Time{}
	}
	return time.UnixMilli(ms)
}

// ShareQuota makes this client's Gmail pacing shared with every narada
// using the same file (one per account).
func (c *Client) ShareQuota(path string) {
	if c.quota != nil {
		c.quota.mu.Lock()
		c.quota.shared = path
		c.quota.mu.Unlock()
	}
}

var (
	maxRate    = 40.0
	minRate    = 2.0
	unitsBurst = 200.0
)

const (
	// limitPause is how long Gmail rests after a rate limit: Google's
	// window is a minute
	limitPause = 60 * time.Second
)

// SetPaceForTest sets the fastest pace and the burst (units a second,
// units), makes in-call retries wait a millisecond, and returns what puts
// them back: tests run against a fake that
// has no limit to protect.
func SetPaceForTest(rate, burst float64) (restore func()) {
	r, b, rb := maxRate, unitsBurst, retryBase
	maxRate, unitsBurst, retryBase = rate, burst, time.Millisecond
	return func() { maxRate, unitsBurst, retryBase = r, b, rb }
}

// retryBase is the first in-call retry's wait (tests shorten it).
var retryBase = time.Second

// RateLimitPause is limitPause; tests shorten it.
var RateLimitPause = limitPause

// lowReserve is what a low-priority call (a catch-up download) leaves in
// the bucket: your own changes and sends never wait behind a catch-up in
// the same process. Each narada has its own bucket (only the rest after a
// rate limit and the rate are shared), so the daemon's catch-up can still
// take quota a screen's change wanted: a little latency, never a loss.
const lowReserve = 60.0

type lowKey struct{}

// LowPriority marks calls made with ctx as background work (catch-up
// downloads): they leave room in Gmail's pace for what you do.
func LowPriority(ctx context.Context) context.Context { return context.WithValue(ctx, lowKey{}, true) }

func lowPriority(ctx context.Context) bool { v, _ := ctx.Value(lowKey{}).(bool); return v }

func (b *bucket) take(ctx context.Context, n float64, low bool) error {
	need := n
	if low {
		need = n + min(lowReserve, unitsBurst/2)
	}
	waiting := false
	defer func() {
		if waiting {
			b.mu.Lock()
			b.normalWaiting--
			b.mu.Unlock()
		}
	}()
	for {
		b.mu.Lock()
		if !low && !waiting {
			b.normalWaiting++
			waiting = true
		}
		b.readShared()
		now := time.Now()
		if b.rate == 0 {
			b.rate = maxRate
		}
		if b.last.IsZero() {
			b.tokens, b.last = unitsBurst, now
		}
		var wait time.Duration
		if now.Before(b.until) {
			wait = b.until.Sub(now)
			b.last = b.until // nothing accrues while paused
		} else {
			b.recover(now)
			b.tokens = min(unitsBurst, b.tokens+now.Sub(b.last).Seconds()*b.rate)
			b.last = now
			if b.tokens >= need && !(low && b.normalWaiting > 0) {
				b.tokens -= n
				b.mu.Unlock()
				return nil
			}
			wait = time.Duration((need - b.tokens) / b.rate * float64(time.Second))
			if low && b.normalWaiting > 0 {
				wait = max(wait, 50*time.Millisecond) // look again once yours went
			}
		}
		b.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}

// limited is told that Google said "too fast": halve the rate, empty the
// bucket and rest for Google's window.
func (b *bucket) limited(retryAfter time.Duration) {
	b.mu.Lock()
	defer b.mu.Unlock()
	// read, decide and write as one step for every narada at once: two
	// processes hearing "too fast" together halve the rate once
	if b.shared != "" {
		if f, err := os.OpenFile(b.shared+".lock", os.O_CREATE|os.O_RDWR, 0o600); err == nil {
			if syscall.Flock(int(f.Fd()), syscall.LOCK_EX) == nil {
				defer func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN); f.Close() }()
			} else {
				f.Close()
			}
		}
		b.sharedM = time.Time{} // read it whatever its time says
	}
	b.readShared() // another narada may have started this rest already
	if b.rate == 0 {
		b.rate = maxRate
	}
	if time.Now().After(b.until) {
		// once per rest: calls already on their way when Google said
		// "too fast" answer the same, and don't halve it again
		b.rate = max(minRate, b.rate/2)
		b.hits++
	}
	b.tokens = 0
	rest := max(RateLimitPause, retryAfter)
	if u := time.Now().Add(rest); u.After(b.until) {
		b.until = u
	}
	b.last = b.until // no burst saved up over the rest
	b.calm = b.until
	b.writeShared()
}

// recover earns the rate back with time: 1 unit a second more for every
// 10 seconds without a rate limit, up to full speed. Called with b.mu held.
func (b *bucket) recover(now time.Time) {
	if b.calm.IsZero() || b.rate >= maxRate {
		b.calm = now
		return
	}
	if steps := now.Sub(b.calm) / recoverStep; steps > 0 {
		b.rate = min(maxRate, b.rate+float64(steps))
		b.calm = b.calm.Add(steps * recoverStep)
	}
}

// recoverStep is how long without a rate limit earns 1 unit a second.
var recoverStep = 10 * time.Second

// Throttled says how hard narada is holding back on Gmail: the rate it
// allows itself (units a second; 40 is full speed) and until when it
// rests after Google's last rate limit.
func (c *Client) Throttled() (rate float64, until time.Time) {
	if c.quota == nil {
		return maxRate, time.Time{}
	}
	c.quota.mu.Lock()
	defer c.quota.mu.Unlock()
	c.quota.readShared()
	r := c.quota.rate
	if r == 0 {
		r = maxRate
	}
	return r, c.quota.until
}

// gmailCost is Gmail's quota cost of a call (from its usage limits page).
func gmailCost(method, u string) float64 {
	switch {
	case strings.Contains(u, "/messages/send") || strings.Contains(u, "/drafts/send"):
		return 100
	case strings.Contains(u, "/batchModify"):
		return 50
	case strings.Contains(u, "/history"):
		return 2
	case strings.Contains(u, "/profile") || strings.Contains(u, "/labels"):
		return 1
	}
	return 10
}

func NewClient(h *http.Client) *Client {
	if f := strings.TrimRight(FakeURL(), "/"); f != "" {
		return &Client{HTTP: h, gmail: f + "/gmail/v1", chat: f + "/chat/v1", ppl: f + "/people/v1", quota: &bucket{}}
	}
	return &Client{HTTP: h, gmail: "https://gmail.googleapis.com/gmail/v1", chat: "https://chat.googleapis.com/v1", ppl: "https://people.googleapis.com/v1", quota: &bucket{}}
}

// APIError is a non-2xx answer.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	switch {
	case strings.Contains(e.Message, "Chat app not found"):
		return "Google Chat isn't set up in your Cloud project: open Google Chat API → Configuration, fill in an app name, avatar URL and description, save, and wait a few minutes"
	case strings.Contains(e.Message, "Quota exceeded") || strings.Contains(e.Message, "ateLimitExceeded"):
		return "Gmail asked narada to slow down; it goes on by itself"
	case strings.Contains(e.Message, "has not been used in project") || strings.Contains(e.Message, "is disabled"):
		api := "an API"
		for _, n := range []string{"Gmail API", "People API", "Google Chat API"} {
			if strings.Contains(e.Message, n) {
				api = "the " + n
			}
		}
		return "Enable " + api + " in your Cloud project (APIs & Services → Library), then wait a few minutes"
	}
	switch e.Status {
	case 401:
		return SignedOut + " (" + e.Message + "): run narada auth add"
	case 403:
		return "Google said no: " + e.Message
	}
	return fmt.Sprintf("Google API %d: %s", e.Status, e.Message)
}

// IsChatAppMissing: the Cloud project has no Chat app configured, so Chat
// refuses the calls that change things (read state, sending).
func IsChatAppMissing(err error) bool {
	e, ok := err.(*APIError)
	return ok && strings.Contains(e.Message, "Chat app not found")
}

func IsNotFound(err error) bool {
	e, ok := err.(*APIError)
	return ok && e.Status == 404
}

func (c *Client) do(ctx context.Context, method, u string, body, out any) error {
	var payload []byte
	ctype := ""
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload, ctype = b, "application/json"
	}
	data, err := c.raw(ctx, method, u, ctype, payload)
	if err != nil {
		return err
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

// raw sends payload (nil for none) and returns the response body, with
// Gmail's quota pacing and retries on rate limits and server errors.
func (c *Client) raw(ctx context.Context, method, u, ctype string, payload []byte) ([]byte, error) {
	gmail := c.quota != nil && (strings.HasPrefix(u, c.gmail) || strings.Contains(u, "/upload/gmail/"))
	outer := ctx
	for attempt := 0; ; attempt++ {
		// every attempt costs quota, a retry too; waiting for its turn
		// isn't part of the call's time
		if gmail {
			if err := c.quota.take(outer, gmailCost(method, u), lowPriority(outer)); err != nil {
				return nil, err
			}
		}
		ctx := outer
		if _, ok := outer.Deadline(); !ok {
			// every call ends some time: 2 minutes, plus a second for
			// every 50 kB it sends (a slow link still gets a big upload
			// through)
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(outer, 2*time.Minute+time.Duration(len(payload)/50_000)*time.Second)
			defer cancel()
		}
		var rd io.Reader
		if payload != nil {
			rd = bytes.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(ctx, method, u, rd)
		if err != nil {
			return nil, err
		}
		if ctype != "" {
			req.Header.Set("Content-Type", ctype)
		}
		t0 := time.Now()
		resp, err := c.HTTP.Do(req)
		if debugHTTP {
			code := 0
			if resp != nil {
				code = resp.StatusCode
			}
			fmt.Fprintf(os.Stderr, "narada http: %s %s %d %v\n", method, strings.SplitN(u, "?", 2)[0], code, time.Since(t0).Round(time.Millisecond))
			if resp != nil && resp.StatusCode/100 != 2 {
				peek, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
				resp.Body = io.NopCloser(io.MultiReader(bytes.NewReader(peek), resp.Body))
				fmt.Fprintf(os.Stderr, "narada http: Retry-After=%q body: %s\n", resp.Header.Get("Retry-After"), bytes.TrimSpace(peek))
			}
		}
		if err != nil {
			return nil, err
		}
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
		resp.Body.Close()
		limited := resp.StatusCode == 429 || resp.StatusCode == 403 && bytes.Contains(data, []byte("ateLimitExceeded")) ||
			resp.StatusCode == 403 && bytes.Contains(data, []byte("Quota exceeded"))
		var retryAfter time.Duration
		if ra, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && ra > 0 {
			retryAfter = time.Duration(ra) * time.Second
		}
		if gmail {
			if limited {
				// the next take waits out Google's window; this call
				// returns the refusal (its caller's queue tries again)
				c.quota.limited(retryAfter)
			}
		}
		// a moment's hiccup is retried here, twice, quickly (1 s, 2 s);
		// anything longer is the callers' queues' business (the sync's
		// pending threads, the change queue, the outbox), so no call holds
		// the screen or a sync for long. Chat (no quota pacing) backs off
		// here on its rate limits too.
		if (limited || resp.StatusCode >= 500 && safeToRepeat(method, u)) && attempt < 2 && !(limited && gmail) {
			wait := retryBase << attempt
			if limited {
				wait = 4 * retryBase << attempt
			}
			if retryAfter > 0 {
				wait = retryAfter
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(wait):
			}
			continue
		}
		if resp.StatusCode/100 != 2 {
			var e struct {
				Error struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			_ = json.Unmarshal(data, &e)
			msg := e.Error.Message
			if msg == "" {
				msg = strings.TrimSpace(string(data))
			}
			return nil, &APIError{Status: resp.StatusCode, Message: msg}
		}
		return data, nil
	}
}

// safeToRepeat: a call that does the same thing however often it is
// made, so a 5xx (which may come after Google did it) can be retried
// here. A send, a post without a request id, a new draft or an upload
// can't: the outbox retries those, after checking they didn't go.
func safeToRepeat(method, u string) bool {
	switch method {
	case "GET", "PUT", "DELETE", "HEAD":
		return true
	}
	for _, s := range []string{"/modify", "/batchModify", "/trash", "/untrash", "requestId="} {
		if strings.Contains(u, s) {
			return true
		}
	}
	return false
}

// NARADA_DEBUG_HTTP=1 logs every request (method, URL without the query,
// time) to stderr: for counting what a sync costs.
var debugHTTP = os.Getenv("NARADA_DEBUG_HTTP") != ""

// root is the API host the client talks to ("https://gmail.googleapis.com"
// or the fake's address), for the upload endpoints.
func root(base, suffix string) string { return strings.TrimSuffix(base, suffix) }

// ------------------------------------------------------------------ gmail

type GmailMessage struct {
	ID           string    `json:"id"`
	ThreadID     string    `json:"threadId"`
	LabelIDs     []string  `json:"labelIds"`
	Snippet      string    `json:"snippet"`
	HistoryID    string    `json:"historyId"`
	InternalDate string    `json:"internalDate"`
	Payload      mime.Part `json:"payload"`
}

type GmailThread struct {
	ID        string         `json:"id"`
	Snippet   string         `json:"snippet"`
	HistoryID string         `json:"historyId"`
	Messages  []GmailMessage `json:"messages"`
}

func (c *Client) Profile(ctx context.Context) (email, historyID string, err error) {
	var p struct {
		EmailAddress string `json:"emailAddress"`
		HistoryID    string `json:"historyId"`
	}
	err = c.do(ctx, "GET", c.gmail+"/users/me/profile", nil, &p)
	return p.EmailAddress, p.HistoryID, err
}

// Signature is the default send-as address's Gmail signature (HTML).
func (c *Client) Signature(ctx context.Context) (string, error) {
	var r struct {
		SendAs []struct {
			IsDefault bool   `json:"isDefault"`
			Signature string `json:"signature"`
		} `json:"sendAs"`
	}
	if err := c.do(ctx, "GET", c.gmail+"/users/me/settings/sendAs", nil, &r); err != nil {
		return "", err
	}
	for _, s := range r.SendAs {
		if s.IsDefault {
			return s.Signature, nil
		}
	}
	return "", nil
}

// SenderName is the display name of the default send-as address (Gmail's
// "Send mail as" setting), "" when none is set.
func (c *Client) SenderName(ctx context.Context) (string, error) {
	var r struct {
		SendAs []struct {
			IsDefault   bool   `json:"isDefault"`
			DisplayName string `json:"displayName"`
		} `json:"sendAs"`
	}
	if err := c.do(ctx, "GET", c.gmail+"/users/me/settings/sendAs", nil, &r); err != nil {
		return "", err
	}
	for _, s := range r.SendAs {
		if s.IsDefault && s.DisplayName != "" {
			return s.DisplayName, nil
		}
	}
	// none set (Gmail then signs with your Google name): ask People for it;
	// the sign-in's "profile" scope covers it, and without it there's no name
	var p struct {
		Names []struct {
			DisplayName string `json:"displayName"`
			Metadata    struct {
				Primary bool `json:"primary"`
			} `json:"metadata"`
		} `json:"names"`
	}
	if err := c.do(ctx, "GET", c.ppl+"/people/me?personFields=names", nil, &p); err != nil {
		return "", nil
	}
	for _, n := range p.Names {
		if n.Metadata.Primary {
			return n.DisplayName, nil
		}
	}
	if len(p.Names) > 0 {
		return p.Names[0].DisplayName, nil
	}
	return "", nil
}

// ThreadsTotal is how many threads the mailbox holds.
func (c *Client) ThreadsTotal(ctx context.Context) (int, error) {
	var p struct {
		ThreadsTotal int `json:"threadsTotal"`
	}
	err := c.do(ctx, "GET", c.gmail+"/users/me/profile", nil, &p)
	return p.ThreadsTotal, err
}

// ThreadsPage returns one page of thread ids (newest first) and the token
// for the next ("" at the end).
func (c *Client) ThreadsPage(ctx context.Context, q, page string, max int, labels ...string) ([]string, string, error) {
	v := url.Values{"maxResults": {fmt.Sprint(max)}}
	if q != "" {
		v.Set("q", q)
	}
	for _, l := range labels {
		v.Add("labelIds", l)
	}
	if page != "" {
		v.Set("pageToken", page)
	}
	var r struct {
		Threads []struct {
			ID string `json:"id"`
		} `json:"threads"`
		NextPageToken string `json:"nextPageToken"`
	}
	if err := c.do(ctx, "GET", c.gmail+"/users/me/threads?"+v.Encode(), nil, &r); err != nil {
		return nil, "", err
	}
	var ids []string
	for _, t := range r.Threads {
		ids = append(ids, t.ID)
	}
	return ids, r.NextPageToken, nil
}

// ListThreads returns thread ids matching a Gmail search, newest first,
// up to max.
func (c *Client) ListThreads(ctx context.Context, q string, labels []string, max int) ([]string, error) {
	var ids []string
	page := ""
	for len(ids) < max {
		v := url.Values{"maxResults": {fmt.Sprint(min(500, max-len(ids)))}}
		if q != "" {
			v.Set("q", q)
		}
		for _, l := range labels {
			v.Add("labelIds", l)
		}
		if page != "" {
			v.Set("pageToken", page)
		}
		var r struct {
			Threads []struct {
				ID string `json:"id"`
			} `json:"threads"`
			NextPageToken string `json:"nextPageToken"`
		}
		if err := c.do(ctx, "GET", c.gmail+"/users/me/threads?"+v.Encode(), nil, &r); err != nil {
			return nil, err
		}
		for _, t := range r.Threads {
			ids = append(ids, t.ID)
		}
		if r.NextPageToken == "" {
			break
		}
		page = r.NextPageToken
	}
	return ids, nil
}

// SentWithID finds a message by its Message-ID header (a send narada
// made): its id, or "" when Gmail has none.
func (c *Client) SentWithID(ctx context.Context, messageID string) (string, error) {
	v := url.Values{"q": {"rfc822msgid:" + strings.Trim(messageID, "<>")}, "maxResults": {"1"}, "includeSpamTrash": {"true"}}
	var r struct {
		Messages []struct {
			ID string `json:"id"`
		} `json:"messages"`
	}
	if err := c.do(ctx, "GET", c.gmail+"/users/me/messages?"+v.Encode(), nil, &r); err != nil {
		return "", err
	}
	if len(r.Messages) == 0 {
		return "", nil
	}
	return r.Messages[0].ID, nil
}

func (c *Client) GetThread(ctx context.Context, id string) (GmailThread, error) {
	var t GmailThread
	err := c.do(ctx, "GET", c.gmail+"/users/me/threads/"+url.PathEscape(id)+"?format=full", nil, &t)
	return t, err
}

// History returns the threads touched since historyID and the new
// history id. A 404 means the id is too old: sync from scratch.
func (c *Client) History(ctx context.Context, historyID string) (threads []string, newID string, err error) {
	ch, newID, err := c.Changes(ctx, historyID)
	if err != nil {
		return nil, "", err
	}
	seen := map[string]bool{}
	for _, id := range ch.Threads {
		if !seen[id] {
			seen[id] = true
			threads = append(threads, id)
		}
	}
	for _, l := range ch.Labels {
		if !seen[l.ThreadID] {
			seen[l.ThreadID] = true
			threads = append(threads, l.ThreadID)
		}
	}
	return threads, newID, nil
}

// LabelChange is a change Gmail's feed reports as labels only: a message
// got or lost labels, nothing else (narada can apply it without
// downloading the thread).
type LabelChange struct {
	MsgID, ThreadID string
	Add, Remove     []string
	// HistoryID is the change's place in Gmail's feed (its version)
	HistoryID int64
}

// Changes is what Gmail's change feed says happened since a history id:
// threads with messages added or deleted (or changed in a way it doesn't
// say: to download), and label changes, in order.
type Changes struct {
	Threads []string
	Labels  []LabelChange
	// Deleted: threads that lost messages (their copy here is stale,
	// whatever version it carries)
	Deleted []string
}

// Changes reads Gmail's change feed since historyID. A 404 means the id
// is too old: sync from scratch.
func (c *Client) Changes(ctx context.Context, historyID string) (ch Changes, newID string, err error) {
	page := ""
	newID = historyID
	type msg struct {
		ID       string `json:"id"`
		ThreadID string `json:"threadId"`
	}
	type labelled struct {
		Message  msg      `json:"message"`
		LabelIDs []string `json:"labelIds"`
	}
	for {
		v := url.Values{"startHistoryId": {historyID}, "maxResults": {"500"}}
		if page != "" {
			v.Set("pageToken", page)
		}
		var r struct {
			History []struct {
				ID              string                  `json:"id"`
				Messages        []msg                   `json:"messages"`
				MessagesAdded   []struct{ Message msg } `json:"messagesAdded"`
				MessagesDeleted []struct{ Message msg } `json:"messagesDeleted"`
				LabelsAdded     []labelled              `json:"labelsAdded"`
				LabelsRemoved   []labelled              `json:"labelsRemoved"`
			} `json:"history"`
			HistoryID     string `json:"historyId"`
			NextPageToken string `json:"nextPageToken"`
		}
		if err := c.do(ctx, "GET", c.gmail+"/users/me/history?"+v.Encode(), nil, &r); err != nil {
			return Changes{}, "", err
		}
		for _, h := range r.History {
			typed := len(h.MessagesAdded)+len(h.MessagesDeleted)+len(h.LabelsAdded)+len(h.LabelsRemoved) > 0
			if !typed {
				for _, m := range h.Messages { // a record of no known kind: download
					ch.Threads = append(ch.Threads, m.ThreadID)
				}
				continue
			}
			for _, m := range h.MessagesAdded {
				ch.Threads = append(ch.Threads, m.Message.ThreadID)
			}
			for _, m := range h.MessagesDeleted {
				ch.Threads = append(ch.Threads, m.Message.ThreadID)
				ch.Deleted = append(ch.Deleted, m.Message.ThreadID)
			}
			hid, _ := strconv.ParseInt(h.ID, 10, 64)
			for _, l := range h.LabelsAdded {
				ch.Labels = append(ch.Labels, LabelChange{MsgID: l.Message.ID, ThreadID: l.Message.ThreadID, Add: l.LabelIDs, HistoryID: hid})
			}
			for _, l := range h.LabelsRemoved {
				ch.Labels = append(ch.Labels, LabelChange{MsgID: l.Message.ID, ThreadID: l.Message.ThreadID, Remove: l.LabelIDs, HistoryID: hid})
			}
		}
		if r.HistoryID != "" {
			newID = r.HistoryID
		}
		if r.NextPageToken == "" {
			return ch, newID, nil
		}
		page = r.NextPageToken
	}
}

func (c *Client) ModifyThread(ctx context.Context, id string, add, remove []string) error {
	_, err := c.ModifyThreadV(ctx, id, add, remove)
	return err
}

// threadVersion is the historyId of the thread Gmail answers a change of
// it with: the change's own place in the feed (0 when it doesn't say).
func threadVersion(r struct {
	HistoryID string `json:"historyId"`
}) int64 {
	v, _ := strconv.ParseInt(r.HistoryID, 10, 64)
	return v
}

// ModifyThreadV is ModifyThread that also returns the thread's version
// right after the change.
func (c *Client) ModifyThreadV(ctx context.Context, id string, add, remove []string) (int64, error) {
	body := map[string][]string{"addLabelIds": add, "removeLabelIds": remove}
	var r struct {
		HistoryID string `json:"historyId"`
	}
	err := c.do(ctx, "POST", c.gmail+"/users/me/threads/"+url.PathEscape(id)+"/modify", body, &r)
	return threadVersion(r), err
}

// BatchModify changes labels on up to 1,000 messages in one call (50
// quota units, against 10 for each thread one by one).
func (c *Client) BatchModify(ctx context.Context, msgIDs, add, remove []string) error {
	body := map[string][]string{"ids": msgIDs, "addLabelIds": add, "removeLabelIds": remove}
	return c.do(ctx, "POST", c.gmail+"/users/me/messages/batchModify", body, nil)
}

func (c *Client) TrashThread(ctx context.Context, id string) error {
	_, err := c.TrashThreadV(ctx, id, true)
	return err
}

func (c *Client) UntrashThread(ctx context.Context, id string) error {
	_, err := c.TrashThreadV(ctx, id, false)
	return err
}

// TrashThreadV moves a thread to the bin (trash) or out of it, and returns
// its version right after.
func (c *Client) TrashThreadV(ctx context.Context, id string, trash bool) (int64, error) {
	what := "/untrash"
	if trash {
		what = "/trash"
	}
	var r struct {
		HistoryID string `json:"historyId"`
	}
	err := c.do(ctx, "POST", c.gmail+"/users/me/threads/"+url.PathEscape(id)+what, nil, &r)
	return threadVersion(r), err
}

// Send sends a raw message (from mime.Build), in a thread when threadID
// is set. Returns the new message's id.
func (c *Client) Send(ctx context.Context, raw, threadID string) (string, error) {
	if len(raw) > 4<<20 {
		return c.sendUpload(ctx, raw, threadID)
	}
	body := map[string]string{"raw": raw}
	if threadID != "" {
		body["threadId"] = threadID
	}
	var r struct {
		ID string `json:"id"`
	}
	err := c.do(ctx, "POST", c.gmail+"/users/me/messages/send", body, &r)
	return r.ID, err
}

// sendUpload sends a message too big for a JSON body (Gmail takes up to
// 35 MB this way): a multipart/related upload of the metadata and the
// RFC 822 message.
func (c *Client) sendUpload(ctx context.Context, raw, threadID string) (string, error) {
	msg, err := base64.URLEncoding.DecodeString(raw)
	if err != nil {
		return "", err
	}
	meta, _ := json.Marshal(map[string]string{"threadId": threadID})
	if threadID == "" {
		meta = []byte("{}")
	}
	const boundary = "narada-upload-boundary"
	var b bytes.Buffer
	b.WriteString("--" + boundary + "\r\nContent-Type: application/json; charset=UTF-8\r\n\r\n")
	b.Write(meta)
	b.WriteString("\r\n--" + boundary + "\r\nContent-Type: message/rfc822\r\n\r\n")
	b.Write(msg)
	b.WriteString("\r\n--" + boundary + "--\r\n")
	u := root(c.gmail, "/gmail/v1") + "/upload/gmail/v1/users/me/messages/send?uploadType=multipart"
	data, err := c.raw(ctx, "POST", u, "multipart/related; boundary="+boundary, b.Bytes())
	if err != nil {
		return "", err
	}
	var r struct {
		ID string `json:"id"`
	}
	err = json.Unmarshal(data, &r)
	return r.ID, err
}

// GetMessage fetches one message in full (to find an attachment's part).
func (c *Client) GetMessage(ctx context.Context, id string) (GmailMessage, error) {
	var m GmailMessage
	err := c.do(ctx, "GET", c.gmail+"/users/me/messages/"+url.PathEscape(id)+"?format=full", nil, &m)
	return m, err
}

// AttachmentData downloads one attachment of a message.
func (c *Client) AttachmentData(ctx context.Context, msgID, attID string) ([]byte, error) {
	var r struct {
		Data string `json:"data"`
	}
	if err := c.do(ctx, "GET", c.gmail+"/users/me/messages/"+url.PathEscape(msgID)+"/attachments/"+url.PathEscape(attID), nil, &r); err != nil {
		return nil, err
	}
	return decodeB64(r.Data)
}

func decodeB64(s string) ([]byte, error) {
	s = strings.TrimRight(s, "=")
	if b, err := base64.RawURLEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.RawStdEncoding.DecodeString(s)
}

// CreateDraft saves a Gmail draft (visible in Gmail everywhere).
func (c *Client) CreateDraft(ctx context.Context, raw, threadID string) (string, error) {
	msg := map[string]string{"raw": raw}
	if threadID != "" {
		msg["threadId"] = threadID
	}
	var r struct {
		ID string `json:"id"`
	}
	err := c.do(ctx, "POST", c.gmail+"/users/me/drafts", map[string]any{"message": msg}, &r)
	return r.ID, err
}

func (c *Client) UpdateDraft(ctx context.Context, id, raw, threadID string) error {
	msg := map[string]string{"raw": raw}
	if threadID != "" {
		msg["threadId"] = threadID
	}
	return c.do(ctx, "PUT", c.gmail+"/users/me/drafts/"+url.PathEscape(id), map[string]any{"id": id, "message": msg}, nil)
}

func (c *Client) DeleteDraft(ctx context.Context, id string) error {
	return c.do(ctx, "DELETE", c.gmail+"/users/me/drafts/"+url.PathEscape(id), nil, nil)
}

type GmailLabel struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

func (c *Client) Labels(ctx context.Context) ([]GmailLabel, error) {
	var r struct {
		Labels []GmailLabel `json:"labels"`
	}
	err := c.do(ctx, "GET", c.gmail+"/users/me/labels", nil, &r)
	return r.Labels, err
}

// ------------------------------------------------------------------- chat

type ChatSpace struct {
	Name             string `json:"name"`
	DisplayName      string `json:"displayName"`
	SpaceType        string `json:"spaceType"`
	LastActiveTime   string `json:"lastActiveTime"`
	SingleUserBotDM  bool   `json:"singleUserBotDm"`
	SpaceThreadState string `json:"spaceThreadingState"`
	MembershipCount  struct {
		People int `json:"joinedDirectHumanUserCount"`
	} `json:"membershipCount"`
}

func (c *Client) Spaces(ctx context.Context) ([]ChatSpace, error) {
	var all []ChatSpace
	page := ""
	for {
		v := url.Values{"pageSize": {"1000"}}
		if page != "" {
			v.Set("pageToken", page)
		}
		var r struct {
			Spaces        []ChatSpace `json:"spaces"`
			NextPageToken string      `json:"nextPageToken"`
		}
		if err := c.do(ctx, "GET", c.chat+"/spaces?"+v.Encode(), nil, &r); err != nil {
			return nil, err
		}
		all = append(all, r.Spaces...)
		if r.NextPageToken == "" {
			return all, nil
		}
		page = r.NextPageToken
	}
}

type ChatMsg struct {
	Name string `json:"name"`
	Text string `json:"text"`
	// the text with its formatting, as Markdown (Text has lost it)
	FormattedText string `json:"formattedText"`
	Annotations   []struct {
		Type        string `json:"type"`
		StartIndex  int    `json:"startIndex"`
		Length      int    `json:"length"`
		UserMention *struct {
			User struct {
				Name string `json:"name"`
			} `json:"user"`
		} `json:"userMention"`
	} `json:"annotations"`
	CreateTime string `json:"createTime"`
	Sender     struct {
		Name        string `json:"name"`
		DisplayName string `json:"displayName"`
		Type        string `json:"type"`
	} `json:"sender"`
	Thread struct {
		Name string `json:"name"`
	} `json:"thread"`
	Attachment []ChatAttachment  `json:"attachment"`
	CardsV2    []json.RawMessage `json:"cardsV2"`
	// a reply that quotes another message
	QuotedMessageMetadata *struct {
		Name           string `json:"name"`
		LastUpdateTime string `json:"lastUpdateTime"`
	} `json:"quotedMessageMetadata,omitempty"`
	LastUpdateTime string `json:"lastUpdateTime,omitempty"`
	// emoji reactions, summed per emoji
	EmojiReactionSummaries []struct {
		Emoji struct {
			Unicode string `json:"unicode"`
		} `json:"emoji"`
		ReactionCount int `json:"reactionCount"`
	} `json:"emojiReactionSummaries,omitempty"`
}

// OlderMessages returns up to max messages created before t, oldest first.
func (c *Client) OlderMessages(ctx context.Context, space string, before time.Time, max int) ([]ChatMsg, error) {
	v := url.Values{"pageSize": {fmt.Sprint(min(1000, max))}, "orderBy": {"createTime desc"},
		"filter": {fmt.Sprintf(`createTime < "%s"`, before.UTC().Format(time.RFC3339Nano))}}
	var r struct {
		Messages []ChatMsg `json:"messages"`
	}
	if err := c.do(ctx, "GET", c.chat+"/"+space+"/messages?"+v.Encode(), nil, &r); err != nil {
		return nil, err
	}
	out := r.Messages
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

// React adds an emoji reaction to a message.
func (c *Client) React(ctx context.Context, msg, emoji string) error {
	return c.do(ctx, "POST", c.chat+"/"+escapePath(msg)+"/reactions", map[string]any{"emoji": map[string]string{"unicode": emoji}}, nil)
}

// MyReactions lists your reactions on a message: emoji → reaction name.
func (c *Client) MyReactions(ctx context.Context, msg, me string) (map[string]string, error) {
	v := url.Values{"filter": {fmt.Sprintf(`user.name = "%s"`, me)}, "pageSize": {"100"}}
	var r struct {
		Reactions []struct {
			Name  string `json:"name"`
			Emoji struct {
				Unicode string `json:"unicode"`
			} `json:"emoji"`
		} `json:"reactions"`
	}
	if err := c.do(ctx, "GET", c.chat+"/"+escapePath(msg)+"/reactions?"+v.Encode(), nil, &r); err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, x := range r.Reactions {
		out[x.Emoji.Unicode] = x.Name
	}
	return out, nil
}

// DeleteReaction removes one of your reactions.
func (c *Client) DeleteReaction(ctx context.Context, name string) error {
	return c.do(ctx, "DELETE", c.chat+"/"+escapePath(name), nil, nil)
}

// EditMessage changes the text of a message you sent.
func (c *Client) EditMessage(ctx context.Context, msg, text string) error {
	return c.do(ctx, "PATCH", c.chat+"/"+escapePath(msg)+"?updateMask=text", map[string]string{"text": chatfmt.ForSend(text), "markupSyntax": chatMarkup}, nil)
}

// DeleteMessage deletes a message you sent.
func (c *Client) DeleteMessage(ctx context.Context, msg string) error {
	return c.do(ctx, "DELETE", c.chat+"/"+escapePath(msg), nil, nil)
}

// GetChatMessage fetches one message (for its last update time, which a
// quote needs).
func (c *Client) GetChatMessage(ctx context.Context, name string) (ChatMsg, error) {
	var m ChatMsg
	err := c.do(ctx, "GET", c.chat+"/"+escapePath(name), nil, &m)
	return m, err
}

// ChatAttachment is a file in a chat message: uploaded to Chat (a data
// ref, downloadable here) or a Drive file (opened in the browser).
type ChatAttachment struct {
	Name              string `json:"name,omitempty"`
	ContentName       string `json:"contentName"`
	ContentType       string `json:"contentType"`
	Source            string `json:"source,omitempty"`
	AttachmentDataRef *struct {
		ResourceName string `json:"resourceName"`
	} `json:"attachmentDataRef,omitempty"`
	DriveDataRef *struct {
		DriveFileID string `json:"driveFileId"`
	} `json:"driveDataRef,omitempty"`
	DownloadURI string `json:"downloadUri,omitempty"`
}

// Display is the message's text, or what it holds when it has none.
func (m ChatMsg) Display() string {
	t := m.Text
	for _, a := range m.Attachment {
		if t != "" {
			t += "\n"
		}
		t += "📎 " + a.ContentName
	}
	if t == "" && len(m.CardsV2) > 0 {
		t = "▤ a card (open it in Chat with b)"
	}
	if t == "" {
		t = "(a message with no text)"
	}
	return t
}

// Messages lists a space's messages created after `after` (zero: the
// newest `max`), oldest first.
func (c *Client) Messages(ctx context.Context, space string, after time.Time, max int) ([]ChatMsg, error) {
	v := url.Values{"pageSize": {fmt.Sprint(min(1000, max))}, "orderBy": {"createTime desc"}}
	if !after.IsZero() {
		v.Set("filter", fmt.Sprintf(`createTime > "%s"`, after.UTC().Format(time.RFC3339Nano)))
	}
	var r struct {
		Messages []ChatMsg `json:"messages"`
	}
	if err := c.do(ctx, "GET", c.chat+"/"+space+"/messages?"+v.Encode(), nil, &r); err != nil {
		return nil, err
	}
	out := r.Messages
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

// PostMessage sends text to a space; thread (a thread name) replies in it.
// FindDM finds your direct message with a person: users/{id} or, signed in
// as yourself, users/{email}. A 404 means there is none yet.
func (c *Client) FindDM(ctx context.Context, user string) (ChatSpace, error) {
	var sp ChatSpace
	err := c.do(ctx, "GET", c.chat+"/spaces:findDirectMessage?name="+url.QueryEscape(user), nil, &sp)
	return sp, err
}

// StartConversation creates a DM with one person, or a group chat with
// several (users/{id} or users/{email}).
func (c *Client) StartConversation(ctx context.Context, users []string, name string) (ChatSpace, error) {
	typ := "DIRECT_MESSAGE"
	if len(users) > 1 {
		typ = "GROUP_CHAT"
	}
	space := map[string]string{"spaceType": typ}
	if name != "" && len(users) > 1 {
		// a named group is a space (group chats can't have names)
		space = map[string]string{"spaceType": "SPACE", "displayName": name}
	}
	var members []map[string]any
	for _, u := range users {
		members = append(members, map[string]any{"member": map[string]string{"name": u, "type": "HUMAN"}})
	}
	var sp ChatSpace
	err := c.do(ctx, "POST", c.chat+"/spaces:setup", map[string]any{"space": space, "memberships": members}, &sp)
	return sp, err
}

// RenameSpace changes a named space's title on Google Chat (you must be
// allowed to: usually a space manager).
func (c *Client) RenameSpace(ctx context.Context, space, name string) error {
	return c.do(ctx, "PATCH", c.chat+"/"+space+"?updateMask=displayName", map[string]string{"displayName": name}, nil)
}

// NameGroup gives a group chat a name, which makes it a space (members and
// messages stay); Google can't name a group chat otherwise.
func (c *Client) NameGroup(ctx context.Context, space, name string) error {
	return c.do(ctx, "PATCH", c.chat+"/"+space+"?updateMask=spaceType,displayName",
		map[string]string{"spaceType": "SPACE", "displayName": name}, nil)
}

// IsMissingScope: the sign-in predates a permission narada now asks for.
func IsMissingScope(err error) bool {
	e, ok := err.(*APIError)
	return ok && (strings.Contains(e.Message, "insufficient authentication scopes") || strings.Contains(e.Message, "ACCESS_TOKEN_SCOPE_INSUFFICIENT"))
}

// ChatMedia downloads a file uploaded to a chat message.
func (c *Client) ChatMedia(ctx context.Context, resourceName string) ([]byte, error) {
	u := root(c.chat, "/v1") + "/v1/media/" + escapePath(resourceName) + "?alt=media"
	return c.raw(ctx, "GET", u, "", nil)
}

// UploadChatFile uploads a file to a space; the returned reference goes
// into the message that carries it.
func (c *Client) UploadChatFile(ctx context.Context, space, name, ctype string, data []byte) (json.RawMessage, error) {
	const boundary = "narada-upload-boundary"
	meta, _ := json.Marshal(map[string]string{"filename": name})
	var b bytes.Buffer
	b.WriteString("--" + boundary + "\r\nContent-Type: application/json; charset=UTF-8\r\n\r\n")
	b.Write(meta)
	b.WriteString("\r\n--" + boundary + "\r\nContent-Type: " + ctype + "\r\n\r\n")
	b.Write(data)
	b.WriteString("\r\n--" + boundary + "--\r\n")
	u := root(c.chat, "/v1") + "/upload/v1/" + space + "/attachments:upload?uploadType=multipart"
	out, err := c.raw(ctx, "POST", u, "multipart/related; boundary="+boundary, b.Bytes())
	if err != nil {
		return nil, err
	}
	var r struct {
		AttachmentDataRef json.RawMessage `json:"attachmentDataRef"`
	}
	if err := json.Unmarshal(out, &r); err != nil {
		return nil, err
	}
	return r.AttachmentDataRef, nil
}

func escapePath(p string) string {
	parts := strings.Split(p, "/")
	for i, x := range parts {
		parts[i] = url.PathEscape(x)
	}
	return strings.Join(parts, "/")
}

// chatMarkup: Chat is told to read a message as Markdown (chatfmt.ForSend
// writes it), rather than left to its default.
const chatMarkup = "MARKUP_SYNTAX_MARKDOWN"

// PostMessage posts text (and files) in a space: in a thread when thread
// is set, quoting another message when quote is (its name).
func (c *Client) PostMessage(ctx context.Context, space, text, thread, quote string, files ...json.RawMessage) (string, error) {
	return c.PostMessageOnce(ctx, "", space, text, thread, quote, files...)
}

// PostMessageOnce is PostMessage with a request id: Chat answers a second
// post with the same id with the message the first one made, so a retry
// after a lost answer never posts twice.
func (c *Client) PostMessageOnce(ctx context.Context, requestID, space, text, thread, quote string, files ...json.RawMessage) (string, error) {
	body := map[string]any{"text": chatfmt.ForSend(text), "markupSyntax": chatMarkup}
	if quote != "" {
		q, err := c.GetChatMessage(ctx, quote)
		if err != nil {
			return "", fmt.Errorf("the message you reply to: %w", err)
		}
		at := q.LastUpdateTime
		if at == "" {
			at = q.CreateTime
		}
		body["quotedMessageMetadata"] = map[string]string{"name": quote, "lastUpdateTime": at}
	}
	if len(files) > 0 {
		var atts []map[string]any
		for _, f := range files {
			atts = append(atts, map[string]any{"attachmentDataRef": f})
		}
		body["attachment"] = atts
	}
	v := url.Values{}
	if thread != "" {
		body["thread"] = map[string]string{"name": thread}
		v.Set("messageReplyOption", "REPLY_MESSAGE_FALLBACK_TO_NEW_THREAD")
	}
	if requestID != "" {
		v.Set("requestId", requestID)
	}
	u := c.chat + "/" + space + "/messages"
	if len(v) > 0 {
		u += "?" + v.Encode()
	}
	var r struct {
		Name string `json:"name"`
	}
	err := c.do(ctx, "POST", u, body, &r)
	return r.Name, err
}

// ReadTime is when you last read the space (Chat's own read state, the
// same one the web and phone apps use).
func (c *Client) ReadTime(ctx context.Context, space string) (time.Time, error) {
	var r struct {
		LastReadTime string `json:"lastReadTime"`
	}
	if err := c.do(ctx, "GET", c.chat+"/users/me/"+space+"/spaceReadState", nil, &r); err != nil {
		return time.Time{}, err
	}
	return parseTime(r.LastReadTime), nil
}

func (c *Client) SetReadTime(ctx context.Context, space string, t time.Time) error {
	body := map[string]string{"lastReadTime": t.UTC().Format(time.RFC3339Nano)}
	return c.do(ctx, "PATCH", c.chat+"/users/me/"+space+"/spaceReadState?updateMask=lastReadTime", body, nil)
}

// Members returns the human members' user names (users/123) of a space.
func (c *Client) Members(ctx context.Context, space string) ([]string, error) {
	var r struct {
		Memberships []struct {
			Member struct {
				Name string `json:"name"`
				Type string `json:"type"`
			} `json:"member"`
		} `json:"memberships"`
	}
	if err := c.do(ctx, "GET", c.chat+"/"+space+"/members?pageSize=100", nil, &r); err != nil {
		return nil, err
	}
	var out []string
	for _, m := range r.Memberships {
		if m.Member.Type == "HUMAN" || m.Member.Type == "" {
			out = append(out, m.Member.Name)
		}
	}
	return out, nil
}

// ----------------------------------------------------------------- people

// Person resolves "users/123" (or "me") to a name and email through the
// People API; Chat's user ids are People ids.
// Person is someone from the Workspace directory.
type DirPerson struct{ Name, Email string }

// SearchDirectory finds colleagues in your Google Workspace directory by
// name or address (People API; the directory.readonly scope).
func (c *Client) SearchDirectory(ctx context.Context, query string) ([]DirPerson, error) {
	v := url.Values{"query": {query}, "readMask": {"names,emailAddresses"}, "pageSize": {"10"},
		"sources": {"DIRECTORY_SOURCE_TYPE_DOMAIN_PROFILE", "DIRECTORY_SOURCE_TYPE_DOMAIN_CONTACT"}}
	var r struct {
		People []struct {
			Names []struct {
				DisplayName string `json:"displayName"`
			} `json:"names"`
			EmailAddresses []struct {
				Value string `json:"value"`
			} `json:"emailAddresses"`
		} `json:"people"`
	}
	if err := c.do(ctx, "GET", c.ppl+"/people:searchDirectoryPeople?"+v.Encode(), nil, &r); err != nil {
		return nil, err
	}
	var out []DirPerson
	for _, p := range r.People {
		if len(p.EmailAddresses) == 0 {
			continue
		}
		d := DirPerson{Email: p.EmailAddresses[0].Value}
		if len(p.Names) > 0 {
			d.Name = p.Names[0].DisplayName
		}
		out = append(out, d)
	}
	return out, nil
}

func (c *Client) Person(ctx context.Context, id string) (resource, name, email string, err error) {
	id = strings.TrimPrefix(id, "users/")
	var r struct {
		ResourceName string `json:"resourceName"`
		Names        []struct {
			DisplayName string `json:"displayName"`
		} `json:"names"`
		EmailAddresses []struct {
			Value string `json:"value"`
		} `json:"emailAddresses"`
	}
	v := url.Values{"personFields": {"names,emailAddresses"}}
	if id != "me" {
		v.Set("sources", "READ_SOURCE_TYPE_DOMAIN_PROFILE")
		v.Add("sources", "READ_SOURCE_TYPE_PROFILE")
		v.Add("sources", "READ_SOURCE_TYPE_CONTACT")
	}
	if err = c.do(ctx, "GET", c.ppl+"/people/"+url.PathEscape(id)+"?"+v.Encode(), nil, &r); err != nil {
		return
	}
	resource = r.ResourceName
	if len(r.Names) > 0 {
		name = r.Names[0].DisplayName
	}
	if len(r.EmailAddresses) > 0 {
		email = r.EmailAddresses[0].Value
	}
	return
}

func parseTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// ParseTime parses Google's RFC 3339 timestamps (zero on failure).
func ParseTime(s string) time.Time { return parseTime(s) }
