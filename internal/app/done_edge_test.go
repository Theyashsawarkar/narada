package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Theyashsawarkar/narada/internal/fake"
	"github.com/Theyashsawarkar/narada/internal/store"
)

// gateServer holds a GET of one thread *before* Gmail answers it (the
// download has started; Gmail answers with whatever it has on release).
func gateServer(t *testing.T, g *fake.Server, thread string) (*App, *atomic.Bool, chan struct{}, chan struct{}) {
	t.Helper()
	var hold atomic.Bool
	got := make(chan struct{}, 8)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hold.Load() && r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/threads/"+thread) {
			got <- struct{}{}
			<-release
		}
		g.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("NARADA_GOOGLE_URL", srv.URL)
	t.Setenv("NARADA_HOME", t.TempDir())
	a, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	a.Config.UndoSeconds = 0
	_ = a.Store.AddAccount(store.Account{Name: "work", Chat: true})
	return a, &hold, got, release
}

func zz4Same(t *testing.T, a *App, g *fake.Server, th string, labs ...string) {
	t.Helper()
	gm, l := gmailLabels(g, th), zzLocal(t, a, "work", th)
	for _, lab := range labs {
		if slices.Contains(gm, lab) != slices.Contains(l, lab) {
			t.Errorf("%s %s: Gmail %v, here %v (%s)", th, lab, gm, l, zzStates(a))
		}
	}
}

// Several of narada's changes reach Gmail while a download (answered
// before them) is in flight: laid on again in order, the last word wins.
func TestZZ4SeveralDoneInOrder(t *testing.T) {
	quickLimits(t)
	g := fake.New()
	g.Seed()
	a, hold, got, release := heldServer(t, g, "t-ci")
	ctx := context.Background()
	a.SyncAll(ctx)
	g.AddMail(fake.Message{ThreadID: "t-ci", From: "ci <ci@example.com>", Subject: "again", Body: "x", Labels: []string{"INBOX", "UNREAD"}, Date: time.Now()})
	hold.Store(true)
	done := make(chan struct{})
	go func() { _, _ = a.SyncMail(ctx, "work"); close(done) }()
	<-got
	for _, f := range []func() error{
		func() error { return a.Archive(ctx, "work", "t-ci") },
		func() error { return a.Star(ctx, "work", "t-ci", true) },
		func() error { return a.Unarchive(ctx, "work", "t-ci") },
		func() error { return a.MarkRead(ctx, "work", "t-ci", true) },
		func() error { return a.Star(ctx, "work", "t-ci", false) },
		func() error { return a.Trash(ctx, "work", "t-ci") },
		func() error { return a.Untrash(ctx, "work", "t-ci") },
	} {
		if err := f(); err != nil {
			t.Fatal(err)
		}
	}
	close(release)
	<-done
	a.bg.Wait()
	zz4Same(t, a, g, "t-ci", "INBOX", "STARRED", "UNREAD", "TRASH")
}

// A change only partly done (one thread went, the other waits): the
// thread that went is no longer queued; a download from before it must
// still keep it.
func TestZZ4PartlyDoneChange(t *testing.T) {
	quickLimits(t)
	g := fake.New()
	g.Seed()
	a, hold, got, release := heldServer(t, g, "t-ci")
	ctx := context.Background()
	a.SyncAll(ctx)
	g.AddMail(fake.Message{ThreadID: "t-ci", From: "ci <ci@example.com>", Subject: "again", Body: "x", Labels: []string{"INBOX", "UNREAD"}, Date: time.Now()})
	g.SetFault(func(m, p string) (int, string) {
		if strings.HasSuffix(p, "/t-priya/modify") {
			return 503, "backend error"
		}
		return 0, ""
	})
	hold.Store(true)
	done := make(chan struct{})
	go func() { _, _ = a.SyncMail(ctx, "work"); close(done) }()
	<-got
	if err := a.MailVerb(ctx, "work", "archive", []string{"t-ci", "t-priya"}); !IsQueued(err) {
		t.Fatalf("partial: %v", err)
	}
	close(release)
	<-done
	a.bg.Wait()
	zz4Same(t, a, g, "t-ci", "INBOX")
}

// Another device changes the thread after narada's change went and
// before the download is answered: Gmail's copy already has both, and
// laying narada's change on again undoes the other device's.
func TestZZ4OtherDeviceAfterDoneChange(t *testing.T) {
	quickLimits(t)
	g := fake.New()
	g.Seed()
	a, hold, got, release := gateServer(t, g, "t-ci")
	ctx := context.Background()
	a.SyncAll(ctx)
	g.AddMail(fake.Message{ThreadID: "t-ci", From: "ci <ci@example.com>", Subject: "again", Body: "x", Labels: []string{"INBOX", "UNREAD"}, Date: time.Now()})
	hold.Store(true)
	done := make(chan struct{})
	go func() { _, _ = a.SyncMail(ctx, "work"); close(done) }()
	<-got // the download has started
	if err := a.Archive(ctx, "work", "t-ci"); err != nil {
		t.Fatal(err)
	}
	zzPhone(g, "t-ci", []string{"INBOX"}, nil) // the phone moves it back to the inbox
	close(release)
	<-done
	a.bg.Wait()
	zz4Same(t, a, g, "t-ci", "INBOX")
	hold.Store(false)
	_, _ = a.SyncMail(ctx, "work")
	t.Logf("after the next sync: here %v, Gmail %v", zzLocal(t, a, "work", "t-ci"), gmailLabels(g, "t-ci"))
}

// Old records are pruned; a refused or still-queued change is never
// recorded as done; records are per account.
func TestZZ4DoneRecords(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	db := zzDB(t, a)
	_, _ = db.Exec(`INSERT INTO mail_done(account,thread_id,op,add_labels,remove_labels,done_at) VALUES('work','old','modify','[]','[]',?)`,
		time.Now().Add(-16*time.Minute).UnixMilli())
	g.SetFault(func(m, p string) (int, string) {
		if strings.HasSuffix(p, "/t-ci/modify") {
			return 400, "Invalid label"
		}
		if strings.HasSuffix(p, "/t-priya/modify") {
			return 503, "backend error"
		}
		return 0, ""
	})
	_ = a.Modify(ctx, "work", "t-ci", []string{"Label_9"}, nil) // refused
	_ = a.Archive(ctx, "work", "t-priya")                       // queued
	g.SetFault(nil)
	ids := addMails(g, 1, time.Now().Add(-time.Hour))
	a.SyncAll(ctx)
	_ = a.Archive(ctx, "work", ids[0]) // done: prunes
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM mail_done WHERE thread_id='old'`).Scan(&n)
	if n != 0 {
		t.Error("a 16-minute-old record was kept")
	}
	if d := a.Store.DoneSince("work", "t-ci", 0, 0); len(d) != 0 {
		t.Errorf("refused change recorded as done: %+v", d)
	}
	if d := a.Store.DoneSince("work", "t-priya", 0, 0); len(d) != 0 {
		t.Errorf("queued change recorded as done: %+v", d)
	}
	if d := a.Store.DoneSince("home", ids[0], 0, 0); len(d) != 0 {
		t.Errorf("another account sees it: %+v", d)
	}
	if d := a.Store.DoneSince("work", ids[0], 0, 0); len(d) != 1 {
		t.Errorf("done change: %+v", d)
	}
}
