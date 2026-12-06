package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Theyashsawarkar/narada/internal/fake"
	"net/http/httptest"
)

// A database written by v0.14.0 (schema v17, built with the HEAD binary)
// opens with the new code, migrates, and syncs on from its history id:
// only the new mail is fetched.
func TestEdgeMigrateFromV17(t *testing.T) {
	quickLimits(t)
	g := fake.New()
	g.Seed() // the same history ids the old binary saw (up to 107)
	srv := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	home := t.TempDir()
	t.Setenv("NARADA_GOOGLE_URL", srv.URL)
	t.Setenv("NARADA_HOME", home)
	data, err := os.ReadFile("testdata/v17.db")
	if err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(filepath.Join(home, "data"), 0o700)
	if err := os.WriteFile(filepath.Join(home, "data", "cache.db"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := Open()
	if err != nil {
		t.Fatalf("open v17: %v", err)
	}
	t.Cleanup(func() { a.Close() })
	acc, err := a.Store.Account("work")
	if err != nil || acc.HistoryID != "107" || acc.MailWait != "" || acc.MailProgress != 0 {
		t.Fatalf("migrated account: %+v %v", acc, err)
	}
	if a.Store.PendingCount("work") != 0 || a.Store.SetAside("work") != 0 {
		t.Fatal("pending after migration")
	}
	if q, f := a.Store.MailActionCounts(""); q != 0 || f != 0 {
		t.Fatal("actions after migration")
	}
	ids := addMails(g, 3, time.Now().Add(-time.Hour))
	before := countRequests(g, threadGets)
	if _, err := a.SyncMail(context.Background(), "work"); err != nil {
		t.Fatal(err)
	}
	if got := countRequests(g, threadGets) - before; got != 3 {
		t.Fatalf("first sync after upgrade fetched %d threads, want the 3 new", got)
	}
	for _, id := range ids {
		if !a.Store.HasThread("work", id) {
			t.Fatal("new mail missing")
		}
	}
	// a queued change and a send work on the migrated db
	if err := a.Store.AddPending("work", []string{"t-rohan"}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SyncMail(context.Background(), "work"); err != nil || a.Store.PendingCount("work") != 0 {
		t.Fatalf("pending on migrated db: %v", err)
	}
	a.Close()
	// opening twice (a migrated db) is a no-op
	b, err := Open()
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	b.Close()
}
