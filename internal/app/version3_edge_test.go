package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Theyashsawarkar/narada/internal/fake"
)

// A message deleted at Gmail, then a label record on the thread, then a
// stale copy (from before the deletion) lands from another narada: the
// deleted message must go, the label stay, the queue end empty.
func TestR5DeleteThenLabelThenStaleCopy(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	a.SyncAll(context.Background())
	root := g.AddMail(fake.Message{From: "A <a@example.com>", To: "you@example.com", Subject: "s", Body: "1", Labels: []string{"INBOX"}, Date: time.Now().Add(-2 * time.Hour)})
	second := g.AddMail(fake.Message{ThreadID: root, From: "B <b@example.com>", To: "you@example.com", Subject: "s", Body: "2", Labels: []string{"INBOX"}, Date: time.Now().Add(-time.Hour)})
	mustSync(t, a)
	var mu sync.Mutex
	var deleted []map[string]string
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/gmail/v1/users/me/history" {
			g.ServeHTTP(w, r)
			return
		}
		rec := httptest.NewRecorder()
		g.ServeHTTP(rec, r)
		var body map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		hs, _ := body["history"].([]any)
		mu.Lock()
		for _, m := range deleted {
			hs = append([]any{map[string]any{"id": "101", "messages": []any{m}, "messagesDeleted": []any{map[string]any{"message": m}}}}, hs...)
		}
		deleted = nil
		mu.Unlock()
		body["history"] = hs
		_ = json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(feed.Close)
	t.Setenv("NARADA_GOOGLE_URL", feed.URL)
	a.ForgetClient("work")
	if _, err := a.Client("work"); err != nil {
		t.Fatal(err)
	}
	gt := newGate(g, func(r *http.Request) bool { return r.Method == "GET" && r.URL.Path == threadPath(root) })
	gsrv := httptest.NewServer(gt)
	t.Cleanup(gsrv.Close)
	t.Setenv("NARADA_GOOGLE_URL", gsrv.URL)
	b, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	if _, err := b.Client("work"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NARADA_GOOGLE_URL", feed.URL)
	done := make(chan struct{})
	go func() { b.refetchNow("work", []string{root}); close(done) }()
	<-gt.captured // B: both messages, old version
	mu.Lock()
	g.Messages = slices.DeleteFunc(g.Messages, func(m *fake.Message) bool { return m.ID == second })
	deleted = append(deleted, map[string]string{"id": second, "threadId": root})
	mu.Unlock()
	gmailModify(t, []string{root}, []string{"STARRED"}, nil) // the label record, newer
	mustSync(t, a)
	close(gt.release)
	<-done
	for i := 0; i < 3; i++ {
		mustSync(t, a)
	}
	msgs, _ := a.Store.Messages("work", root)
	if len(msgs) != 1 || !threadHas(a, root, "STARRED") || a.Store.PendingCount("work") != 0 {
		t.Fatalf("after: %d messages (want 1), starred=%v, pending=%d", len(msgs), threadHas(a, root, "STARRED"), a.Store.PendingCount("work"))
	}
}

// A thread whose download is always older than the copy here (forced):
// the drain doesn't spin, the sync returns, and other mail still comes.
func TestR5AlwaysOlderThreadNoSpin(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	a.SyncAll(context.Background())
	stuck := addMails(g, 1, time.Now().Add(-2*time.Hour))[0]
	mustSync(t, a)
	db, err := sql.Open("sqlite", "file:"+a.Paths.DB()+"?_pragma=busy_timeout(10000)")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE threads SET version=1000000000 WHERE id=?`, stuck); err != nil {
		t.Fatal(err)
	}
	db.Close()
	_ = a.Store.AddPending("work", []string{stuck}, true)
	others := addMails(g, 5, time.Now().Add(-time.Hour))
	before := countRequests(g, threadGets)
	start := time.Now()
	for i := 0; i < 5; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		_, err := a.SyncMail(ctx, "work")
		cancel()
		if err != nil {
			t.Fatalf("sync %d: %v", i, err)
		}
	}
	if time.Since(start) > 10*time.Second {
		t.Fatalf("5 syncs took %s", time.Since(start))
	}
	gets := countRequests(g, threadGets) - before
	for _, id := range others {
		if !a.Store.HasThread("work", id) {
			t.Fatal("other mail held up")
		}
	}
	acc, _ := a.Store.Account("work")
	t.Logf("5 syncs: %d thread downloads, still pending=%d, set aside=%d, mail_synced moved=%v, wait=%q err=%q",
		gets, a.Store.PendingCount("work"), a.Store.SetAside("work"), time.Since(time.UnixMilli(acc.MailSynced)) < 10*time.Second, acc.MailWait, acc.LastError)
	if gets > 5+5 {
		t.Errorf("the stuck thread was downloaded more than once a sync: %d downloads", gets)
	}
}

// Many threads, each dropped once (a peek raised their versions while the
// drain's downloads were in flight): each is fetched again next sync and
// the queue ends empty; drain "done" only then.
func TestR5ManyDroppedOnceThenDone(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	a.SyncAll(context.Background())
	ids := addMails(g, 30, time.Now().Add(-time.Hour))
	mustSync(t, a)
	// replies to all 30 (queued), and versions here pushed past what Gmail
	// will send this time
	for _, id := range ids {
		g.AddMail(fake.Message{ThreadID: id, From: "R <r@example.com>", To: "you@example.com", Subject: "re", Body: "r", Labels: []string{"INBOX", "UNREAD"}})
	}
	db, _ := sql.Open("sqlite", "file:"+a.Paths.DB()+"?_pragma=busy_timeout(10000)")
	_, _ = db.Exec(`UPDATE threads SET version=version+100000`)
	acc0, _ := a.Store.Account("work")
	_, err := a.SyncMail(context.Background(), "work")
	acc1, _ := a.Store.Account("work")
	if err != nil || a.Store.PendingCount("work") != 30 || acc1.MailSynced != acc0.MailSynced {
		t.Fatalf("after drops: err %v pending %d (want 30), synced moved %v", err, a.Store.PendingCount("work"), acc1.MailSynced != acc0.MailSynced)
	}
	_, _ = db.Exec(`UPDATE threads SET version=0`)
	db.Close()
	mustSync(t, a)
	for _, id := range ids {
		if msgs, _ := a.Store.Messages("work", id); len(msgs) != 2 {
			t.Fatalf("%s: %d messages", id, len(msgs))
		}
	}
	acc2, _ := a.Store.Account("work")
	if a.Store.PendingCount("work") != 0 || acc2.MailSynced == acc1.MailSynced {
		t.Fatalf("not done: pending %d", a.Store.PendingCount("work"))
	}
	_ = os.Getenv
}
