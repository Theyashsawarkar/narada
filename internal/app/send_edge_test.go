package app

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Theyashsawarkar/narada/internal/fake"
	"github.com/Theyashsawarkar/narada/internal/google"
	"github.com/Theyashsawarkar/narada/internal/store"
)

// edge is a fake Google behind a handler that can lose answers, block,
// and counts what Google really did.
type edge struct {
	g         *fake.Server
	mu        sync.Mutex
	hook      func(r *http.Request, body []byte) (lose bool, block chan struct{})
	mailSent  map[string]int             // subject -> mails Gmail really sent
	chatPosts map[string]map[string]bool // text -> distinct message names Chat made
	uploads   atomic.Int32
}

func (e *edge) setHook(h func(r *http.Request, body []byte) (bool, chan struct{})) {
	e.mu.Lock()
	e.hook = h
	e.mu.Unlock()
}

func (e *edge) sent(subject string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.mailSent[subject]
}

func (e *edge) posts(text string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.chatPosts[text])
}

func isMailSend(p string) bool { return strings.HasSuffix(p, "/users/me/messages/send") }
func isChatPost(r *http.Request) bool {
	return r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/chat/v1/spaces/") && strings.HasSuffix(r.URL.Path, "/messages")
}

// uploadToJSON turns Gmail's multipart upload send (which the fake lacks)
// into the JSON send it does the same as.
func uploadToJSON(t *testing.T, r *http.Request, body []byte) []byte {
	_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		t.Errorf("upload content type: %v", err)
		return body
	}
	mr := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	var meta map[string]string
	var msg []byte
	for i := 0; ; i++ {
		p, err := mr.NextPart()
		if err != nil {
			break
		}
		b, _ := io.ReadAll(p)
		if i == 0 {
			_ = json.Unmarshal(b, &meta)
		} else {
			msg = b
		}
	}
	out := map[string]string{"raw": base64.URLEncoding.EncodeToString(msg)}
	if meta["threadId"] != "" {
		out["threadId"] = meta["threadId"]
	}
	j, _ := json.Marshal(out)
	return j
}

func newEdge(t *testing.T) *edge {
	t.Helper()
	g := fake.New()
	g.Seed()
	e := &edge{g: g, mailSent: map[string]int{}, chatPosts: map[string]map[string]bool{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		upload := strings.Contains(r.URL.Path, "/upload/gmail/v1/users/me/messages/send")
		e.mu.Lock()
		h := e.hook
		e.mu.Unlock()
		lose, block := false, chan struct{}(nil)
		if h != nil {
			lose, block = h(r, body)
		}
		if block != nil {
			<-block
		}
		r2 := r.Clone(context.Background())
		if upload {
			body = uploadToJSON(t, r, body)
			r2.URL.Path = "/gmail/v1/users/me/messages/send"
			r2.Header.Set("Content-Type", "application/json")
		}
		r2.Body = io.NopCloser(bytes.NewReader(body))
		rec := httptest.NewRecorder()
		g.ServeHTTP(rec, r2)
		if rec.Code == 200 && isMailSend(r2.URL.Path) {
			var b struct{ Raw string }
			_ = json.Unmarshal(body, &b)
			dec, _ := base64.URLEncoding.DecodeString(b.Raw)
			if m, err := mail.ReadMessage(bytes.NewReader(dec)); err == nil {
				e.mu.Lock()
				e.mailSent[m.Header.Get("Subject")]++
				e.mu.Unlock()
			}
		}
		if rec.Code == 200 && strings.HasSuffix(r.URL.Path, "/attachments:upload") {
			e.uploads.Add(1)
		}
		if rec.Code == 200 && isChatPost(r) {
			var in struct{ Text string }
			var res struct{ Name string }
			_ = json.Unmarshal(body, &in)
			_ = json.Unmarshal(rec.Body.Bytes(), &res)
			e.mu.Lock()
			if e.chatPosts[in.Text] == nil {
				e.chatPosts[in.Text] = map[string]bool{}
			}
			e.chatPosts[in.Text][res.Name] = true
			e.mu.Unlock()
		}
		if lose {
			w.WriteHeader(502) // Google did it; the answer never came
			return
		}
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.Code)
		_, _ = w.Write(rec.Body.Bytes())
	}))
	t.Cleanup(srv.Close)
	t.Setenv("NARADA_GOOGLE_URL", srv.URL)
	t.Setenv("NARADA_HOME", t.TempDir())
	return e
}

func openEdgeApp(t *testing.T) *App {
	t.Helper()
	a, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	a.Config.UndoSeconds = 0
	a.Config.ChatUndoSeconds = 0
	a.Config.AgentUndoSeconds = 0
	a.Config.Notify = false
	return a
}

func edgeSetup(t *testing.T) (*App, *edge) {
	t.Helper()
	quickLimits(t)
	e := newEdge(t)
	a := openEdgeApp(t)
	if err := a.Store.AddAccount(store.Account{Name: "work", Chat: true}); err != nil {
		t.Fatal(err)
	}
	if _, errs := a.SyncAll(context.Background()); len(errs) > 0 {
		t.Fatal(errs)
	}
	return a, e
}

