package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Theyashsawarkar/narada/internal/fake"
)

// A download that lands after a newer label-only change is dropped (its
// version is older) — but it is also taken off the download queue, so the
// new message the queue was waiting for never arrives.
func TestR4DroppedStaleCopyMustNotDequeue(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	a.SyncAll(context.Background())
	m1 := addMails(g, 1, time.Now().Add(-time.Hour))[0]
	mustSync(t, a)
	if _, err := a.Client("work"); err != nil {
		t.Fatal(err)
	}
	direct := os.Getenv("NARADA_GOOGLE_URL")
	gt := newGate(g, func(r *http.Request) bool { return r.Method == "GET" && r.URL.Path == threadPath(m1) })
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

	// a reply lands in the thread (messagesAdded)
	m2 := g.AddMail(fake.Message{ThreadID: m1, From: "R <r@example.com>", To: "you@example.com", Subject: "re", Body: "reply",
		Labels: []string{"INBOX", "UNREAD"}, Date: time.Now()})
	done := make(chan struct{})
	go func() { b.refetchNow("work", []string{m1}); close(done) }()
	<-gt.captured // B has a copy with the reply, version v1
	// Gmail slows A's downloads of this thread down for now
	g.SetFault(func(method, path string) (int, string) {
		if method == "GET" && path == threadPath(m1) {
			return 429, fake.RateLimit
		}
		return 0, ""
	})
	gmailModify(t, []string{m1}, []string{"STARRED"}, nil) // a label change, v2 > v1
	_, _ = a.SyncMail(context.Background(), "work")        // applies v2, queues the thread (reply), download refused
	if !a.Store.HasPending("work", m1) {
		t.Fatal("setup: thread not queued for its new message")
	}
	close(gt.release)
	<-done // B's v1 copy: dropped as older...
	g.SetFault(nil)
	for i := 0; i < 3; i++ {
		_, _ = a.SyncMail(context.Background(), "work")
	}
	msgs, _ := a.Store.Messages("work", m1)
	have := false
	for _, m := range msgs {
		have = have || m.ID == m2
	}
	if !have {
		t.Errorf("the reply %s never arrived: the dropped stale copy took the thread off the queue (pending=%v, %d messages here)",
			m2, a.Store.HasPending("work", m1), len(msgs))
	}
	_ = strings.Contains
}
