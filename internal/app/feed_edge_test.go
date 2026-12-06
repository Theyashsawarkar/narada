package app

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Theyashsawarkar/narada/internal/fake"
	"github.com/Theyashsawarkar/narada/internal/store"
)

// gmailModify changes labels at the fake Gmail as another device would.
func gmailModify(t *testing.T, msgIDs []string, add, remove []string) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"ids": msgIDs, "addLabelIds": add, "removeLabelIds": remove})
	resp, err := http.Post(os.Getenv("NARADA_GOOGLE_URL")+"/gmail/v1/users/me/messages/batchModify", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
}

// gate passes requests to the fake, except the first one matching: its
// answer is taken from the fake at once, then held until release.
type gate struct {
	h        http.Handler
	match    func(*http.Request) bool
	used     atomic.Bool
	captured chan struct{}
	release  chan struct{}
}

func newGate(h http.Handler, match func(*http.Request) bool) *gate {
	return &gate{h: h, match: match, captured: make(chan struct{}), release: make(chan struct{})}
}

func (g *gate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !g.match(r) || !g.used.CompareAndSwap(false, true) {
		g.h.ServeHTTP(w, r)
		return
	}
	rec := httptest.NewRecorder()
	g.h.ServeHTTP(rec, r)
	close(g.captured)
	<-g.release
	for k, v := range rec.Header() {
		w.Header()[k] = v
	}
	w.WriteHeader(rec.Code)
	_, _ = w.Write(rec.Body.Bytes())
}

func threadHas(a *App, id, label string) bool {
	th, err := a.Store.Thread("work", id)
	return err == nil && slices.Contains(th.Labels, label)
}

func gmailHas(g *fake.Server, thread, label string) bool {
	return slices.Contains(gmailLabels(g, thread), label)
}

// A label-only change is applied without downloading the thread.
func TestR2LabelOnlyChangeNoDownload(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	a.SyncAll(context.Background())
	id := addMails(g, 1, time.Now().Add(-time.Hour))[0]
	mustSync(t, a)
	before := countRequests(g, threadGets)
	gmailModify(t, []string{id}, []string{"STARRED"}, []string{"UNREAD"})
	mustSync(t, a)
	if n := countRequests(g, threadGets) - before; n != 0 {
		t.Errorf("label-only change downloaded %d threads", n)
	}
	if !threadHas(a, id, "STARRED") || threadHas(a, id, "UNREAD") {
		t.Fatalf("labels: %v", mustThread(a, id).Labels)
	}
}

func mustThread(a *App, id string) store.Thread { th, _ := a.Store.Thread("work", id); return th }

// A label change on a message not here downloads its thread.
func TestR2LabelChangeForMessageNotHere(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	a.SyncAll(context.Background())
	// a thread older than the first sync window: not here
	old := g.AddMail(fake.Message{From: "Old <o@example.com>", To: "you@example.com", Subject: "old", Body: "x",
		Labels: []string{"INBOX"}, Date: time.Now().Add(-400 * 24 * time.Hour)})
	_ = a.Store.SetHistoryID("work", "") // pretend it never showed in the feed
	mustSync(t, a)
	a.Store.DeleteThread("work", old)
	acc, _ := a.Store.Account("work")
	_ = acc
	gmailModify(t, []string{old}, []string{"STARRED"}, nil)
	mustSync(t, a)
	if !threadHas(a, old, "STARRED") {
		t.Fatalf("thread not downloaded after a label change on a message not here: here=%v", a.Store.HasThread("work", old))
	}
}

// A queued change (Gmail is down for modifies) is laid over Gmail's own
// label news for the thread: the screen keeps what you did.
func TestR2OverlayKeepsQueuedChange(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	a.SyncAll(context.Background())
	id := addMails(g, 1, time.Now().Add(-time.Hour))[0]
	mustSync(t, a)
	g.SetFault(func(method, path string) (int, string) {
		if method == "POST" && strings.Contains(path, "/modify") && !strings.Contains(path, "batchModify") {
			return 503, "down"
		}
		return 0, ""
	})
	_ = a.ChangeMail(context.Background(), "work", store.OpModify, []string{id}, nil, []string{"INBOX"}) // archive, queued
	if threadHas(a, id, "INBOX") {
		t.Fatal("setup: archive not shown")
	}
	gmailModify(t, []string{id}, []string{"STARRED"}, []string{"UNREAD"}) // another device
	mustSync(t, a)
	if threadHas(a, id, "INBOX") || !threadHas(a, id, "STARRED") || threadHas(a, id, "UNREAD") {
		t.Fatalf("after the feed: %v (want archived, starred, read)", mustThread(a, id).Labels)
	}
	// trash queued, then the feed says a label was added
	_ = a.ChangeMail(context.Background(), "work", store.OpTrash, []string{id}, nil, nil)
	gmailModify(t, []string{id}, []string{"Label_1"}, nil)
	mustSync(t, a)
	if !threadHas(a, id, "TRASH") || !threadHas(a, id, "Label_1") {
		t.Fatalf("queued trash lost under feed: %v", mustThread(a, id).Labels)
	}
}

