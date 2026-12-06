package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Theyashsawarkar/narada/internal/fake"
)

func msgHas(a *App, thread, msg, label string) bool {
	ms, _ := a.Store.Messages("work", thread)
	for _, m := range ms {
		if m.ID == msg {
			return slices.Contains(m.Labels, label)
		}
	}
	return false
}

// Mark-read of what was shown waits in the queue (Gmail down for changes);
// a reply arrives: after the sync the reply stays unread, the shown one is
// read, the thread is unread; when Gmail takes the change it matches.
func TestR8ShownReadQueuedThenReply(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	a.SyncAll(context.Background())
	root := addMails(g, 1, time.Now().Add(-time.Hour))[0]
	mustSync(t, a)
	blocked := true
	g.SetFault(func(method, path string) (int, string) {
		if blocked && method == "POST" && (strings.Contains(path, "/modify") || strings.Contains(path, "batchModify")) {
			return 503, "down"
		}
		return 0, ""
	})
	shown, _ := a.Store.Messages("work", root)
	_ = a.MarkShownRead(context.Background(), "work", root, shown)
	g.SetFault(nil) // the change now waits out its retry delay in the queue
	_ = blocked
	if q, _ := a.Store.MailActionCounts("work"); q == 0 {
		t.Fatal("setup: change not queued")
	}
	reply := g.AddMail(fake.Message{ThreadID: root, From: "R <r@example.com>", To: "you@example.com", Subject: "re", Body: "r", Labels: []string{"INBOX", "UNREAD"}, Date: time.Now()})
	mustSync(t, a)
	if msgHas(a, root, root, "UNREAD") || !msgHas(a, root, reply, "UNREAD") || !threadHas(a, root, "UNREAD") {
		t.Fatalf("queued: shown unread=%v reply unread=%v thread %v", msgHas(a, root, root, "UNREAD"), msgHas(a, root, reply, "UNREAD"), mustThread(a, root).Labels)
	}
	// a label-only change from another device to the reply: overlay path
	gmailModify(t, []string{reply}, []string{"STARRED"}, nil)
	mustSync(t, a)
	if msgHas(a, root, root, "UNREAD") || !msgHas(a, root, reply, "UNREAD") || !threadHas(a, root, "UNREAD") || !threadHas(a, root, "STARRED") {
		t.Fatalf("after overlay: thread %v", mustThread(a, root).Labels)
	}
	acts, _ := a.Store.MailActions()
	for _, x := range acts {
		_, _ = a.Store.RetryMailAction(x.ID)
		_ = a.Store.DeferMailAction(x.ID, 0)
	}
	a.FlushMailChanges(context.Background())
	mustSync(t, a)
	gl := map[string][]string{}
	g2, _ := a.Store.Messages("work", root)
	for _, m := range g2 {
		gl[m.ID] = m.Labels
	}
	if slices.Contains(g.ThreadLabels(root), "UNREAD") == false {
		t.Fatal("Gmail: the reply was marked read too")
	}
	if msgHas(a, root, root, "UNREAD") || !msgHas(a, root, reply, "UNREAD") || !threadHas(a, root, "UNREAD") {
		t.Fatalf("after it went: %v", gl)
	}
}

// The change reached Gmail while a download of the thread (older, holding
// a reply) was in flight: laid again on the named message only.
func TestR8ShownReadDoneDuringDownload(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	a.SyncAll(context.Background())
	root := addMails(g, 1, time.Now().Add(-time.Hour))[0]
	mustSync(t, a)
	direct := os.Getenv("NARADA_GOOGLE_URL")
	gt := newGate(g, func(r *http.Request) bool { return r.Method == "GET" && r.URL.Path == threadPath(root) })
	gsrv := httptest.NewServer(gt)
	t.Cleanup(gsrv.Close)
	t.Setenv("NARADA_GOOGLE_URL", gsrv.URL)
	a.ForgetClient("work")
	if _, err := a.Client("work"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NARADA_GOOGLE_URL", direct)
	reply := g.AddMail(fake.Message{ThreadID: root, From: "R <r@example.com>", To: "you@example.com", Subject: "re", Body: "r", Labels: []string{"INBOX", "UNREAD"}, Date: time.Now()})
	done := make(chan struct{})
	go func() { _, _ = a.SyncMail(context.Background(), "work"); close(done) }()
	<-gt.captured // the copy: both unread
	shown, _ := a.Store.Messages("work", root)
	if err := a.MarkShownRead(context.Background(), "work", root, shown); err != nil {
		t.Logf("mark: %v", err)
	}
	close(gt.release)
	<-done
	mustSync(t, a)
	if msgHas(a, root, root, "UNREAD") || !msgHas(a, root, reply, "UNREAD") || !threadHas(a, root, "UNREAD") {
		t.Fatalf("shown unread=%v reply unread=%v thread %v", msgHas(a, root, root, "UNREAD"), msgHas(a, root, reply, "UNREAD"), mustThread(a, root).Labels)
	}
	if !slices.Contains(g.ThreadLabels(root), "UNREAD") {
		t.Fatal("Gmail: reply marked read")
	}
}
