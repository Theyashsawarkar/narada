package app

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}
func (l *lockedBuf) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

// The daemon finds the account busy (a long `narada sync` or the screen
// holds its mail lock) a few times in a row: once the lock is free it should
// sync again within its interval, not after a doubled error backoff.
func TestR7DaemonBusyBackoff(t *testing.T) {
	bin := os.Getenv("NARADA_BIN")
	if bin == "" {
		t.Skip("NARADA_BIN not set")
	}
	quickLimits(t)
	a, g := setup(t)
	a.SyncAll(context.Background())
	_ = os.MkdirAll(a.Paths.Config, 0o700)
	_ = os.WriteFile(filepath.Join(a.Paths.Config, "config.toml"), []byte("mail_interval = \"10s\"\nchat_interval = \"600s\"\n"), 0o600)
	// another narada holds the account's mail lock
	unlock, ok := a.lock("mail-work")
	if !ok {
		t.Fatal("lock")
	}
	run := t.TempDir()
	cmd := exec.Command(bin, "daemon")
	cmd.Env = append(os.Environ(), "XDG_RUNTIME_DIR="+run, "PATH=/usr/bin:/bin")
	var logs lockedBuf
	cmd.Stderr, cmd.Stdout = &logs, &logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Signal(syscall.SIGTERM); _ = cmd.Wait() }()
	time.Sleep(32 * time.Second) // busy at 0 s, ~10 s, ~30 s
	unlock()
	freed := time.Now()
	before := countRequests(g, func(r string) bool { return strings.HasSuffix(r, "/history") })
	var took time.Duration
	for time.Since(freed) < 60*time.Second {
		if countRequests(g, func(r string) bool { return strings.HasSuffix(r, "/history") }) > before {
			took = time.Since(freed)
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Logf("daemon log:\n%s", logs.String())
	if took == 0 || took > 12*time.Second {
		t.Errorf("after the lock was freed the daemon synced only after %v (mail_interval 10s): a busy account was backed off like an error", took)
	}
}