func dbExec(t *testing.T, a *App, q string, args ...any) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+a.Paths.DB()+"?_pragma=busy_timeout(10000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatal(err)
	}
}

// due makes a waiting send due now (as if its retry time came).
func due(t *testing.T, a *App, id int64) {
	t.Helper()
	dbExec(t, a, `UPDATE outbox SET send_at=? WHERE id=?`, time.Now().Add(-time.Second).UnixMilli(), id)
}

func item(t *testing.T, a *App, id int64) store.OutboxItem {
	t.Helper()
	it, err := a.Store.OutboxItem(id)
	if err != nil {
		t.Fatal(err)
	}
	return it
}

func chatRows(t *testing.T, a *App, space, text string) []store.ChatMessage {
	t.Helper()
	msgs, err := a.Store.ChatMessages("work", space, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []store.ChatMessage
	for _, m := range msgs {
		if strings.HasPrefix(m.Text, text) {
			out = append(out, m)
		}
	}
	return out
}

// ---------------------------------------------------------------- mail

// 1. Two narada deliver at once. B listed the due items, then spent a
// while on an earlier one; meanwhile A claimed the next, Gmail sent it and
// the answer was lost, so A put it back to wait 30 s. B then claims it
// from its stale list (no Message-ID in that copy) and sends it again.
func TestEdgeStaleClaimSendsTwice(t *testing.T) {
	a, e := edgeSetup(t)
	b := openEdgeApp(t)
	ctx := context.Background()

	first, _ := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "first", Body: "x"}, OriginYou)
	second, _ := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "second", Body: "only once"}, OriginYou)
	_ = first
	release := make(chan struct{})
	arrived := make(chan struct{})
	var sends atomic.Int32
	e.setHook(func(r *http.Request, body []byte) (bool, chan struct{}) {
		if !isMailSend(r.URL.Path) {
			return false, nil
		}
		switch sends.Add(1) {
		case 1: // B's send of "first": slow
			close(arrived)
			return false, release
		case 2: // A's send of "second": Gmail sends it, the answer is lost
			return true, nil
		}
		return false, nil
	})
	bDone := make(chan struct{})
	go func() { b.DeliverDue(ctx); close(bDone) }()
	<-arrived
	a.DeliverDue(ctx) // takes "second", which goes to Gmail, answer lost
	it := item(t, a, second.ID)
	if it.Status != store.StatusQueued || it.Out.MessageID == "" {
		t.Fatalf("after A's lost answer: %+v", it)
	}
	close(release)
	<-bDone
	if n := e.sent("second"); n != 1 {
		it := item(t, a, second.ID)
		t.Fatalf("Gmail sent %q %d times (status %s, error %q): a mail must never go twice", "second", n, it.Status, it.Error)
	}
}

// 1b. The claim also ignores the retry time: an item put back to wait
// 30 s is taken at once by a deliverer that listed it as due before.
// (Covered by 1; this variant has no lost answer: just a 503.)
func TestEdgeStaleClaimIgnoresBackoff(t *testing.T) {
	a, e := edgeSetup(t)
	b := openEdgeApp(t)
	ctx := context.Background()
	_, _ = a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "first", Body: "x"}, OriginYou)
	second, _ := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "second", Body: "y"}, OriginYou)
	release := make(chan struct{})
	arrived := make(chan struct{})
	var sends atomic.Int32
	e.g.SetFault(func(method, path string) (int, string) {
		if isMailSend(path) && sends.Load() == 2 {
			return 503, "backend error"
		}
		return 0, ""
	})
	e.setHook(func(r *http.Request, body []byte) (bool, chan struct{}) {
		if !isMailSend(r.URL.Path) {
			return false, nil
		}
		if sends.Add(1) == 1 {
			close(arrived)
			return false, release
		}
		return false, nil
	})
	bDone := make(chan struct{})
	go func() { b.DeliverDue(ctx); close(bDone) }()
	<-arrived
	a.DeliverDue(ctx) // "second" fails with a 503: waits 30 s
	if it := item(t, a, second.ID); it.Status != store.StatusQueued || it.SendAt <= time.Now().UnixMilli() {
		t.Fatalf("after the 503: %+v", it)
	}
	close(release)
	<-bDone
	if n := sends.Load(); n != 2 {
		t.Fatalf("%d send calls: B tried %q again at once instead of waiting its 30 s", n, "second")
	}
}

// 2. A big mail (> 4 MB, Gmail's upload endpoint) whose answer is lost.
func TestEdgeLostAnswerOnUpload(t *testing.T) {
	a, e := edgeSetup(t)
	ctx := context.Background()
	big := filepath.Join(t.TempDir(), "big.bin")
	data := bytes.Repeat([]byte("0123456789abcdef"), (5<<20)/16)
	if err := os.WriteFile(big, data, 0o600); err != nil {
		t.Fatal(err)
	}
	var tries atomic.Int32
	e.setHook(func(r *http.Request, body []byte) (bool, chan struct{}) {
		if strings.Contains(r.URL.Path, "/upload/gmail/") {
			return tries.Add(1) == 1, nil
		}
		return false, nil
	})
	it, err := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "big", Body: "file",
		Files: []store.File{{Source: big}}}, OriginYou)
	if err != nil {
		t.Fatal(err)
	}
	a.DeliverDue(ctx)
	if got := item(t, a, it.ID); got.Status != store.StatusQueued || tries.Load() != 1 {
		t.Fatalf("after the lost upload answer: %+v (upload tries %d: a 5xx must not be repeated by the HTTP layer)", got, tries.Load())
	}
	due(t, a, it.ID)
	a.DeliverDue(ctx)
	got := item(t, a, it.ID)
	if got.Status != store.StatusSent || e.sent("big") != 1 || tries.Load() != 1 {
		t.Fatalf("status %s, sent %d, uploads %d: want sent once, no second upload", got.Status, e.sent("big"), tries.Load())
	}
}