// Trash / spam of one message in a two-message thread: the labels applied
// from the feed equal what a download of the thread gives.
func TestR2TrashSpamSemanticsMatchDownload(t *testing.T) {
	quickLimits(t)
	for _, bin := range []string{"TRASH", "SPAM"} {
		t.Run(bin, func(t *testing.T) {
			a, g := setup(t)
			a.SyncAll(context.Background())
			root := g.AddMail(fake.Message{From: "A <a@example.com>", To: "you@example.com", Subject: "s", Body: "1", Labels: []string{"INBOX", "UNREAD", "STARRED"}, Date: time.Now().Add(-2 * time.Hour)})
			second := g.AddMail(fake.Message{ThreadID: root, From: "B <b@example.com>", To: "you@example.com", Subject: "s", Body: "2", Labels: []string{"INBOX", "Label_1"}, Date: time.Now().Add(-time.Hour)})
			mustSync(t, a)
			check := func(step string) {
				fed := mustThread(a, root).Labels
				_ = a.Store.AddPending("work", []string{root}, false)
				mustSync(t, a) // a download, for the truth
				got := mustThread(a, root).Labels
				fed, got = slices.Sorted(slices.Values(fed)), slices.Sorted(slices.Values(got))
				if !slices.Equal(fed, got) {
					t.Errorf("%s: from the feed %v, from a download %v", step, fed, got)
				}
			}
			gmailModify(t, []string{root}, []string{bin}, []string{"INBOX"})
			mustSync(t, a)
			check("one message in " + bin)
			gmailModify(t, []string{second}, []string{bin}, []string{"INBOX"})
			mustSync(t, a)
			check("both messages in " + bin)
			gmailModify(t, []string{root}, []string{"INBOX"}, []string{bin})
			mustSync(t, a)
			check("one back out of " + bin)
		})
	}
}

// messagesDeleted: the thread is downloaded again, the deleted message
// goes; the last message deleted removes the thread.
func TestR2MessagesDeleted(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	a.SyncAll(context.Background())
	root := g.AddMail(fake.Message{From: "A <a@example.com>", To: "you@example.com", Subject: "s", Body: "1", Labels: []string{"INBOX"}, Date: time.Now().Add(-2 * time.Hour)})
	second := g.AddMail(fake.Message{ThreadID: root, From: "B <b@example.com>", To: "you@example.com", Subject: "s", Body: "2", Labels: []string{"INBOX"}, Date: time.Now().Add(-time.Hour)})
	mustSync(t, a)
	// the change feed: crafted (the fake doesn't delete)
	var deleted []map[string]string
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/gmail/v1/users/me/history" {
			mu.Lock()
			defer mu.Unlock()
			var hs []any
			for _, m := range deleted {
				hs = append(hs, map[string]any{"id": "999", "messages": []any{m}, "messagesDeleted": []any{map[string]any{"message": m}}})
			}
			deleted = nil
			_ = json.NewEncoder(w).Encode(map[string]any{"history": hs, "historyId": "999"})
			return
		}
		g.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("NARADA_GOOGLE_URL", srv.URL)
	a.ForgetClient("work")
	drop := func(id string) {
		mu.Lock()
		g.Messages = slices.DeleteFunc(g.Messages, func(m *fake.Message) bool { return m.ID == id })
		deleted = append(deleted, map[string]string{"id": id, "threadId": root})
		mu.Unlock()
	}
	drop(second)
	mustSync(t, a)
	msgs, _ := a.Store.Messages("work", root)
	if len(msgs) != 1 {
		t.Fatalf("after one deleted: %d messages here", len(msgs))
	}
	drop(root)
	mustSync(t, a)
	if a.Store.HasThread("work", root) || a.Store.PendingCount("work") != 0 {
		t.Fatalf("after all deleted: here=%v pending=%d", a.Store.HasThread("work", root), a.Store.PendingCount("work"))
	}
}

// A download in another narada (a refetch after a refused change) that
// started before a label change and lands after the sync applied that
// change must not leave the local copy wrong for good.
func TestR2StaleRefetchAfterAppliedLabelChange(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	a.SyncAll(context.Background())
	id := addMails(g, 1, time.Now().Add(-time.Hour))[0]
	mustSync(t, a)
	if _, err := a.Client("work"); err != nil {
		t.Fatal(err)
	}
	direct := os.Getenv("NARADA_GOOGLE_URL")
	gt := newGate(g, func(r *http.Request) bool { return r.Method == "GET" && r.URL.Path == threadPath(id) })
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
	t.Setenv("NARADA_GOOGLE_URL", direct)
	done := make(chan struct{})
	go func() { b.refetchNow("work", []string{id}); close(done) }()
	<-gt.captured // B has Gmail's answer: still UNREAD
	gmailModify(t, []string{id}, nil, []string{"UNREAD"})
	mustSync(t, a) // applies "read", moves the history id on
	close(gt.release)
	<-done
	mustSync(t, a)
	mustSync(t, a)
	if threadHas(a, id, "UNREAD") != gmailHas(g, id, "UNREAD") {
		t.Errorf("local copy says unread=%v, Gmail unread=%v, and no later sync fixes it", threadHas(a, id, "UNREAD"), gmailHas(g, id, "UNREAD"))
	}
}

