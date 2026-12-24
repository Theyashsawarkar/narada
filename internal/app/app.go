// Package app is what every front end shares: the screen, the CLI, the
// MCP server and the daemon all open an App and go through it to sync,
// change mail, and send. One send path, one set of rules.
package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Theyashsawarkar/narada/internal/config"
	"github.com/Theyashsawarkar/narada/internal/google"
	"github.com/Theyashsawarkar/narada/internal/store"
)

const Version = "0.16.2"

type App struct {
	senderMu    sync.Mutex
	senderNames map[string]string // address → Gmail's send-as name (fromHeader)

	Paths  config.Paths
	Config config.Config
	Store  *store.Store
	Tokens google.TokenStore

	mu      sync.Mutex
	clients map[string]*google.Client
	stamp   time.Time      // signInStamp's time when the clients were made
	storedN sync.Map       // account -> *atomic.Int64: threads stored (stored())
	bg      sync.WaitGroup // background work Close waits for (refetches)

	// ChatAppMissing is set once Chat said the Cloud project has no Chat
	// app: reading works, read state and sending don't.
	ChatAppMissing atomic.Bool
	directoryOff   atomic.Bool // the People API said no: don't ask again

	// DialWhatsApp, when set, replaces the real WhatsApp (tests, demo).
	DialWhatsApp func(ctx context.Context) (WhatsAppConn, error)
	waMu         sync.Mutex
	wa           WhatsAppConn  // set while this process holds the connection
	waUnlock     func()        // releases the whatsapp lock
	waReadErr    atomic.Value  // the last read-receipt failure logged
	fetching     atomic.Bool   // fetchAsked is downloading (it runs beside deliveries)
	waReady      chan struct{} // closed once it is connected
	waReadyOnce  *sync.Once
	waUnreadMu   sync.Mutex
	waUnread     map[string]int // unread counts from the phone's history

	// Progress, when set, hears how a mail sync is going (threads fetched
	// of total); the setup screen draws its bar from it.
	Progress func(done, total int)

	dlv deliverState // the outbox's wake-ups and the counts file (deliver.go)
}

func Open() (*App, error) {
	p := config.DefaultPaths()
	if err := p.Ensure(); err != nil {
		return nil, err
	}
	cfg, err := config.Load(p)
	if err != nil {
		return nil, err
	}
	st, err := store.Open(p.DB())
	if err != nil {
		return nil, err
	}
	a := &App{Paths: p, Config: cfg, Store: st, Tokens: google.TokenStore{FallbackDir: p.Config}, clients: map[string]*google.Client{}}
	st.OnQueue = a.Kick
	return a, nil
}

func (a *App) Close() error {
	a.settle() // the daemon hears what this process queued
	a.bg.Wait()
	return a.Store.Close()
}