// A lost answer, then the Sent check itself keeps failing: the 8 tries
// run out. Retrying by hand still finds the mail in Sent: not sent twice.
func TestEdgeRetryAfterGaveUpChecksSent(t *testing.T) {
	a, e := edgeSetup(t)
	ctx := context.Background()
	var lost atomic.Bool
	e.setHook(func(r *http.Request, body []byte) (bool, chan struct{}) {
		if isMailSend(r.URL.Path) && !lost.Load() {
			lost.Store(true)
			return true, nil
		}
		return false, nil
	})
	var searchDown atomic.Bool
	searchDown.Store(true)
	e.g.SetFault(func(method, path string) (int, string) {
		if searchDown.Load() && method == "GET" && path == "/gmail/v1/users/me/messages" {
			return 503, "backend error"
		}
		return 0, ""
	})
	it, _ := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "eight", Body: "b"}, OriginYou)
	for i := 0; i < 8; i++ {
		a.DeliverDue(ctx)
		got := item(t, a, it.ID)
		if i < 7 && (got.Status != store.StatusQueued || !strings.Contains(got.Error, "trying again")) {
			t.Fatalf("try %d: %+v", i+1, got)
		}
		due(t, a, it.ID)
	}
	got := item(t, a, it.ID)
	if got.Status != store.StatusFailed || !strings.Contains(got.Error, "gave up after 8 tries") {
		t.Fatalf("after 8 tries: %+v", got)
	}
	searchDown.Store(false)
	if err := a.Retry(it.ID); err != nil {
		t.Fatal(err)
	}
	a.DeliverDue(ctx)
	got = item(t, a, it.ID)
	if got.Status != store.StatusSent || e.sent("eight") != 1 {
		t.Fatalf("manual retry after giving up: status %s, sent %d times", got.Status, e.sent("eight"))
	}
}

// Retry while it waits for its next try: goes now, once.
func TestEdgeRetryDuringWaitAndReschedule(t *testing.T) {
	a, e := edgeSetup(t)
	ctx := context.Background()
	var lost atomic.Bool
	e.setHook(func(r *http.Request, body []byte) (bool, chan struct{}) {
		if isMailSend(r.URL.Path) && !lost.Load() {
			lost.Store(true)
			return true, nil
		}
		return false, nil
	})
	it, _ := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "moved", Body: "b"}, OriginYou)
	a.DeliverDue(ctx)
	got := item(t, a, it.ID)
	mid := got.Out.MessageID
	// moved to later while it waits: keeps its Message-ID and tries
	if err := a.Reschedule(it.ID, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	got = item(t, a, it.ID)
	if got.Out.MessageID != mid || a.Store.OutboxAttempts(it.ID) != 1 || got.Status != store.StatusQueued {
		t.Fatalf("after Reschedule: %+v tries %d", got, a.Store.OutboxAttempts(it.ID))
	}
	if d := a.DeliverDue(ctx); len(d) != 0 {
		t.Fatalf("went before its new time: %+v", d)
	}
	if err := a.Retry(it.ID); err != nil {
		t.Fatal(err)
	}
	a.DeliverDue(ctx)
	got = item(t, a, it.ID)
	if got.Status != store.StatusSent || e.sent("moved") != 1 {
		t.Fatalf("status %s, sent %d", got.Status, e.sent("moved"))
	}
}

// Cancel while a mail waits to go again after a lost answer: Gmail has
// already sent it, but narada says it was cancelled (nothing sent).
func TestEdgeCancelDuringRetryWaitAfterLostAnswer(t *testing.T) {
	a, e := edgeSetup(t)
	ctx := context.Background()
	var lost atomic.Bool
	e.setHook(func(r *http.Request, body []byte) (bool, chan struct{}) {
		if isMailSend(r.URL.Path) && !lost.Load() {
			lost.Store(true)
			return true, nil
		}
		return false, nil
	})
	it, _ := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "gone", Body: "b"}, OriginYou)
	a.DeliverDue(ctx)
	err := a.Cancel(it.ID)
	got := item(t, a, it.ID)
	if e.sent("gone") == 1 && err == nil && got.Status == store.StatusCancelled {
		t.Fatalf("Cancel said ok and the outbox says %q, but Gmail sent it (a try before reached Gmail): the user is told nothing went", got.Status)
	}
}

