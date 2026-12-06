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

// srv8: the first GET of `thread` is held; Gmail answers it on release
// (late: the copy has everything up to then) or at once (early).
type srv8 struct {
	hold, first, early, profileFail atomic.Bool
	thread                          atomic.Pointer[string]
	got                             chan struct{}
	release                         chan struct{}
}

func newSrv8(t *testing.T, g *fake.Server) (*App, *srv8) {
	t.Helper()
	h := &srv8{got: make(chan struct{}, 4), release: make(chan struct{})}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		th := h.thread.Load()
		if th != nil && h.hold.Load() && r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/threads/"+*th) && h.first.CompareAndSwap(false, true) {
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
		if h.profileFail.Load() && strings.HasSuffix(r.URL.Path, "/profile") {
			w.WriteHeader(503)
			_, _ = w.Write([]byte(`{"error":{"message":"backend error"}}`))
			return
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
	_ = a.Store.AddAccount(store.Account{Name: "work", Chat: true})
	return a, h
}

// R7-1's path with a late answer: the refetch's copy is answered after
// the batch archive (version 0) AND after the web moved the thread back
// to the inbox. The version-0 archive is laid on a copy that already has
// a newer change: here shows it archived, Gmail has it in the inbox.
func TestZZ8VersionZeroOverWebChange(t *testing.T) {
	quickLimits(t)
	g := fake.New()
	g.Seed()
	a, h := newSrv8(t, g)
	th := "t-ci"
	h.thread.Store(&th)
	ctx := context.Background()
	ids := addMails(g, 3, time.Now().Add(-2*time.Hour))
	a.SyncAll(ctx)
	var refuse atomic.Bool
	refuse.Store(true)
	g.SetFault(func(m, p string) (int, string) {
		if refuse.Load() && strings.HasSuffix(p, "/t-ci/modify") {
			return 400, "Invalid label: Label_9"
		}
		return 0, ""
	})
	h.hold.Store(true)
	_ = a.Modify(ctx, "work", "t-ci", []string{"Label_9"}, nil) // refused: refetch starts, held
	<-h.got
	refuse.Store(false)
	_, _ = a.SyncMail(ctx, "work") // downloads t-ci, clears the pending marker
	h.profileFail.Store(true)
	if err := a.MailVerb(ctx, "work", "archive", append([]string{"t-ci"}, ids...)); err != nil {
		t.Fatalf("%v (%s)", err, zzStates(a))
	}
	h.profileFail.Store(false)
	before := zzLocal(t, a, "work", "t-ci")
	zzPhone(g, "t-ci", []string{"INBOX"}, nil) // the web moves it back
	close(h.release)
	a.bg.Wait()
	// the copy can't be placed against the archive (its version unknown):
	// not stored, the thread downloaded again; the archive still shows
	if got := zzLocal(t, a, "work", "t-ci"); !slices.Equal(got, before) {
		t.Fatalf("a copy of unknown age was stored: here %v, before it %v", got, before)
	}
	if !a.Store.HasPending("work", "t-ci") {
		t.Fatal("the dropped copy's thread isn't queued to download again")
	}
	h.hold.Store(false)
	_, _ = a.SyncMail(ctx, "work")
	zz4Same(t, a, g, "t-ci", "INBOX") // the next sync brings Gmail's word, the web's change with it
}

// A different path to the same place: a server search downloads a
// thread not here yet (no pending marker: it isn't a refetch); a sync
// brings it in meanwhile; a batch archive including it goes with the
// version read failing; then the web moves it back; the search's copy
// lands last with both changes in it.
func TestZZ8SearchDownloadVsBatch(t *testing.T) {
	for _, late := range []bool{true, false} {
		name := "early"
		if late {
			name = "late-web"
		}
		t.Run(name, func(t *testing.T) {
			quickLimits(t)
			g := fake.New()
			g.Seed()
			a, h := newSrv8(t, g)
			ctx := context.Background()
			ids := addMails(g, 3, time.Now().Add(-2*time.Hour))
			a.SyncAll(ctx)
			mid := g.AddMail(fake.Message{From: "z <z@example.com>", Subject: "zebra report", Body: "b", Labels: []string{"INBOX", "UNREAD"}, Date: time.Now()})
			x := zzThreadOf(g, mid)
			h.thread.Store(&x)
			h.early.Store(!late)
			h.hold.Store(true)
			sdone := make(chan struct{})
			go func() { _, _ = a.SearchServer(ctx, "work", "zebra", 10); close(sdone) }()
			<-h.got
			_, _ = a.SyncMail(ctx, "work") // x arrives by the sync
			if !a.Store.HasThread("work", x) {
				t.Fatal("sync didn't bring x")
			}
			h.profileFail.Store(true)
			if err := a.MailVerb(ctx, "work", "archive", append([]string{x}, ids...)); err != nil {
				t.Fatalf("%v (%s)", err, zzStates(a))
			}
			h.profileFail.Store(false)
			if late {
				zzPhone(g, x, []string{"INBOX"}, nil)
			}
			before := zzLocal(t, a, "work", x)
			close(h.release)
			<-sdone
			a.bg.Wait()
			if got := zzLocal(t, a, "work", x); !slices.Equal(got, before) {
				t.Fatalf("a copy of unknown age was stored: here %v, before it %v", got, before)
			}
			h.hold.Store(false)
			_, _ = a.SyncMail(ctx, "work")
			zz4Same(t, a, g, x, "INBOX")
		})
	}
}
