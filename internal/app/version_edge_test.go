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

// heldServer answers a GET of one thread at once but delivers the answer
// only when released (a download in flight while other things happen).
func heldServer(t *testing.T, g *fake.Server, thread string) (*App, *atomic.Bool, chan struct{}, chan struct{}) {
	t.Helper()
	var hold atomic.Bool
	got := make(chan struct{}, 8)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hold.Load() && r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/threads/"+thread) {
			rec := httptest.NewRecorder()
			g.ServeHTTP(rec, r)
			got <- struct{}{}
			<-release
			for k, v := range rec.Header() {
				w.Header()[k] = v
			}
			w.WriteHeader(rec.Code)
			_, _ = w.Write(rec.Body.Bytes())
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
	a.Config.UndoSeconds = 0
	_ = a.Store.AddAccount(store.Account{Name: "work", Chat: true})
	return a, &hold, got, release
}

// A sync's download of a thread is in flight when the user stars it; the
// star reaches Gmail (done, no longer queued) before the download lands.
// The download is Gmail's copy from before the star, and its version is
// newer than the one here (a new message): it replaces the starred copy.
func TestZZ3SyncDownloadOlderThanLocalChange(t *testing.T) {
	quickLimits(t)
	g := fake.New()
	g.Seed()
	a, hold, got, release := heldServer(t, g, "t-ci")
	ctx := context.Background()
	if _, errs := a.SyncAll(ctx); len(errs) > 0 {
		t.Fatal(errs)
	}
	g.AddMail(fake.Message{ThreadID: "t-ci", From: "ci <ci@example.com>", Subject: "again", Body: "x", Labels: []string{"INBOX", "UNREAD"}, Date: time.Now()})
	hold.Store(true)
	done := make(chan struct{})
	go func() { _, _ = a.SyncMail(ctx, "work"); close(done) }()
	<-got
	if err := a.Star(ctx, "work", "t-ci", true); err != nil {
		t.Fatalf("star: %v", err)
	}
	close(release)
	<-done
	a.bg.Wait()
	gm, l := gmailLabels(g, "t-ci"), zzLocal(t, a, "work", "t-ci")
	if slices.Contains(gm, "STARRED") != slices.Contains(l, "STARRED") {
		t.Errorf("a download from before the star replaced it: Gmail %v, here %v (%s)", gm, l, zzStates(a))
	}
	hold.Store(false)
	_, _ = a.SyncMail(ctx, "work")
	t.Logf("after the next sync: here %v", zzLocal(t, a, "work", "t-ci"))
}

// Version 0 rows (from before v21) are replaced by any download; a
// download with a version is never dropped for a row of version 0; an
// older version is dropped; ForgetVersion lets an older one in again.
func TestZZ3VersionRules(t *testing.T) {
	a, _ := setup(t)
	put := func(v int64, label string) {
		_ = a.Store.PutThread("work", store.Thread{Account: "work", ID: "vt", Labels: []string{label}, Version: v},
			[]store.Message{{Account: "work", ID: "vm", ThreadID: "vt", Labels: []string{label}}})
	}
	lab := func() string { return strings.Join(zzLocal(t, a, "work", "vt"), ",") }
	put(0, "A")
	put(5, "B")
	if lab() != "B" {
		t.Errorf("v5 over v0: %s", lab())
	}
	put(3, "C")
	if lab() != "B" {
		t.Errorf("older v3 replaced v5: %s", lab())
	}
	put(0, "D") // no version known: always replaces?
	t.Logf("v0 download over v5: %s", lab())
	put(5, "E")
	if lab() != "E" {
		t.Errorf("same version: %s", lab())
	}
	_ = a.Store.ForgetVersion("work", "vt")
	put(2, "F")
	if lab() != "F" {
		t.Errorf("after ForgetVersion, older v2 dropped: %s", lab())
	}
	// a thread deleted here (gone from Gmail) and downloaded again later
	_ = a.Store.DeleteThread("work", "vt")
	put(1, "G")
	if lab() != "G" {
		t.Errorf("after delete: %s", lab())
	}
	// ApplyMessageLabels moves the version up, never down
	if _, ok := a.Store.ApplyMessageLabels("work", "vm", []string{"H"}, nil, 9); !ok {
		t.Fatal("apply")
	}
	put(8, "I")
	if strings.Contains(lab(), "I") {
		t.Errorf("v8 replaced a copy at v9: %s", lab())
	}
	if _, ok := a.Store.ApplyMessageLabels("work", "vm", []string{"J"}, nil, 4); !ok {
		t.Fatal("apply")
	}
	put(8, "K")
	if strings.Contains(lab(), "K") {
		t.Errorf("version went down with an older label event: %s", lab())
	}
}