// Cancel while a plain retry waits (Gmail never got it): cancelled, never sent.
func TestEdgeCancelDuringRetryWait(t *testing.T) {
	a, e := edgeSetup(t)
	ctx := context.Background()
	e.g.SetFault(func(method, path string) (int, string) {
		if isMailSend(path) {
			return 503, "backend error"
		}
		return 0, ""
	})
	it, _ := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "stop", Body: "b"}, OriginYou)
	a.DeliverDue(ctx)
	if err := a.Cancel(it.ID); err != nil {
		t.Fatal(err)
	}
	e.g.SetFault(nil)
	due(t, a, it.ID)
	a.DeliverDue(ctx)
	if got := item(t, a, it.ID); got.Status != store.StatusCancelled || e.sent("stop") != 0 {
		t.Fatalf("%+v sent %d", got, e.sent("stop"))
	}
}

// A forwarded attachment (Ref) Gmail can't give for a moment: the send
// waits and goes; one that's gone (404) fails at once with the reason.
func TestEdgeForwardRefFailures(t *testing.T) {
	a, e := edgeSetup(t)
	ctx := context.Background()
	var down atomic.Bool
	down.Store(true)
	e.g.SetFault(func(method, path string) (int, string) {
		if down.Load() && strings.HasPrefix(path, "/gmail/v1/users/me/messages/t-hr") {
			return 503, "backend error"
		}
		return 0, ""
	})
	fw := store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "Fwd: holidays", Body: "fyi",
		Files: []store.File{{Name: "holidays-2027.csv", Type: "text/csv", Ref: "work/t-hr/0"}}}
	it, err := a.Queue("work", "mail", fw, OriginYou)
	if err != nil {
		t.Fatal(err)
	}
	a.DeliverDue(ctx)
	if got := item(t, a, it.ID); got.Status != store.StatusQueued || !strings.Contains(got.Error, "trying again") {
		t.Fatalf("a passing attachment failure: %+v", got)
	}
	down.Store(false)
	due(t, a, it.ID)
	a.DeliverDue(ctx)
	if got := item(t, a, it.ID); got.Status != store.StatusSent || e.sent("Fwd: holidays") != 1 {
		t.Fatalf("%+v sent %d", got, e.sent("Fwd: holidays"))
	}

	// gone for good
	fw.Subject = "Fwd: gone"
	fw.Files = []store.File{{Name: "x.csv", Type: "text/csv", Ref: "work/no-such-msg/0"}}
	it, _ = a.Queue("work", "mail", fw, OriginYou)
	a.DeliverDue(ctx)
	if got := item(t, a, it.ID); got.Status != store.StatusFailed {
		t.Fatalf("an attachment that is gone should fail at once: %+v", got)
	}

	// the message is there but has no such attachment: won't get better
	fw.Subject = "Fwd: no such file"
	fw.Files = []store.File{{Name: "x.csv", Type: "text/csv", Ref: "work/t-hr/7"}}
	it, _ = a.Queue("work", "mail", fw, OriginYou)
	a.DeliverDue(ctx)
	if got := item(t, a, it.ID); got.Status != store.StatusFailed {
		t.Fatalf("a missing attachment index won't come back by waiting, yet: status %s, error %q", got.Status, got.Error)
	}
}

// A malformed Ref also can't get better.
func TestEdgeForwardBadRef(t *testing.T) {
	a, _ := edgeSetup(t)
	ctx := context.Background()
	fw := store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "bad ref", Body: "fyi",
		Files: []store.File{{Name: "x.csv", Type: "text/csv", Ref: "garbage"}}}
	it, _ := a.Queue("work", "mail", fw, OriginYou)
	a.DeliverDue(ctx)
	if got := item(t, a, it.ID); got.Status != store.StatusFailed {
		t.Fatalf("a malformed attachment reference: status %s, error %q (want failed at once)", got.Status, got.Error)
	}
}

// The private copy of a local file disappears before delivery: fails at
// once (mail and chat), with the file named; chat shows ✗.
func TestEdgeMissingLocalFile(t *testing.T) {
	a, e := edgeSetup(t)
	ctx := context.Background()
	src := filepath.Join(t.TempDir(), "notes.txt")
	_ = os.WriteFile(src, []byte("hi"), 0o600)
	a.Config.UndoSeconds, a.Config.ChatUndoSeconds = 60, 60
	m, err := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "file", Body: "b", Files: []store.File{{Source: src}}}, OriginYou)
	if err != nil {
		t.Fatal(err)
	}
	c, err := a.Queue("work", "chat", store.Outgoing{Space: "spaces/dm-priya", Body: "chatfile", Files: []store.File{{Source: src}}}, OriginYou)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range []store.OutboxItem{m, c} {
		for _, f := range it.Out.Files {
			_ = os.Remove(f.Path)
		}
		due(t, a, it.ID)
	}
	a.DeliverDue(ctx)
	for _, id := range []int64{m.ID, c.ID} {
		if got := item(t, a, id); got.Status != store.StatusFailed || !strings.Contains(got.Error, "notes.txt") {
			t.Errorf("#%d: %+v", id, got)
		}
	}
	if rows := chatRows(t, a, "spaces/dm-priya", "chatfile"); len(rows) != 1 || rows[0].Ticks != store.TickFailed {
		t.Errorf("chat copy: %+v", rows)
	}
	if e.sent("file") != 0 {
		t.Error("sent without its file")
	}
}

