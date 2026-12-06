package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Theyashsawarkar/narada/internal/fake"
	"github.com/Theyashsawarkar/narada/internal/store"
)

// hookServer: a GET of `thread` waits for release before Gmail answers;
// onProfile (when set) runs once before Gmail answers the next profile
// call; profileFail makes profile calls fail.
type hookServer struct {
	a           *App
	hold        atomic.Bool
	got         chan struct{}
	release     chan struct{}
	onProfile   atomic.Pointer[func()]
	profileFail atomic.Bool
}

func newHookServer(t *testing.T, g *fake.Server, thread string) *hookServer {
	t.Helper()
	h := &hookServer{got: make(chan struct{}, 8), release: make(chan struct{})}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h.hold.Load() && r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/threads/"+thread) {
			h.got <- struct{}{}
			<-h.release
		}
		if strings.HasSuffix(r.URL.Path, "/profile") {
			if h.profileFail.Load() {
				w.WriteHeader(503)
				_, _ = w.Write([]byte(`{"error":{"message":"backend error"}}`))
				return
			}
			if f := h.onProfile.Swap(nil); f != nil {
				(*f)()
			}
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
	h.a = a
	return h
}

// startDownload makes the next sync download t-ci and holds it.
func (h *hookServer) startDownload(t *testing.T, g *fake.Server) chan struct{} {
	g.AddMail(fake.Message{ThreadID: "t-ci", From: "ci <ci@example.com>", Subject: "again", Body: "x", Labels: []string{"INBOX", "UNREAD"}, Date: time.Now()})
	h.hold.Store(true)
	done := make(chan struct{})
	go func() { _, _ = h.a.SyncMail(context.Background(), "work"); close(done) }()
	<-h.got
	return done
}

func (h *hookServer) finish(done chan struct{}) {
	close(h.release)
	<-done
	h.a.bg.Wait()
}

// The phone changes the thread before narada's change: the copy has
// both; nothing to lay on (and laying on would be harmless).
func TestZZ5PhoneBefore(t *testing.T) {
	quickLimits(t)
	g := fake.New()
	g.Seed()
	h := newHookServer(t, g, "t-ci")
	ctx := context.Background()
	h.a.SyncAll(ctx)
	done := h.startDownload(t, g)
	zzPhone(g, "t-ci", []string{"STARRED"}, nil)
	if err := h.a.Archive(ctx, "work", "t-ci"); err != nil {
		t.Fatal(err)
	}
	h.finish(done)
	zz4Same(t, h.a, g, "t-ci", "INBOX", "STARRED")
}

// The phone moves the thread back to the inbox in the moment between
// narada's archive and its read of Gmail's version, and something else
// in the mailbox changes too: the recorded version is past the phone's
// change, the copy (which has both) is older than it, so the archive is
// laid over the phone's unarchive.
func TestZZ5PhoneBetweenChangeAndVersionRead(t *testing.T) {
	quickLimits(t)
	g := fake.New()
	g.Seed()
	h := newHookServer(t, g, "t-ci")
	ctx := context.Background()
	h.a.SyncAll(ctx)
	done := h.startDownload(t, g)
	f := func() {
		zzPhone(g, "t-ci", []string{"INBOX"}, nil)
		zzPhone(g, "t-priya", []string{"Label_1"}, nil) // unrelated mailbox activity
	}
	h.onProfile.Store(&f)
	if err := h.a.Archive(ctx, "work", "t-ci"); err != nil {
		t.Fatal(err)
	}
	h.finish(done)
	zz4Same(t, h.a, g, "t-ci", "INBOX")
	h.hold.Store(false)
	_, _ = h.a.SyncMail(ctx, "work")
	t.Logf("after the next sync: here %v, Gmail %v", zzLocal(t, h.a, "work", "t-ci"), gmailLabels(g, "t-ci"))
}

// The version read after the change fails (Gmail busy): version 0, so
// the time rule alone decides, and D1 is back.
func TestZZ5VersionReadFails(t *testing.T) {
	quickLimits(t)
	g := fake.New()
	g.Seed()
	h := newHookServer(t, g, "t-ci")
	ctx := context.Background()
	h.a.SyncAll(ctx)
	done := h.startDownload(t, g)
	h.profileFail.Store(true)
	if err := h.a.Archive(ctx, "work", "t-ci"); err != nil {
		t.Fatal(err)
	}
	h.profileFail.Store(false)
	zzPhone(g, "t-ci", []string{"INBOX"}, nil)
	h.finish(done)
	zz4Same(t, h.a, g, "t-ci", "INBOX")
	h.hold.Store(false)
	_, _ = h.a.SyncMail(ctx, "work")
	t.Logf("after the next sync: here %v, Gmail %v", zzLocal(t, h.a, "work", "t-ci"), gmailLabels(g, "t-ci"))
}

// Batch: several steps of 3 threads; the held thread is in the first
// batch; the phone changes it after the change. And the download from
// before the change (no phone) keeps the change.
func TestZZ5BatchSteps(t *testing.T) {
	for _, phone := range []bool{false, true} {
		name := "nophone"
		if phone {
			name = "phone"
		}
		t.Run(name, func(t *testing.T) {
			quickLimits(t)
			old := batchIDs
			batchIDs = 3
			t.Cleanup(func() { batchIDs = old })
			g := fake.New()
			g.Seed()
			h := newHookServer(t, g, "t-ci")
			ctx := context.Background()
			ids := addMails(g, 8, time.Now().Add(-2*time.Hour))
			h.a.SyncAll(ctx)
			done := h.startDownload(t, g)
			all := append([]string{"t-ci"}, ids...)
			if err := h.a.MailVerb(ctx, "work", "archive", all); err != nil {
				t.Fatalf("%v (%s)", err, zzStates(h.a))
			}
			if phone {
				zzPhone(g, "t-ci", []string{"INBOX"}, nil)
			}
			h.finish(done)
			zz4Same(t, h.a, g, "t-ci", "INBOX")
			for _, id := range ids {
				zz4Same(t, h.a, g, id, "INBOX")
			}
		})
	}
}

// Single-thread steps one after another (archive, star, unarchive) with
// the phone acting between narada's steps; download from before all.
func TestZZ5StepsInterleavedWithPhone(t *testing.T) {
	quickLimits(t)
	g := fake.New()
	g.Seed()
	h := newHookServer(t, g, "t-ci")
	ctx := context.Background()
	h.a.SyncAll(ctx)
	done := h.startDownload(t, g)
	_ = h.a.Archive(ctx, "work", "t-ci")
	zzPhone(g, "t-ci", nil, []string{"UNREAD"})
	_ = h.a.Star(ctx, "work", "t-ci", true)
	zzPhone(g, "t-ci", []string{"Label_1"}, nil)
	_ = h.a.Unarchive(ctx, "work", "t-ci")
	zzPhone(g, "t-ci", nil, []string{"STARRED"})
	h.finish(done)
	zz4Same(t, h.a, g, "t-ci", "INBOX", "UNREAD", "STARRED", "Label_1")
}
