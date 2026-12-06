package app

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/Theyashsawarkar/narada/internal/fake"
)

// Away three days (mail_synced three days ago), 40 unread mails a day came:
// how many notifications does the catch-up give?
func TestEdgeNewsCountAfterThreeDaysAway(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	a.SyncAll(context.Background())
	db, err := sql.Open("sqlite", "file:"+a.Paths.DB()+"?_pragma=busy_timeout(10000)")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE accounts SET mail_synced=? WHERE name='work'`, time.Now().Add(-72*time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	db.Close()
	for i := 0; i < 120; i++ {
		g.AddMail(fake.Message{From: "Bulk <b@example.com>", To: "you@example.com", Subject: fmt.Sprint("old", i), Body: "x",
			Labels: []string{"INBOX", "UNREAD"}, Date: time.Now().Add(-72*time.Hour + time.Duration(i)*36*time.Minute)})
	}
	n, err := a.SyncMail(context.Background(), "work")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d notifications for 3 days away (120 mails, 40 in the last day)", len(n))
}