// The account is removed while its send waits to go again.
func TestEdgeAccountRemovedWhileWaiting(t *testing.T) {
	a, e := edgeSetup(t)
	b := openEdgeApp(t) // the daemon: has a client for the account already
	ctx := context.Background()
	e.g.SetFault(func(method, path string) (int, string) {
		if isMailSend(path) {
			return 503, "backend error"
		}
		return 0, ""
	})
	it, _ := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "orphan", Body: "b"}, OriginYou)
	b.DeliverDue(ctx)
	if got := item(t, a, it.ID); got.Status != store.StatusQueued {
		t.Fatalf("%+v", got)
	}
	// narada auth remove work (in another process)
	_ = a.Store.RemoveAccount("work")
	time.Sleep(20 * time.Millisecond) // the stamp's mtime must move on
	a.SignedInOrOut("work")
	e.g.SetFault(nil)
	due(t, a, it.ID)
	b.DeliverDue(ctx)
	got := item(t, a, it.ID)
	if got.Status != store.StatusFailed || e.sent("orphan") != 0 {
		t.Fatalf("a removed account's send: status %s error %q sent %d (want failed at once, not sent)", got.Status, got.Error, e.sent("orphan"))
	}
}

// Sign-in expired: the send waits (not a try), goes the moment the
// account signs in again; after a day it fails with the reason.
func TestEdgeSignInExpired(t *testing.T) {
	a, e := edgeSetup(t)
	ctx := context.Background()
	var out atomic.Bool
	out.Store(true)
	e.g.SetFault(func(method, path string) (int, string) {
		if out.Load() && isMailSend(path) {
			return 401, "Request had invalid authentication credentials."
		}
		return 0, ""
	})
	it, _ := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "auth", Body: "b"}, OriginYou)
	for i := 0; i < 10; i++ { // many waits are no tries
		a.DeliverDue(ctx)
		due(t, a, it.ID)
	}
	got := item(t, a, it.ID)
	if got.Status != store.StatusQueued || a.Store.OutboxAttempts(it.ID) != 0 || !strings.Contains(got.Error, google.SignedOut) {
		t.Fatalf("waiting for a sign-in: %+v tries %d", got, a.Store.OutboxAttempts(it.ID))
	}
	dbExec(t, a, `UPDATE outbox SET send_at=? WHERE id=?`, time.Now().Add(30*time.Minute).UnixMilli(), it.ID)
	out.Store(false)
	a.SignedInOrOut("work")
	if got := item(t, a, it.ID); got.SendAt > time.Now().UnixMilli() {
		t.Fatalf("not woken by the sign-in: send_at in %s", time.Until(time.UnixMilli(got.SendAt)))
	}
	a.DeliverDue(ctx)
	if got := item(t, a, it.ID); got.Status != store.StatusSent || e.sent("auth") != 1 {
		t.Fatalf("after signing in: %+v sent %d", got, e.sent("auth"))
	}

	// a day later
	out.Store(true)
	it, _ = a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "auth2", Body: "b"}, OriginYou)
	a.DeliverDue(ctx)
	dbExec(t, a, `UPDATE outbox SET created=?, send_at=? WHERE id=?`, time.Now().Add(-25*time.Hour).UnixMilli(), time.Now().Add(-time.Second).UnixMilli(), it.ID)
	a.DeliverDue(ctx)
	got = item(t, a, it.ID)
	if got.Status != store.StatusFailed || !strings.Contains(got.Error, "after a day") {
		t.Fatalf("after a day: %+v", got)
	}
}

// Sign-in expired on a chat message: the copy stays ◷ while it waits,
// and goes on sign-in (ReplacePending, one copy).
func TestEdgeChatSignInExpiredTicks(t *testing.T) {
	a, e := edgeSetup(t)
	ctx := context.Background()
	var out atomic.Bool
	out.Store(true)
	e.g.SetFault(func(method, path string) (int, string) {
		if out.Load() && strings.HasPrefix(path, "/chat/v1/spaces/") && method == "POST" {
			return 401, "unauthenticated"
		}
		return 0, ""
	})
	it, _ := a.Queue("work", "chat", store.Outgoing{Space: "spaces/dm-priya", Body: "auth chat"}, OriginYou)
	a.DeliverDue(ctx)
	if rows := chatRows(t, a, "spaces/dm-priya", "auth chat"); len(rows) != 1 || rows[0].Ticks != store.TickPending {
		t.Fatalf("waiting copy: %+v", rows)
	}
	out.Store(false)
	a.SignedInOrOut("work")
	a.DeliverDue(ctx)
	rows := chatRows(t, a, "spaces/dm-priya", "auth chat")
	if got := item(t, a, it.ID); got.Status != store.StatusSent || len(rows) != 1 || store.IsPending(rows[0].Name) || e.posts("auth chat") != 1 {
		t.Fatalf("after sign-in: %+v rows %+v posts %d", got, rows, e.posts("auth chat"))
	}
}