// The peek in a mail change applies an old snapshot of the feed after a
// sync applied newer changes to the same message.
func TestR2StalePeekAfterSync(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	a.SyncAll(context.Background())
	ids := addMails(g, 4, time.Now().Add(-time.Hour))
	mustSync(t, a)
	m := ids[0]
	if _, err := a.Client("work"); err != nil {
		t.Fatal(err)
	}
	direct := os.Getenv("NARADA_GOOGLE_URL")
	gt := newGate(g, func(r *http.Request) bool { return r.Method == "GET" && r.URL.Path == "/gmail/v1/users/me/history" })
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
	t.Setenv("NARADA_GOOGLE_URL", direct)
	gmailModify(t, []string{m}, nil, []string{"UNREAD"}) // c1: read on the phone
	done := make(chan error, 1)
	go func() {
		done <- b.ChangeMail(context.Background(), "work", store.OpModify, ids[1:], []string{"STARRED"}, nil)
	}()
	<-gt.captured                                        // B's peek holds c1
	gmailModify(t, []string{m}, []string{"UNREAD"}, nil) // c2: unread again
	mustSync(t, a)                                       // applies c1, c2; history moves past both
	if !threadHas(a, m, "UNREAD") {
		t.Fatal("setup: sync didn't apply c2")
	}
	close(gt.release)
	if err := <-done; err != nil {
		t.Logf("change: %v", err)
	}
	mustSync(t, a)
	mustSync(t, a)
	if threadHas(a, m, "UNREAD") != gmailHas(g, m, "UNREAD") {
		t.Errorf("local unread=%v, Gmail unread=%v: the peek's old snapshot overwrote newer state for good",
			threadHas(a, m, "UNREAD"), gmailHas(g, m, "UNREAD"))
	}
}

// The peek never moves the history id; the next sync still sees the
// changes and nothing is downloaded twice for label-only news.
func TestR2PeekKeepsHistoryID(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	a.SyncAll(context.Background())
	ids := addMails(g, 4, time.Now().Add(-time.Hour))
	mustSync(t, a)
	gmailModify(t, []string{ids[0]}, []string{"STARRED"}, nil)
	newOne := addMails(g, 1, time.Now())[0]
	h0, _ := a.Store.Account("work")
	if err := a.ChangeMail(context.Background(), "work", store.OpModify, ids[1:], nil, []string{"UNREAD"}); err != nil {
		t.Fatal(err)
	}
	h1, _ := a.Store.Account("work")
	if h0.HistoryID != h1.HistoryID {
		t.Fatalf("peek moved the history id %s -> %s", h0.HistoryID, h1.HistoryID)
	}
	if !threadHas(a, ids[0], "STARRED") {
		t.Error("peek didn't apply the label change")
	}
	mustSync(t, a)
	if !a.Store.HasThread("work", newOne) || a.Store.PendingCount("work") != 0 {
		t.Fatal("new mail not in after the peek + sync")
	}
	for _, id := range ids[1:] {
		if threadHas(a, id, "UNREAD") || gmailHas(g, id, "UNREAD") {
			t.Fatalf("%s still unread", id)
		}
	}
}

// Two narada processes: one syncing (applying the feed), one changing mail
// many times (peeks): ends consistent with Gmail.
func TestR2TwoProcessesApplyTheFeed(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	a.SyncAll(context.Background())
	ids := addMails(g, 12, time.Now().Add(-time.Hour))
	mustSync(t, a)
	b, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(2)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			_, _ = a.SyncMail(context.Background(), "work")
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			lbl := []string{"STARRED"}
			if i%2 == 0 {
				_ = b.ChangeMail(context.Background(), "work", store.OpModify, ids[:6], lbl, nil)
			} else {
				_ = b.ChangeMail(context.Background(), "work", store.OpModify, ids[:6], nil, lbl)
			}
			gmailModify(t, []string{ids[6+i%6]}, []string{"Label_1"}, []string{"UNREAD"})
		}
	}()
	time.Sleep(1500 * time.Millisecond)
	close(stop)
	wg.Wait()
	b.FlushMailChanges(context.Background())
	mustSync(t, a)
	for _, id := range ids {
		for _, l := range []string{"STARRED", "UNREAD", "Label_1", "INBOX"} {
			if threadHas(a, id, l) != gmailHas(g, id, l) {
				t.Errorf("%s %s: local %v Gmail %v", id, l, threadHas(a, id, l), gmailHas(g, id, l))
			}
		}
	}
}