// Client returns the API client for an account, signing it in from the
// stored token.
func (a *App) Client(account string) (*google.Client, error) {
	if account == store.WhatsAppAccount {
		return nil, errors.New("not available for WhatsApp yet")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	// a sign-in or sign-out in another narada (auth add, auth remove)
	// makes the clients here stale: their tokens are the old ones
	if st, err := os.Stat(a.signInStamp()); err == nil && st.ModTime().After(a.stamp) {
		a.clients = map[string]*google.Client{}
		a.stamp = st.ModTime()
	}
	if c, ok := a.clients[account]; ok {
		return c, nil
	}
	acc, err := a.Store.Account(account)
	if err != nil {
		return nil, err
	}
	h, err := google.HTTPClient(context.Background(), a.Paths.AccountClientFile(account), a.Tokens, account, acc.Chat)
	if err != nil {
		return nil, err
	}
	c := google.NewClient(h)
	c.ShareQuota(filepath.Join(a.Paths.State, "gmail-pace-"+account))
	a.clients[account] = c
	return c, nil
}

// GmailRest is until when Gmail rests for an account (after a rate
// limit), from the file every narada shares; zero when it doesn't.
func (a *App) GmailRest(account string) time.Time {
	return google.ReadPace(filepath.Join(a.Paths.State, "gmail-pace-"+account))
}

// signInStamp is touched whenever an account signs in or out, so every
// narada drops the clients it made with the old token.
func (a *App) signInStamp() string { return filepath.Join(a.Paths.State, "signin.stamp") }

// SignInStampTime is when an account last signed in or out (zero: never).
func (a *App) SignInStampTime() time.Time {
	if st, err := os.Stat(a.signInStamp()); err == nil {
		return st.ModTime()
	}
	return time.Time{}
}

// SignedInOrOut tells every narada an account's token changed.
func (a *App) SignedInOrOut(account string) {
	_ = os.WriteFile(a.signInStamp(), []byte(account+"\n"), 0o600)
	now := time.Now()
	_ = os.Chtimes(a.signInStamp(), now, now)
	a.ForgetClient(account)
	// what waited for this sign-in goes now, and the old "signed out"
	// no longer stands
	a.Store.WakeAfterSignIn(account, google.SignedOut)
	_ = a.Store.SetError(account, "")
	_ = a.Store.SetChatError(account, "")
}

// ForgetClient drops the cached client for an account: the next call
// signs in again from the stored token.
func (a *App) ForgetClient(account string) {
	a.mu.Lock()
	delete(a.clients, account)
	a.mu.Unlock()
}

// Accounts returns the names of the signed-in accounts.
func (a *App) AccountNames() []string {
	accs, _ := a.Store.Accounts()
	var out []string
	for _, x := range accs {
		out = append(out, x.Name)
	}
	return out
}

// ResolveAccount: the named one, or the first when name is empty.
func (a *App) ResolveAccount(name string) (store.Account, error) {
	accs, err := a.Store.Accounts()
	if err != nil {
		return store.Account{}, err
	}
	if len(accs) == 0 {
		return store.Account{}, fmt.Errorf("no account yet: run `narada auth add work`")
	}
	if name == "" {
		return accs[0], nil
	}
	for _, x := range accs {
		if x.Name == name || strings.EqualFold(x.Email, name) {
			return x, nil
		}
	}
	return store.Account{}, fmt.Errorf("no account %q (have: %s)", name, strings.Join(a.AccountNames(), ", "))
}

// LogAgent appends one line to the agent log.
func (a *App) LogAgent(format string, args ...any) {
	f, err := os.OpenFile(a.Paths.AgentLog(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s\n", time.Now().Format(time.RFC3339), fmt.Sprintf(format, args...))
}

// lock takes a cross-process lock (a file under state/), so two narada
// processes never sync the same account at once. ok is false when another
// one holds it.
func (a *App) lock(name string) (unlock func(), ok bool) {
	f, err := os.OpenFile(filepath.Join(a.Paths.State, name+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return func() {}, true
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, false
	}
	return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN); f.Close() }, true
}

// DaemonRunning reports whether the background sync is running (it holds
// state/daemon.lock while it lives).
func (a *App) DaemonRunning() bool {
	unlock, ok := a.lock("daemon")
	if ok {
		unlock()
	}
	return !ok
}

// HoldDaemonLock is taken by `narada daemon` for its whole life.
func (a *App) HoldDaemonLock() (func(), bool) { return a.lock("daemon") }

// Executable is the path to this binary, for popups and units.
func Executable() string {
	p, err := os.Executable()
	if err != nil {
		return "narada"
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// MyName is how you appear on an account, for the screen to show instead
// of a number or an address. WhatsApp: your profile name, else your own
// name in your contacts, else your number (WhatsApp usernames aren't
// available to linked devices). Google: your Google name, else your
// address's name part, else the account's name.
func (a *App) MyName(account string) string {
	if account == store.WhatsAppAccount {
		acc, ok := a.Store.WhatsApp()
		if !ok {
			return "WhatsApp"
		}
		if acc.MyName != "" {
			return acc.MyName
		}
		if n, _, ok := a.Store.User(store.WhatsAppAccount, acc.ChatUser); ok && n != "" && !strings.HasPrefix(n, "+") {
			return strings.TrimPrefix(n, "~")
		}
		return firstNonEmpty(acc.Email, "WhatsApp")
	}
	acc, err := a.Store.Account(account)
	if err != nil {
		return account
	}
	if acc.ChatUser != "" {
		if n, _, ok := a.Store.User(account, acc.ChatUser); ok && n != "" {
			return n
		}
	}
	if local, _, ok := strings.Cut(acc.Email, "@"); ok && local != "" {
		return local
	}
	return firstNonEmpty(acc.Email, acc.Name)
}