// Scheduled send that was due while the computer was off, fails once,
// then goes: is the "went out late" notice still given?
func TestEdgeScheduledLateNoticeAfterRetry(t *testing.T) {
	a, e := edgeSetup(t)
	ctx := context.Background()
	bin := t.TempDir()
	log := filepath.Join(bin, "log")
	_ = os.WriteFile(filepath.Join(bin, "notify-send"), []byte("#!/bin/sh\necho \"$@\" >> '"+log+"'\n"), 0o755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	a.Config.Notify = true
	var fail atomic.Bool
	fail.Store(true)
	e.g.SetFault(func(method, path string) (int, string) {
		if fail.Load() && isMailSend(path) {
			return 503, "backend error"
		}
		return 0, ""
	})
	at := time.Now().Add(-2 * time.Hour) // due while the laptop slept
	it, err := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "late", Body: "b", ScheduledFor: at.UnixMilli()}, OriginYou)
	if err != nil {
		t.Fatal(err)
	}
	a.DeliverDue(ctx)
	fail.Store(false)
	due(t, a, it.ID)
	a.DeliverDue(ctx)
	if got := item(t, a, it.ID); got.Status != store.StatusSent {
		t.Fatalf("%+v", got)
	}
	time.Sleep(200 * time.Millisecond)
	b, _ := os.ReadFile(log)
	if !strings.Contains(string(b), "went out late") {
		t.Fatalf("a scheduled mail due 2 h ago went out (after one passing failure) with no late notice; notices: %q", b)
	}
}

// An agent's send: approval, then a passing failure, then a refusal.
func TestEdgeAgentApprovalThenFailures(t *testing.T) {
	a, e := edgeSetup(t)
	ctx := context.Background()
	a.Config.SendPolicy = "confirm"
	var code atomic.Int32
	code.Store(503)
	e.g.SetFault(func(method, path string) (int, string) {
		if isMailSend(path) {
			return int(code.Load()), "nope"
		}
		return 0, ""
	})
	it, _ := a.Queue("work", "mail", store.Outgoing{To: []string{"rohan.d@example.com"}, Subject: "agent", Body: "b", Agent: "test", Why: "test"}, OriginAgent)
	if it.Status != store.StatusApproval {
		t.Fatalf("%+v", it)
	}
	if d := a.DeliverDue(ctx); len(d) != 0 || e.sent("agent") != 0 {
		t.Fatal("went before approval")
	}
	if err := a.Approve(it.ID, nil); err != nil {
		t.Fatal(err)
	}
	a.DeliverDue(ctx)
	got := item(t, a, it.ID)
	if got.Status != store.StatusQueued || a.Store.OutboxAttempts(it.ID) != 1 {
		t.Fatalf("after a 503: %+v", got)
	}
	// WaitFor (the agent's call) says so instead of waiting it out
	wctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	w, err := a.WaitFor(wctx, it.ID, false, store.StatusQueued, store.StatusSending)
	cancel()
	if err != nil || w.Status != store.StatusQueued {
		t.Fatalf("WaitFor: %+v %v", w, err)
	}
	if err := a.Approve(it.ID, nil); err == nil {
		t.Fatal("approved twice")
	}
	code.Store(400)
	due(t, a, it.ID)
	a.DeliverDue(ctx)
	if got := item(t, a, it.ID); got.Status != store.StatusFailed || e.sent("agent") != 0 {
		t.Fatalf("after a 400: %+v", got)
	}
}

// ---------------------------------------------------------------- chat

// A chat post whose answer is lost: the retry carries the same request
// id, Chat answers with the message it made; one copy on the screen.
func TestEdgeChatLostAnswer(t *testing.T) {
	a, e := edgeSetup(t)
	ctx := context.Background()
	var lost atomic.Bool
	e.setHook(func(r *http.Request, body []byte) (bool, chan struct{}) {
		if isChatPost(r) && !lost.Load() {
			lost.Store(true)
			return true, nil
		}
		return false, nil
	})
	it, _ := a.Queue("work", "chat", store.Outgoing{Space: "spaces/dm-priya", Body: "chat once"}, OriginYou)
	created := chatRows(t, a, "spaces/dm-priya", "chat once")[0].Created
	for i := 0; i < 2; i++ { // the HTTP layer may repeat it itself (requestId makes it safe), else the outbox does
		a.DeliverDue(ctx)
		due(t, a, it.ID)
	}
	rows := chatRows(t, a, "spaces/dm-priya", "chat once")
	if got := item(t, a, it.ID); got.Status != store.StatusSent || e.posts("chat once") != 1 || len(rows) != 1 || store.IsPending(rows[0].Name) || rows[0].Created != created {
		t.Fatalf("status %s, Chat made %d messages, rows %+v", got.Status, e.posts("chat once"), rows)
	}
	// a sync brings the real one: still one
	if _, errs := a.SyncAll(ctx); len(errs) > 0 {
		t.Fatal(errs)
	}
	if rows = chatRows(t, a, "spaces/dm-priya", "chat once"); len(rows) != 1 {
		t.Fatalf("after sync: %+v", rows)
	}
}

