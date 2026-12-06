package store

import (
	"database/sql"
	"path/filepath"
	"testing"
)

// A v23 database (no mail_actions.messages, a queued change in it) opens,
// gains the column and keeps the change; a v24 database whose column a
// half-done build left out heals.
func TestR7UpgradeFromV23(t *testing.T) {
	for _, ver := range []int{23, 24} {
		p := filepath.Join(t.TempDir(), "c.db")
		s, err := Open(p)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.AddMailAction(MailAction{Account: "work", Op: OpModify, Threads: []string{"t1"}, Remove: []string{"UNREAD"}}); err != nil {
			t.Fatal(err)
		}
		s.Close()
		db, _ := sql.Open("sqlite", "file:"+p)
		if _, err := db.Exec(`ALTER TABLE mail_actions DROP COLUMN messages`); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`ALTER TABLE mail_done DROP COLUMN messages`); err != nil {
			t.Fatal(err)
		}
		_, _ = db.Exec(`PRAGMA user_version=` + map[int]string{23: "23", 24: "24"}[ver])
		db.Close()
		s, err = Open(p)
		if err != nil {
			t.Fatalf("v%d: open: %v", ver, err)
		}
		due, err := s.DueMailActions()
		if err != nil || len(due) != 1 || len(due[0].Threads) != 1 {
			t.Fatalf("v%d: queued change after upgrade: %+v %v", ver, due, err)
		}
		if _, err := s.AddMailAction(MailAction{Account: "work", Op: OpModify, Threads: []string{"t2"}, Add: []string{"STARRED"}}); err != nil {
			t.Fatalf("v%d: add after upgrade: %v", ver, err)
		}
		s.NoteDone("work", []string{"t1"}, OpModify, nil, []string{"UNREAD"}, 5)
		if got := s.DoneSince("work", "t1", 0, 0); len(got) != 1 {
			t.Fatalf("v%d: done after upgrade: %+v", ver, got)
		}
		s.Close()
	}
}
