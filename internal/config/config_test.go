package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A length of time that can't be read keeps its default and says so; it
// never stops narada. A bare number is seconds.
func TestDurationTyposDontStopNarada(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("NARADA_HOME", dir)
	p := DefaultPaths()
	if err := os.MkdirAll(filepath.Dir(p.ConfigFile()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.ConfigFile(), []byte("read_after = \"-2s\"\nmail_interval = \"soon\"\nchat_interval = 45\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(p)
	if err != nil {
		t.Fatalf("a typo stopped narada: %v", err)
	}
	if c.ReadAfter.Duration != time.Second || c.MailInterval.Duration != 60*time.Second {
		t.Fatalf("defaults not kept: %v %v", c.ReadAfter, c.MailInterval)
	}
	if c.ChatInterval.Duration != 45*time.Second {
		t.Fatalf("a bare number isn't seconds: %v", c.ChatInterval)
	}
	if len(c.Warnings) != 2 || !strings.Contains(c.Warnings[0], `mail_interval = "soon" isn't a length of time like "1s" or "500ms"; using 1m`) ||
		strings.Contains(c.Warnings[0], "1m0s") || !strings.Contains(c.Warnings[1], `read_after = "-2s"`) {
		t.Fatalf("warnings: %q", c.Warnings)
	}
}

func TestAccountClientFile(t *testing.T) {
	p := Paths{Config: t.TempDir()}
	if got := p.AccountClientFile("personal"); got != p.ClientFile() {
		t.Fatalf("no own client: got %s, want the shared %s", got, p.ClientFile())
	}
	own := filepath.Join(p.Config, "client-personal.json")
	if err := os.WriteFile(own, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := p.AccountClientFile("personal"); got != own {
		t.Fatalf("own client: got %s, want %s", got, own)
	}
	if got := p.AccountClientFile("work"); got != p.ClientFile() {
		t.Fatalf("other account: got %s, want the shared client", got)
	}
}