// The file upload of a chat message loses its answer; then the post's.
func TestEdgeChatFileLostAnswers(t *testing.T) {
	a, e := edgeSetup(t)
	ctx := context.Background()
	src := filepath.Join(t.TempDir(), "r.txt")
	_ = os.WriteFile(src, []byte("report"), 0o600)
	var ups, posts atomic.Int32
	e.setHook(func(r *http.Request, body []byte) (bool, chan struct{}) {
		if strings.HasSuffix(r.URL.Path, "/attachments:upload") {
			return ups.Add(1) == 1, nil
		}
		if isChatPost(r) {
			return posts.Add(1) == 1, nil
		}
		return false, nil
	})
	it, err := a.Queue("work", "chat", store.Outgoing{Space: "spaces/dm-priya", Body: "with file", Files: []store.File{{Source: src}}}, OriginYou)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		a.DeliverDue(ctx)
		if rows := chatRows(t, a, "spaces/dm-priya", "with file"); len(rows) != 1 || rows[0].Ticks == store.TickFailed {
			t.Fatalf("try %d: rows %+v", i+1, rows)
		}
		due(t, a, it.ID)
	}
	rows := chatRows(t, a, "spaces/dm-priya", "with file")
	got := item(t, a, it.ID)
	if got.Status != store.StatusSent || e.posts("with file") != 1 || len(rows) != 1 || store.IsPending(rows[0].Name) {
		t.Fatalf("status %s (%s), Chat made %d messages, rows %+v", got.Status, got.Error, e.posts("with file"), rows)
	}
}

// ◷ stays through every passing failure; ✗ only when it gives up.
func TestEdgeChatTicksThroughRetries(t *testing.T) {
	a, e := edgeSetup(t)
	ctx := context.Background()
	e.g.SetFault(func(method, path string) (int, string) {
		if method == "POST" && strings.HasPrefix(path, "/chat/v1/spaces/") {
			return 503, "backend error"
		}
		return 0, ""
	})
	it, _ := a.Queue("work", "chat", store.Outgoing{Space: "spaces/dm-priya", Body: "ticks"}, OriginYou)
	for i := 1; i <= 8; i++ {
		a.DeliverDue(ctx)
		rows := chatRows(t, a, "spaces/dm-priya", "ticks")
		want := store.TickPending
		if i == 8 {
			want = store.TickFailed
		}
		if len(rows) != 1 || rows[0].Ticks != want {
			t.Fatalf("after try %d: %+v (want ticks %d)", i, rows, want)
		}
		due(t, a, it.ID)
	}
	got := item(t, a, it.ID)
	if got.Status != store.StatusFailed || !strings.Contains(got.Error, "gave up after 8 tries") {
		t.Fatalf("%+v", got)
	}
	// Retry: ◷ again, goes once
	e.g.SetFault(nil)
	if err := a.Retry(it.ID); err != nil {
		t.Fatal(err)
	}
	if rows := chatRows(t, a, "spaces/dm-priya", "ticks"); len(rows) != 1 || rows[0].Ticks != store.TickPending {
		t.Fatalf("after Retry: %+v", rows)
	}
	a.DeliverDue(ctx)
	rows := chatRows(t, a, "spaces/dm-priya", "ticks")
	if len(rows) != 1 || store.IsPending(rows[0].Name) || e.posts("ticks") != 1 {
		t.Fatalf("after the retry went: %+v posts %d", rows, e.posts("ticks"))
	}
	// a refusal: ✗ at once
	e.g.SetFault(func(method, path string) (int, string) {
		if method == "POST" && strings.HasPrefix(path, "/chat/v1/spaces/") {
			return 400, "bad"
		}
		return 0, ""
	})
	it, _ = a.Queue("work", "chat", store.Outgoing{Space: "spaces/dm-priya", Body: "refused"}, OriginYou)
	a.DeliverDue(ctx)
	if rows := chatRows(t, a, "spaces/dm-priya", "refused"); len(rows) != 1 || rows[0].Ticks != store.TickFailed || item(t, a, it.ID).Status != store.StatusFailed {
		t.Fatalf("refused: %+v", rows)
	}
}

// Cancel a chat message during its retry wait: the ◷ copy goes too.
func TestEdgeChatCancelDuringRetry(t *testing.T) {
	a, e := edgeSetup(t)
	ctx := context.Background()
	e.g.SetFault(func(method, path string) (int, string) {
		if method == "POST" && strings.HasPrefix(path, "/chat/v1/spaces/") {
			return 503, "x"
		}
		return 0, ""
	})
	it, _ := a.Queue("work", "chat", store.Outgoing{Space: "spaces/dm-priya", Body: "cancel me"}, OriginYou)
	a.DeliverDue(ctx)
	if err := a.Cancel(it.ID); err != nil {
		t.Fatal(err)
	}
	if rows := chatRows(t, a, "spaces/dm-priya", "cancel me"); len(rows) != 0 {
		t.Fatalf("cancelled copy still shown: %+v", rows)
	}
}

// ---------------------------------------------------------- processes

