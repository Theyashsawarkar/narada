package store

import (
	"database/sql"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

// A database a build from between two upgrade steps marked as up to date
// while it lacks something of them (it happened: v22 without mail_done)
// opens fine and gets what is missing.
func TestOpenHealsAMissingQueueTable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cache.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DROP TABLE mail_done`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA user_version=22`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatalf("opening a database missing mail_done: %v", err)
	}
	defer s.Close()
	s.NoteDone("work", []string{"t1"}, OpModify, []string{"STARRED"}, nil, 5)
	if d := s.DoneSince("work", "t1", 0, 0); len(d) != 1 {
		t.Fatalf("mail_done not usable after healing: %v", d)
	}
}
