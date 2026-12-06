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

// srv6: a GET of t-ci is answered by Gmail at once (early) or on release
// (late), and delivered on release; profile calls can fail or run a hook.
type srv6 struct {
	a           *App
	hold, early atomic.Bool
	got         chan struct{}
	release     chan struct{}
	onProfile   atomic.Pointer[func()]
	profileFail atomic.Bool
}

func newSrv6(t *testing.T, g *fake.Server) *srv6 {
	t.Helper()
	h := &srv6{got: make(chan struct{}, 8), release: make(chan struct{})}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h.hold.Load() && r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/threads/t-ci") {
			if h.early.Load() {
				rec := httptest.NewRecorder()
				g.ServeHTTP(rec, r)
				h.got <- struct{}{}
				<-h.release
				for k, v := range rec.Header() {
					w.Header()[k] = v
				}
				w.WriteHeader(rec.Code)
				_, _ = w.Write(rec.Body.Bytes())
				return
			}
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

func (h *srv6) start(g *fake.Server, early bool) chan struct{} {
	g.AddMail(fake.Message{ThreadID: "t-ci", From: "ci <ci@example.com>", Subject: "again", Body: "x", Labels: []string{"INBOX", "UNREAD"}, Date: time.Now()})
	h.early.Store(early)
	h.hold.Store(true)
	done := make(chan struct{})
	go func() { _, _ = h.a.SyncMail(context.Background(), "work"); close(done) }()
	<-h.got
	return done
}

func (h *srv6) finish(done chan struct{}) { close(h.release); <-done; h.a.bg.Wait() }

func (h *srv6) resync(t *testing.T, g *fake.Server) {
	h.hold.Store(false)
	_, _ = h.a.SyncMail(context.Background(), "work")
	t.Logf("after the next sync: here %v, Gmail %v", zzLocal(t, h.a, "work", "t-ci"), gmailLabels(g, "t-ci"))
}

// Batch archive; a download answered before it lands after it; the
// profile read after the batch fails: version 0 is "never laid on
// again", so the copy from before the archive wins here.
func TestZZ6BatchVersionReadFailsOlderCopy(t *testing.T) {
	quickLimits(t)
	g := fake.New()
	g.Seed()
	h := newSrv6(t, g)
	ctx := context.Background()
	ids := addMails(g, 3, time.Now().Add(-2*time.Hour))
	h.a.SyncAll(ctx)
	done := h.start(g, true)
	h.profileFail.Store(true)
	if err := h.a.MailVerb(ctx, "work", "archive", append([]string{"t-ci"}, ids...)); err != nil {
		t.Fatal(err)
	}
	h.profileFail.Store(false)
	h.finish(done)
	zz4Same(t, h.a, g, "t-ci", "INBOX")
	h.resync(t, g)
}

// Batch archive; the phone puts t-ci back in the inbox (and something
// else changes) before narada reads the profile: the batch's version is
// past the phone's change, so the archive is laid over it.
func TestZZ6BatchPhoneBeforeVersionRead(t *testing.T) {
	quickLimits(t)
	g := fake.New()
	g.Seed()
	h := newSrv6(t, g)
	ctx := context.Background()
	ids := addMails(g, 3, time.Now().Add(-2*time.Hour))
	h.a.SyncAll(ctx)
	done := h.start(g, false)
	f := func() {
		zzPhone(g, "t-ci", []string{"INBOX"}, nil)
		zzPhone(g, "t-priya", []string{"Label_1"}, nil)
	}
	h.onProfile.Store(&f)
	if err := h.a.MailVerb(ctx, "work", "archive", append([]string{"t-ci"}, ids...)); err != nil {
		t.Fatal(err)
	}
	h.finish(done)
	zz4Same(t, h.a, g, "t-ci", "INBOX")
	h.resync(t, g)
}

// Single steps: copy from before (early answer) keeps the change; the
// phone right after the change (late answer) wins; profile failures are
// irrelevant.
func TestZZ6SingleSteps(t *testing.T) {
	for _, c := range []struct {
		name         string
		early, phone bool
	}{{"early", true, false}, {"late-phone", false, true}} {
		t.Run(c.name, func(t *testing.T) {
			quickLimits(t)
			g := fake.New()
			g.Seed()
			h := newSrv6(t, g)
			ctx := context.Background()
			h.a.SyncAll(ctx)
			done := h.start(g, c.early)
			h.profileFail.Store(true)
			if err := h.a.Archive(ctx, "work", "t-ci"); err != nil {
				t.Fatal(err)
			}
			if c.phone {
				zzPhone(g, "t-ci", []string{"INBOX"}, nil)
			}
			h.finish(done)
			zz4Same(t, h.a, g, "t-ci", "INBOX")
		})
	}
}

// Batches in steps of 3, the phone acting between steps on a thread of
// the first step; download answered late.
func TestZZ6PhoneBetweenBatchSteps(t *testing.T) {
	quickLimits(t)
	old := batchIDs
	batchIDs = 3
	t.Cleanup(func() { batchIDs = old })
	g := fake.New()
	g.Seed()
	h := newSrv6(t, g)
	ctx := context.Background()
	ids := addMails(g, 8, time.Now().Add(-2*time.Hour))
	h.a.SyncAll(ctx)
	done := h.start(g, false)
	var n atomic.Int32
	var f func()
	f = func() {
		if n.Add(1) == 2 { // after the first batch's profile read, before the second's
			zzPhone(g, "t-ci", []string{"INBOX"}, nil)
		} else {
			h.onProfile.Store(&f)
		}
	}
	h.onProfile.Store(&f)
	if err := h.a.MailVerb(ctx, "work", "archive", append([]string{"t-ci"}, ids...)); err != nil {
		t.Fatal(err)
	}
	h.finish(done)
	zz4Same(t, h.a, g, "t-ci", "INBOX")
}

// A refetch of t-ci (after a refusal, nothing else in flight for it) is
// in flight when a new batch including t-ci goes: t-ci is here and not
// waiting to download, so it is batched; the batch's version comes from
// the profile. Variants: the profile read fails; the phone acts before
// the read.
func TestZZ6RefetchVsBatch(t *testing.T) {
	for _, mode := range []string{"profile-fails", "phone-before-read"} {
		t.Run(mode, func(t *testing.T) {
			quickLimits(t)
			g := fake.New()
			g.Seed()
			h := newSrv6(t, g)
			ctx := context.Background()
			ids := addMails(g, 3, time.Now().Add(-2*time.Hour))
			h.a.SyncAll(ctx)
			var refuse atomic.Bool
			refuse.Store(true)
			g.SetFault(func(m, p string) (int, string) {
				if refuse.Load() && strings.HasSuffix(p, "/t-ci/modify") {
					return 400, "Invalid label: Label_9"
				}
				return 0, ""
			})
			h.early.Store(mode == "profile-fails")
			h.hold.Store(true)
			_ = h.a.Modify(ctx, "work", "t-ci", []string{"Label_9"}, nil) // refused: refetch starts
			<-h.got
			refuse.Store(false)
			if mode == "profile-fails" {
				h.profileFail.Store(true)
			} else {
				f := func() {
					zzPhone(g, "t-ci", []string{"INBOX"}, nil)
					zzPhone(g, "t-priya", []string{"Label_1"}, nil)
				}
				h.onProfile.Store(&f)
			}
			if err := h.a.MailVerb(ctx, "work", "archive", append([]string{"t-ci"}, ids...)); err != nil {
				t.Fatalf("%v (%s)", err, zzStates(h.a))
			}
			h.profileFail.Store(false)
			close(h.release)
			h.a.bg.Wait()
			zz4Same(t, h.a, g, "t-ci", "INBOX")
			h.resync(t, g)
		})
	}
}