// A process died mid-send (row left "sending", claim older than 5 min):
// another one picks it up, checks Sent first, sends nothing twice.
func TestEdgeRecoverSendingAfterCrash(t *testing.T) {
	a, e := edgeSetup(t)
	b := openEdgeApp(t)
	ctx := context.Background()
	var lost atomic.Bool
	e.setHook(func(r *http.Request, body []byte) (bool, chan struct{}) {
		if isMailSend(r.URL.Path) && !lost.Load() {
			lost.Store(true)
			return true, nil
		}
		return false, nil
	})
	it, _ := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "crash", Body: "b"}, OriginYou)
	a.DeliverDue(ctx) // sent at Gmail, answer lost
	// as if that process had died mid-send instead of hearing the 502
	dbExec(t, a, `UPDATE outbox SET status='sending', attempts=0, send_at=? WHERE id=?`, time.Now().Add(-6*time.Minute).UnixMilli(), it.ID)
	// and a fresh claim (a live, slow send) is never taken
	it2, _ := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "slow", Body: "b"}, OriginYou)
	dbExec(t, a, `UPDATE outbox SET status='sending', send_at=?, payload=json_set(payload,'$.message_id','<x@y>') WHERE id=?`, time.Now().Add(-6*time.Minute).UnixMilli(), it2.ID)
	_ = a.Store.TouchSending(it2.ID) // its heartbeat
	b.DeliverDue(ctx)                // recovered: it waits two minutes (a sender only taken for dead finishes first)
	due(t, a, it.ID)
	b.DeliverDue(ctx)
	if got := item(t, a, it.ID); got.Status != store.StatusSent || e.sent("crash") != 1 {
		t.Fatalf("recovered: %+v sent %d", got, e.sent("crash"))
	}
	if got := item(t, a, it2.ID); got.Status != store.StatusSending || e.sent("slow") != 0 {
		t.Fatalf("a live claim with a heartbeat was taken: %+v", got)
	}
}

// Two narada deliver the same due queue at once, with passing failures
// and lost answers, many times: every mail at Gmail exactly once.
func TestEdgeTwoDeliverersStress(t *testing.T) {
	a, e := edgeSetup(t)
	b := openEdgeApp(t)
	ctx := context.Background()
	var n atomic.Int32
	e.setHook(func(r *http.Request, body []byte) (bool, chan struct{}) {
		if isMailSend(r.URL.Path) {
			time.Sleep(time.Duration(n.Add(1)%4) * 5 * time.Millisecond)
			return n.Load()%3 == 0, nil // every third answer lost
		}
		return false, nil
	})
	const N = 12
	var ids []int64
	for i := 0; i < N; i++ {
		it, _ := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "s" + string(rune('a'+i)), Body: "b"}, OriginYou)
		ids = append(ids, it.ID)
	}
	for round := 0; round < 6; round++ {
		var wg sync.WaitGroup
		for _, x := range []*App{a, b} {
			wg.Add(1)
			go func(x *App) { defer wg.Done(); x.DeliverDue(ctx) }(x)
		}
		wg.Wait()
		dbExec(t, a, `UPDATE outbox SET send_at=? WHERE status='queued'`, time.Now().Add(-time.Second).UnixMilli())
	}
	for i, id := range ids {
		s := "s" + string(rune('a'+i))
		if got := item(t, a, id); got.Status != store.StatusSent || e.sent(s) != 1 {
			t.Errorf("%s: status %s (%s), Gmail sent it %d times", s, got.Status, got.Error, e.sent(s))
		}
	}
}

// Stopping (ctx cancelled) mid-send puts it back; next start checks Sent.
func TestEdgeStopMidSend(t *testing.T) {
	a, e := edgeSetup(t)
	ctx, cancel := context.WithCancel(context.Background())
	e.setHook(func(r *http.Request, body []byte) (bool, chan struct{}) {
		if isMailSend(r.URL.Path) {
			cancel() // we stop while Gmail sends it
			time.Sleep(50 * time.Millisecond)
		}
		return false, nil
	})
	it, _ := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: "stop mid", Body: "b"}, OriginYou)
	a.DeliverDue(ctx)
	e.setHook(nil)
	time.Sleep(100 * time.Millisecond)
	got := item(t, a, it.ID)
	if got.Status != store.StatusQueued && got.Status != store.StatusSent {
		t.Fatalf("after a stop: %+v", got)
	}
	if got.Status == store.StatusQueued {
		due(t, a, it.ID) // it waits two minutes after a stop
	}
	a.DeliverDue(context.Background())
	if got := item(t, a, it.ID); got.Status != store.StatusSent || e.sent("stop mid") != 1 {
		t.Fatalf("after restart: %+v sent %d", got, e.sent("stop mid"))
	}
}

// ---------------------------------------------------------- WhatsApp

// WhatsApp keeps its own delivery: a failure that looks passing still
// fails at once (✗), no try counted, no retry scheduled.
func TestEdgeWhatsAppUnaffected(t *testing.T) {
	a, w := setupWhatsApp(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if ok, _ := a.StartWhatsApp(ctx); !ok {
		t.Fatal("not online")
	}
	const chat = "919800000042@s.whatsapp.net"
	for _, e := range []error{context.DeadlineExceeded, errors.New("no network"), &google.APIError{Status: 503}} {
		w.SendErr = e
		it, err := a.Queue(store.WhatsAppAccount, "whatsapp", store.Outgoing{Space: chat, SpaceName: "Someone", Body: "hi " + e.Error()}, OriginYou)
		if err != nil {
			t.Fatal(err)
		}
		a.DeliverDue(ctx)
		got := item(t, a, it.ID)
		if got.Status != store.StatusFailed || a.Store.OutboxAttempts(it.ID) != 0 || strings.Contains(got.Error, "trying again") {
			t.Errorf("%v: %+v tries %d", e, got, a.Store.OutboxAttempts(it.ID))
		}
	}
	w.SendErr = nil
}
