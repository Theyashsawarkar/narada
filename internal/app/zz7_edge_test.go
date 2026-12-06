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

// A refetch (after a refusal) is in flight with Gmail's answer from
// before; a sync downloads the same thread meanwhile and takes it off the
// download queue (the refetch's marker with it); then a batch including
// it goes and the profile read fails. The refetch's old copy lands last.
func TestZZ7SyncClearsRefetchMarker(t *testing.T) {
	quickLimits(t)
	g := fake.New()
	g.Seed()
	var hold atomic.Bool
	var first atomic.Bool
	got := make(chan struct{}, 4)
	release := make(chan struct{})
	var profileFail atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hold.Load() && r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/threads/t-ci") && first.CompareAndSwap(false, true) {
			rec := httptest.NewRecorder()
			g.ServeHTTP(rec, r) // answered now, delivered on release
			got <- struct{}{}
			<-release
			for k, v := range rec.Header() {
				w.Header()[k] = v
			}
			w.WriteHeader(rec.Code)
			_, _ = w.Write(rec.Body.Bytes())
			return
		}
		if profileFail.Load() && strings.HasSuffix(r.URL.Path, "/profile") {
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
	hold.Store(true)
	_ = a.Modify(ctx, "work", "t-ci", []string{"Label_9"}, nil) // refused: refetch starts, held
	<-got
	refuse.Store(false)
	_, _ = a.SyncMail(ctx, "work") // downloads t-ci (pending) and takes it off the queue
	t.Logf("pending after the sync: %v", a.Store.HasPending("work", "t-ci"))
	profileFail.Store(true)
	if err := a.MailVerb(ctx, "work", "archive", append([]string{"t-ci"}, ids...)); err != nil {
		t.Fatalf("%v (%s)", err, zzStates(a))
	}
	profileFail.Store(false)
	close(release)
	a.bg.Wait()
	zz4Same(t, a, g, "t-ci", "INBOX")
	hold.Store(false)
	_, _ = a.SyncMail(ctx, "work")
	t.Logf("after the next sync: here %v, Gmail %v", zzLocal(t, a, "work", "t-ci"), gmailLabels(g, "t-ci"))
}
