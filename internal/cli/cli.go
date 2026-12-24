// Package cli is the `narada` command line: every subcommand, its
// --help, and the plain and --json output.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/Theyashsawarkar/narada/internal/app"
	"github.com/Theyashsawarkar/narada/internal/config"
	"github.com/Theyashsawarkar/narada/internal/google"
	"github.com/Theyashsawarkar/narada/internal/mime"
	"github.com/Theyashsawarkar/narada/internal/store"
)

const usage = `narada -- Gmail, Google Chat and WhatsApp in the terminal

Usage:
  narada                          open the screen (--tab chat|whatsapp: on that tab)
  narada mail list [flags]        threads (--today --unread --section NAME --json)
  narada mail read <thread>       a whole thread as text (--json, --mark-read)
  narada mail search <query>      Gmail search (--local: the local copy only)
  narada mail send [flags]        send mail (--to --cc --subject --reply THREAD; body on stdin or $EDITOR)
  narada mail archive|unarchive|trash|untrash|mark-read|unread|star|unstar <thread>...
  narada mail queue               what waits for Gmail (--json; retry|cancel <id>; refetch)
  narada chat list                spaces and DMs with unread counts (--json)
  narada chat read <space>        a space's recent messages (--json, --mark-read)
  narada chat send <space> <text> post in a space or DM (--thread T)
  narada whatsapp link            link your WhatsApp to this machine (QR code, or --phone N)
  narada whatsapp list|read <chat> WhatsApp chats and messages (--json, --mark-read)
  narada whatsapp send <to> <text> send on WhatsApp (--attach, --voice; --link: click-to-chat)
  narada whatsapp save <message>  download a WhatsApp message's file
  narada whatsapp edit|delete|forward <message> ...  change or pass on a message
  narada whatsapp group new|info|rename|add|link|leave ...  WhatsApp groups
  narada whatsapp poll <to> <question> <options...> / vote <poll> <option>
  narada whatsapp status [post <text>]  people's statuses, or post yours
  narada status                   unread counts (--json, --tmux)
  narada sync                     sync every account now
  narada outbox                   sends of the last week (cancel <id> stops one)
  narada approve [id]             answer an agent's send that waits for you
  narada auth setup <client.json> install the OAuth client (--account NAME: for one account only)
  narada auth add <name>          sign in a Google account (--no-chat for a personal Gmail)
  narada auth list|remove <name>  the accounts
  narada mcp                      the MCP server for Claude Code and other agents
  narada daemon                   the background sync (narada service install runs it)
  narada service install|remove|status
  narada config                   print an example config file
  narada demo                     try the screen on example mail, no Google needed
  narada doctor                   check sign-in, sync, the service and the tmux plugin

Every command has --help. Account: --account NAME (default: the first).
`

// Run dispatches a command line; it returns the exit code.
func Run(args []string, tui func(*app.App, string) error) int {
	// the screen; its setup screen may ask for the demo instead
	screen := func(launch string) int {
		code := withApp(func(a *app.App) error {
			if launch == "" && !term.IsTerminal(int(os.Stdout.Fd())) {
				return status(a, []string{})
			}
			err := tui(a, launch)
			if errors.Is(err, app.ErrDemo) {
				return errWantDemo
			}
			return err
		})
		if code == demoCode {
			return check(demo(nil, tui))
		}
		return code
	}
	// --tab mail|chat, anywhere before the command: the tab the screen opens on
	for i := 0; i+1 < len(args) && strings.HasPrefix(args[i], "-"); i++ {
		if args[i] == "--tab" {
			if t := args[i+1]; t != "mail" && t != "chat" && t != "whatsapp" {
				return check(usageError("--tab is mail, chat or whatsapp, not %q", t))
			}
			os.Setenv("NARADA_TAB", args[i+1])
			args = append(args[:i:i], args[i+2:]...)
			break
		}
	}
	if len(args) == 0 {
		return screen("")
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "-h", "--help", "help":
		fmt.Print(usage)
		return 0
	case "-V", "--version", "version":
		fmt.Println("narada", app.Version)
		return 0
	case "--popup":
		// the tmux plugin: same screen, opened in a popup
		return screen("popup")
	case "config":
		fmt.Print(config.Example)
		return 0
	case "demo":
		return check(demo(rest, tui))
	case "auth":
		return withApp(func(a *app.App) error { return auth(a, rest) })
	case "mcp":
		// a pipe to the daemon when it runs: no app, no store here
		return check(mcpCmd(rest, os.Stdin, os.Stdout))
	}
	return withApp(func(a *app.App) error {
		switch cmd {
		case "mail", "m":
			return mail(a, rest)
		case "chat", "c":
			return chat(a, rest)
		case "whatsapp", "wa", "w":
			return whatsApp(a, rest)
		case "status", "st":
			return status(a, rest)
		case "sync":
			return syncCmd(a, rest)
		case "outbox":
			return outbox(a, rest)
		case "approve":
			return approve(a, rest)
		case "daemon":
			return daemon(a, rest)
		case "service":
			return service(a, rest)
		case "doctor", "check":
			return doctor(a, rest)
		}
		return usageError("unknown command %q (narada --help)", cmd)
	})
}

type exitError struct {
	code int
	msg  string
}

func (e exitError) Error() string { return e.msg }

// errWantDemo leaves withApp (closing the real database) before the demo
// opens its own.
const demoCode = 99

var errWantDemo = exitError{demoCode, ""}

func usageError(f string, a ...any) error { return exitError{2, fmt.Sprintf(f, a...)} }

func check(err error) int {
	if err == nil {
		return 0
	}
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	var e exitError
	if errors.As(err, &e) {
		if e.msg != "" {
			fmt.Fprintln(os.Stderr, "narada:", e.msg)
		}
		return e.code
	}
	fmt.Fprintln(os.Stderr, "narada:", err)
	return 1
}

func withApp(f func(*app.App) error) int {
	a, err := app.Open()
	if err != nil {
		return check(err)
	}
	defer a.Close()
	// a command that changed the unread counts (read, archive, sync...)
	// updates counts.json once, at the end
	a.TrackCounts(func() any { return GetCounts(a) })
	defer a.FlushCounts()
	return check(f(a))
}

func flags(name, help string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, "%s\n\nFlags:\n", strings.TrimSpace(help))
		fs.PrintDefaults()
	}
	return fs
}

// parse allows flags after positional arguments too.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) == 0 {
			return pos, nil
		}
		pos = append(pos, args[0])
		args = args[1:]
	}
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func ctxSignal() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

// When formats a time the way the screen does.
func When(ms int64) string {
	t := time.UnixMilli(ms)
	now := time.Now()
	y1, m1, d1 := t.Date()
	y2, m2, d2 := now.Date()
	switch {
	case y1 == y2 && m1 == m2 && d1 == d2:
		return t.Format("15:04")
	case now.Sub(t) < 6*24*time.Hour:
		return t.Format("Mon")
	case y1 == y2:
		return t.Format("02 Jan")
	}
	return t.Format("02 Jan 2006")
}

// ------------------------------------------------------------------- mail

func mail(a *app.App, args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		if len(args) > 0 {
			fmt.Print(mailHelp)
			return nil
		}
		return usageError("mail what? list, read, search, send, save, archive, trash, read, unread, star, queue (narada mail --help)")
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "list", "ls":
		return mailList(a, rest)
	case "read", "show", "cat":
		return mailRead(a, rest)
	case "search", "s":
		return mailSearch(a, rest)
	case "send":
		return mailSend(a, rest)
	case "save", "download":
		return mailSave(a, rest)
	case "archive", "unarchive", "trash", "untrash", "mark-read", "unread", "star", "unstar":
		return mailModify(a, sub, rest)
	case "queue", "q":
		return mailQueue(a, rest)
	}
	return usageError("unknown mail command %q", sub)
}

type threadOut struct {
	store.Thread
	When   string `json:"when"`
	Unread bool   `json:"unread"`
}

func printThreads(ts []store.Thread, asJSON bool) error {
	if asJSON {
		out := []threadOut{}
		for _, t := range ts {
			out = append(out, threadOut{t, When(t.LastDate), t.Unread()})
		}
		return printJSON(out)
	}
	if len(ts) == 0 {
		fmt.Println("no threads")
		return nil
	}
	for _, t := range ts {
		mark := " "
		if t.Unread() {
			mark = "●"
		}
		if t.Starred() {
			mark += "★"
		} else {
			mark += " "
		}
		fmt.Printf("%s %-8s %-22.22s %s  [%s]\n", mark, When(t.LastDate), t.Participants, t.Subject, t.ID)
	}
	return nil
}

func accountsFlag(a *app.App, name string) ([]string, error) {
	if name == "" {
		return nil, nil
	}
	acc, err := a.ResolveAccount(name)
	if err != nil {
		return nil, err
	}
	return []string{acc.Name}, nil
}

func mailList(a *app.App, args []string) error {
	fs := flags("narada mail list", "narada mail list [--today] [--unread] [--section NAME] [--account A] [--limit N] [--json]\n\nThreads from the local copy, newest first. Default: the first section (Inbox).")
	today := fs.Bool("today", false, "only threads with mail from today")
	unread := fs.Bool("unread", false, "only unread threads")
	section := fs.String("section", "", "a section by name (see the tabs in the screen)")
	account := fs.String("account", "", "one account")
	limit := fs.Int("limit", 50, "at most this many")
	asJSON := fs.Bool("json", false, "JSON output")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	accs, err := accountsFlag(a, *account)
	if err != nil {
		return err
	}
	ts, err := listThreads(a, accs, *section, *today, *unread, *limit)
	if err != nil {
		return err
	}
	return printThreads(ts, *asJSON)
}

// listThreads is shared with the MCP server.
func listThreads(a *app.App, accounts []string, section string, today, unread bool, limit int) ([]store.Thread, error) {
	secs := a.Sections()
	s := secs[0]
	if section != "" {
		found := false
		for _, x := range secs {
			if strings.EqualFold(x.Name, section) {
				s, found = x, true
			}
		}
		if !found {
			var names []string
			for _, x := range secs {
				names = append(names, x.Name)
			}
			return nil, fmt.Errorf("no section %q (have: %s)", section, strings.Join(names, ", "))
		}
	}
	if today {
		s.Today = true
	}
	ts, err := a.SectionThreads(s, accounts)
	if err != nil {
		return nil, err
	}
	var out []store.Thread
	for _, t := range ts {
		if unread && !t.Unread() {
			continue
		}
		out = append(out, t)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

func mailRead(a *app.App, args []string) error {
	fs := flags("narada mail read", "narada mail read <thread> [--json] [--mark-read]\n\nA whole thread as text, oldest message first.")
	asJSON := fs.Bool("json", false, "JSON output")
	mark := fs.Bool("mark-read", false, "also mark it read")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usageError("mail read needs one thread id (narada mail list shows them)")
	}
	t, err := a.Store.FindThread(pos[0])
	if err != nil {
		if acc := a.Store.PendingAccount(pos[0]); acc != "" {
			left := a.Store.PendingCount(acc)
			return fmt.Errorf("thread %s is still downloading (%s to go); it comes by itself", pos[0], plural(left, "thread", "threads"))
		}
		return err
	}
	msgs, err := a.Store.Messages(t.Account, t.ID)
	if err != nil {
		return err
	}
	if *mark && t.Unread() {
		ctx, cancel := ctxSignal()
		defer cancel()
		if err := a.MarkShownRead(ctx, t.Account, t.ID, msgs); err != nil && !app.IsQueued(err) {
			return err
		}
	}
	if *asJSON {
		return printJSON(map[string]any{"thread": t, "messages": msgs})
	}
	fmt.Print(FormatThread(t, msgs))
	return nil
}

// FormatThread renders a thread as plain text.
func FormatThread(t store.Thread, msgs []store.Message) string {
	var b strings.Builder
	n := 0 // attachments are numbered across the thread, for mail save
	fmt.Fprintf(&b, "%s\n%s\n", t.Subject, strings.Repeat("─", min(60, max(10, len([]rune(t.Subject))))))
	for i, m := range msgs {
		if i > 0 {
			b.WriteString("\n" + strings.Repeat("·", 40) + "\n")
		}
		fmt.Fprintf(&b, "From: %s\n", fromLine(m))
		if m.To != "" {
			fmt.Fprintf(&b, "To:   %s\n", m.To)
		}
		if m.Cc != "" {
			fmt.Fprintf(&b, "Cc:   %s\n", m.Cc)
		}
		fmt.Fprintf(&b, "Date: %s\n\n%s\n", time.UnixMilli(m.Date).Format("Mon 02 Jan 2006 15:04"), m.Body)
		for _, at := range m.Attachments {
			n++
			fmt.Fprintf(&b, "📎 %d. %s (%s)\n", n, at.Name, humanSize(at.Size))
		}
	}
	return b.String()
}

func fromLine(m store.Message) string {
	if m.FromName != "" {
		return m.FromName + " <" + m.FromAddr + ">"
	}
	return m.FromAddr
}

func humanSize(n int) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%d KB", n>>10)
	}
	return fmt.Sprintf("%d B", n)
}

func mailSearch(a *app.App, args []string) error {
	fs := flags("narada mail search", "narada mail search <query> [--local] [--account A] [--limit N] [--json]\n\nGmail's search syntax (from:priya newer_than:7d has:attachment), run on the\nserver; --local searches words in the local copy instead (works offline).")
	local := fs.Bool("local", false, "search the local copy only")
	account := fs.String("account", "", "the account")
	limit := fs.Int("limit", 30, "at most this many")
	asJSON := fs.Bool("json", false, "JSON output")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	q := strings.Join(pos, " ")
	if q == "" {
		return usageError("search for what?")
	}
	ts, err := search(a, *account, q, *local, *limit)
	if err != nil {
		return err
	}
	if len(ts) == 0 && !*asJSON {
		fmt.Printf("no mail matches %q\n", q)
		return nil
	}
	return printThreads(ts, *asJSON)
}

func search(a *app.App, account, q string, local bool, limit int) ([]store.Thread, error) {
	acc, err := a.ResolveAccount(account)
	if err != nil {
		return nil, err
	}
	if !local {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		ts, err := a.SearchServer(ctx, acc.Name, q, limit)
		if err == nil {
			return ts, nil
		}
		fmt.Fprintf(os.Stderr, "narada: server search failed (%v); searching the local copy\n", err)
	}
	return a.Store.Threads(store.ThreadQuery{Accounts: []string{acc.Name}, Text: q, Limit: limit})
}

const mailHelp = `narada mail <command>

  list [--today --unread --section NAME --json]   threads
  read <thread> [--json --mark-read]              a whole thread
  search <query> [--local]                        Gmail search
  send --to A --subject S [--reply THREAD]        send (body on stdin or $EDITOR)
  save <thread> [n]                               download attachments
  archive|unarchive|trash|untrash|mark-read|unread|star|unstar <thread>...
  queue [--json] | retry <id> | cancel <id>       what waits for Gmail

Every command has --help.
`

const modifyHelp = `narada mail archive|unarchive|trash|untrash|mark-read|unread|star|unstar <thread>...

Changes threads here at once, and in Gmail through a queue: many threads go
in batches; what Gmail can't take now goes by itself (narada mail queue).
Exits 0 when everything is done or on its way, 1 when Gmail refused some.
`

func mailModify(a *app.App, action string, args []string) error {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Print(modifyHelp)
		return nil
	}
	if len(args) == 0 {
		return usageError("mail %s needs thread ids (narada mail list shows them)", action)
	}
	ctx, cancel := ctxSignal()
	defer cancel()
	verb := map[string]string{"mark-read": "read"}[action]
	if verb == "" {
		verb = action
	}
	err := a.MailVerbIDs(ctx, verb, args)
	var refused *app.RefusedError
	switch {
	case err == nil, app.IsQueued(err), errors.As(err, &refused):
	default:
		return fmt.Errorf("%s: %w", action, err)
	}
	what := map[string]string{"archive": "archived", "unarchive": "back in the inbox", "trash": "moved to trash",
		"untrash": "restored", "mark-read": "marked read", "unread": "marked unread", "star": "starred", "unstar": "unstarred"}[action]
	bad := map[string]bool{}
	if refused != nil {
		for _, id := range refused.Threads {
			bad[id] = true
		}
	}
	for _, id := range args {
		if !bad[id] {
			fmt.Printf("%s: %s\n", what, id)
		}
	}
	if refused != nil {
		a.Settle()
		names := strings.Join(refused.Threads, ", ")
		if names == "" {
			names = plural(refused.N, "thread", "threads")
		}
		return fmt.Errorf("%s: Gmail refused %s (%s); put back as it was · narada mail queue", action, names, strings.TrimPrefix(refused.Why, "Gmail refused it: "))
	}
	if err != nil {
		a.Settle() // the daemon heard about the queued change before we exit
		where := "narada mail queue shows it."
		var q *app.QueuedError
		if errors.As(err, &q) {
			if _, ok := app.SignInNeeded(q.Why); ok {
				where = ""
			}
		}
		if where != "" && !a.DaemonRunning() {
			where = "It goes when narada runs (narada service install keeps it running)."
		}
		fmt.Fprintln(os.Stderr, strings.TrimSpace(fmt.Sprintf("narada: %v. %s", err, where)))
	}
	return nil
}

func splitAddrs(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func mailSend(a *app.App, args []string) error {
	fs := flags("narada mail send", `narada mail send --to A[,B] [--cc C] [--subject S] [--attach FILE]... [--html FILE] [--at WHEN] [--reply THREAD] [--all] [--account A] [--now]

The body comes from stdin, or $EDITOR when stdin is a terminal. --html adds
an HTML version from FILE (a table, say), sent beside the plain text. --reply
answers a thread (subject, recipients and quoting filled in; --all is reply
all). The send waits undo_seconds (default 10) first: Ctrl+c cancels.`)
	to := fs.String("to", "", "recipients, comma separated")
	cc := fs.String("cc", "", "cc, comma separated")
	bcc := fs.String("bcc", "", "bcc, comma separated")
	subject := fs.String("subject", "", "the subject")
	reply := fs.String("reply", "", "a thread id to reply to")
	all := fs.Bool("all", false, "with --reply: reply to everyone")
	account := fs.String("account", "", "send as this account")
	nowFlag := fs.Bool("now", false, "skip the undo window")
	var attach listFlag
	fs.Var(&attach, "attach", "a file to attach (repeat for more)")
	htmlFile := fs.String("html", "", "an HTML version of the message, from this file")
	at := fs.String("at", "", "send later: \"tomorrow 9am\", \"fri 6pm\", \"in 2h\", \"3 nov 10:30\"")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	acc, err := a.ResolveAccount(*account)
	if err != nil {
		return err
	}
	out := store.Outgoing{To: splitAddrs(*to), Cc: splitAddrs(*cc), Bcc: splitAddrs(*bcc), Subject: *subject, Files: attach.files()}
	quoted := ""
	if *reply != "" {
		t, err := a.Store.FindThread(*reply)
		if err != nil {
			return err
		}
		acc, _ = a.Store.Account(t.Account)
		msgs, err := a.Store.Messages(t.Account, t.ID)
		if err != nil || len(msgs) == 0 {
			return fmt.Errorf("thread %s has no messages in the local copy", t.ID)
		}
		r := ReplyTo(acc, t, msgs, *all)
		if len(out.To) == 0 {
			out.To = r.To
		}
		if len(out.Cc) == 0 {
			out.Cc = r.Cc
		}
		if out.Subject == "" {
			out.Subject = r.Subject
		}
		out.ThreadID, out.InReplyTo, out.References = r.ThreadID, r.InReplyTo, r.References
		quoted = r.Body
	}
	var body string
	if term.IsTerminal(int(os.Stdin.Fd())) {
		edited, err := EditMail(a, out, quoted)
		if err != nil {
			return err
		}
		if edited == nil {
			fmt.Fprintln(os.Stderr, "narada: empty message, not sent")
			return nil
		}
		out = *edited
	} else {
		b, err := io.ReadAll(os.Stdin)
		if err != nil {
			return err
		}
		body = string(b)
		out.Body = body
		if quoted != "" {
			out.Body = strings.TrimRight(body, "\n") + "\n\n" + quoted
		}
	}
	if *htmlFile != "" {
		h, err := os.ReadFile(*htmlFile)
		if err != nil {
			return err
		}
		out.HTML = mime.QuoteHTML(string(h), quoted)
	}
	if *nowFlag {
		a.Config.UndoSeconds = 0
	}
	if err := scheduleFlag(&out, *at); err != nil {
		return err
	}
	it, err := a.Queue(acc.Name, "mail", out, app.OriginYou)
	if err != nil {
		return err
	}
	return waitSend(a, it)
}

// waitSend waits out the undo window (Ctrl+c cancels), then delivers. A
// scheduled send is left to the background service.
func waitSend(a *app.App, it store.OutboxItem) error {
	if it.Out.ScheduledFor > 0 && it.Status == store.StatusQueued {
		t := time.UnixMilli(it.Out.ScheduledFor)
		fmt.Printf("narada: scheduled for %s (#%d) · narada outbox cancel %d stops it\n", t.Format("Mon 02 Jan 15:04"), it.ID, it.ID)
		if !a.DaemonRunning() {
			fmt.Fprintln(os.Stderr, "narada: the background service isn't running: it sends scheduled mail. Start it with `narada service install`.")
		}
		return nil
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sig)
	for {
		left := time.Until(time.UnixMilli(it.SendAt))
		if left <= 0 {
			break
		}
		fmt.Fprintf(os.Stderr, "\rnarada: sending in %ds, Ctrl+c cancels ", int(left.Seconds()+0.99))
		select {
		case <-sig:
			fmt.Fprintln(os.Stderr)
			if err := a.Cancel(it.ID); err != nil {
				return err
			}
			fmt.Fprintln(os.Stderr, "narada: cancelled, "+a.AfterCancel(it.ID))
			return nil
		case <-time.After(min(left, time.Second)):
		}
	}
	fmt.Fprint(os.Stderr, "\r\033[K")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	// the daemon sends it (queueing woke it); with none, this does
	got, err := a.WaitFor(ctx, it.ID, true, store.StatusQueued, store.StatusSending)
	if (got.Status == store.StatusQueued || got.Status == store.StatusSending) && err != nil && got.Error == "" {
		// still going: not a failure, and sending it again would be a
		// real second mail
		fmt.Fprintf(os.Stderr, "narada: not confirmed yet: it is still on its way (outbox #%d; narada outbox shows it). Don't send it again.\n", it.ID)
		if !a.DaemonRunning() {
			fmt.Fprintln(os.Stderr, "narada: keep narada running so it can: narada service install")
		}
		return nil
	}
	if cmd, ok := app.SignInNeeded(got.Error); ok && got.Status == store.StatusQueued {
		fmt.Fprintf(os.Stderr, "narada: not sent yet: Google signed narada out of %s. Run %s and it goes then (outbox #%d; narada outbox cancel %d stops it). Don't send it again.\n",
			it.Account, cmd, it.ID, it.ID)
		return nil
	}
	if got.Status == store.StatusQueued && (err == nil || got.Error != "") {
		// a passing failure: it goes again by itself
		why := got.Error
		if why == "" {
			why = "Google hasn't answered yet"
		}
		state := "not sent yet"
		if a.Store.MaybeSent(it.ID) {
			state = "not confirmed yet (an earlier try may already have reached Gmail)"
		}
		fmt.Fprintf(os.Stderr, "narada: %s: %s. It goes by itself (outbox #%d; narada outbox cancel %d stops it). Don't send it again.\n", state, why, it.ID, it.ID)
		if !a.DaemonRunning() {
			fmt.Fprintln(os.Stderr, "narada: keep narada running so it can: narada service install")
		}
		return nil
	}
	if err != nil {
		return err
	}
	done := map[string]string{"": "sent", app.ActStatus: "status posted", app.ActPin: "done", app.ActEdit: "edited", app.ActDelete: "deleted for everyone", app.ActForward: "forwarded",
		app.ActPoll: "poll sent", app.ActVote: "voted", app.ActLocation: "location shared", app.ActContact: "contact shared"}[it.Out.Action]
	if done == "" {
		done = "done"
	}
	if got.Status != store.StatusSent {
		if got.Status == store.StatusFailed {
			return fmt.Errorf("not sent: %s. It stays in the outbox as #%d (narada outbox)", got.Error, got.ID)
		}
		return fmt.Errorf("not sent: %s", got.Status)
	}
	fmt.Fprintln(os.Stderr, "narada: "+done)
	return nil
}

// ReplyTo prepares a reply (or reply all) to a thread's last message.
func ReplyTo(acc store.Account, t store.Thread, msgs []store.Message, all bool) store.Outgoing {
	last := msgs[len(msgs)-1]
	// reply to the last message that wasn't yours, if any
	for i := len(msgs) - 1; i >= 0; i-- {
		if !strings.EqualFold(msgs[i].FromAddr, acc.Email) {
			last = msgs[i]
			break
		}
	}
	out := store.Outgoing{Subject: mime.ReplySubject(t.Subject), ThreadID: t.ID, InReplyTo: last.MessageID,
		References: strings.TrimSpace(last.References + " " + last.MessageID)}
	if strings.EqualFold(last.FromAddr, acc.Email) {
		out.To = mime.ParseList(last.To)
	} else if last.ReplyTo != "" {
		out.To = mime.ParseList(last.ReplyTo)
	} else {
		out.To = []string{last.FromAddr}
	}
	if all {
		seen := map[string]bool{strings.ToLower(acc.Email): true}
		for _, x := range out.To {
			seen[strings.ToLower(x)] = true
		}
		for _, x := range append(mime.ParseList(last.To), mime.ParseList(last.Cc)...) {
			if !seen[strings.ToLower(x)] {
				seen[strings.ToLower(x)] = true
				out.Cc = append(out.Cc, x)
			}
		}
	}
	out.Body = fmt.Sprintf("On %s, %s wrote:\n%s", time.UnixMilli(last.Date).Format("Mon 02 Jan 2006 15:04"), fromLine(last), mime.Quote(last.Body))
	return out
}

// Forward prepares a forward of a thread's last message.
func Forward(t store.Thread, msgs []store.Message) store.Outgoing {
	last := msgs[len(msgs)-1]
	body := fmt.Sprintf("---------- Forwarded message ---------\nFrom: %s\nDate: %s\nSubject: %s\nTo: %s\n\n%s",
		fromLine(last), time.UnixMilli(last.Date).Format("Mon 02 Jan 2006 15:04"), last.Subject, last.To, last.Body)
	out := store.Outgoing{Subject: mime.ForwardSubject(t.Subject), Body: body}
	// the original's attachments go along (delete them from Attach: to drop)
	for i, at := range last.Attachments {
		out.Files = append(out.Files, store.File{Name: at.Name, Size: int64(at.Size), Type: at.Type,
			Source: "original: " + at.Name, Ref: fmt.Sprintf("%s/%s/%d", last.Account, last.ID, i)})
	}
	return out
}

// ------------------------------------------------------------------- chat

func chat(a *app.App, args []string) error {
	if len(args) == 0 {
		return usageError("chat what? list, read, send, save")
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "list", "ls":
		fs := flags("narada chat list", "narada chat list [--unread] [--account A] [--json]\n\nSpaces and DMs, most recently active first.")
		unread := fs.Bool("unread", false, "only spaces with unread messages")
		account := fs.String("account", "", "one account")
		asJSON := fs.Bool("json", false, "JSON output")
		if _, err := parse(fs, rest); err != nil {
			return err
		}
		accs, err := accountsFlag(a, *account)
		if err != nil {
			return err
		}
		sps, err := a.Store.Spaces(accs, nil)
		if err != nil {
			return err
		}
		var out []store.Space
		for _, s := range sps {
			if !*unread || s.Unread > 0 {
				out = append(out, s)
			}
		}
		if *asJSON {
			if out == nil {
				out = []store.Space{}
			}
			return printJSON(out)
		}
		for _, s := range out {
			n := "  "
			if s.Unread > 0 {
				n = fmt.Sprintf("%-2d", s.Unread)
			}
			fmt.Printf("%s %-8s %-24.24s %s  [%s]\n", n, When(s.LastActive), SpaceTitle(s), oneLine(s.LastText, 60), s.Name)
		}
		return nil
	case "read", "show":
		fs := flags("narada chat read", "narada chat read <space> [--limit N] [--mark-read] [--json]\n\nA space's recent messages, oldest first. <space> is its id (spaces/...) or name.")
		limit := fs.Int("limit", 50, "at most this many")
		mark := fs.Bool("mark-read", false, "also mark the space read")
		asJSON := fs.Bool("json", false, "JSON output")
		pos, err := parse(fs, rest)
		if err != nil {
			return err
		}
		if len(pos) != 1 {
			return usageError("chat read needs a space")
		}
		sp, err := FindSpace(a, pos[0])
		if err != nil {
			return err
		}
		msgs, err := a.Store.ChatMessages(sp.Account, sp.Name, *limit)
		if err != nil {
			return err
		}
		if *mark {
			ctx, cancel := ctxSignal()
			defer cancel()
			if err := a.MarkSpaceRead(ctx, sp.Account, sp.Name); err != nil {
				return err
			}
		}
		if *asJSON {
			if msgs == nil {
				msgs = []store.ChatMessage{}
			}
			return printJSON(map[string]any{"space": sp, "messages": msgs})
		}
		fmt.Printf("%s\n\n", SpaceTitle(sp))
		for _, m := range msgs {
			who := m.SenderName
			if m.Mine {
				who = "you"
			}
			fmt.Printf("%s  %s\n%s\n", who, When(m.Created), m.Source())
			if len(m.Files) > 0 {
				fmt.Printf("  ↳ narada chat save %s\n", m.Name)
			}
			fmt.Println()
		}
		return nil
	case "save", "download":
		return chatSave(a, rest)
	case "send", "post":
		fs := flags("narada chat send", "narada chat send <space> <text...> [--attach FILE]... [--at WHEN] [--thread T] [--now]\n\nPost in a space or DM (text from stdin when not given). Waits undo_seconds first.")
		thread := fs.String("thread", "", "reply in this thread (spaces/x/threads/y)")
		nowFlag := fs.Bool("now", false, "skip the undo window")
		var attach listFlag
		fs.Var(&attach, "attach", "a file to upload with it (repeat for more)")
		at := fs.String("at", "", "send later: \"tomorrow 9am\", \"in 2h\"...")
		pos, err := parse(fs, rest)
		if err != nil {
			return err
		}
		if len(pos) < 1 {
			return usageError("chat send needs a space")
		}
		sp, err := FindSpace(a, pos[0])
		if err != nil {
			return err
		}
		text := strings.Join(pos[1:], " ")
		if text == "" && (len(attach) == 0 || !term.IsTerminal(int(os.Stdin.Fd()))) {
			b, _ := io.ReadAll(os.Stdin)
			text = strings.TrimSpace(string(b))
		}
		if *nowFlag {
			a.Config.ChatUndoSeconds = 0
		}
		out := store.Outgoing{Space: sp.Name, SpaceName: SpaceTitle(sp), Thread: *thread, Body: text, Files: attach.files()}
		if err := scheduleFlag(&out, *at); err != nil {
			return err
		}
		it, err := a.Queue(sp.Account, "chat", out, app.OriginYou)
		if err != nil {
			return err
		}
		return waitSend(a, it)
	}
	return usageError("unknown chat command %q", sub)
}

// listFlag collects a repeated flag.
type listFlag []string

func (l *listFlag) String() string     { return strings.Join(*l, ",") }
func (l *listFlag) Set(v string) error { *l = append(*l, v); return nil }
func (l listFlag) files() []store.File {
	var out []store.File
	for _, p := range l {
		out = append(out, store.File{Source: p})
	}
	return out
}

func mailSave(a *app.App, args []string) error {
	fs := flags("narada mail save", `narada mail save <thread-id> [N|all] [--dir DIR]

Downloads the thread's attachments (numbered as mail read shows them; all
by default) into DIR, default ~/Downloads/narada. Never overwrites.`)
	dir := fs.String("dir", "", "where to save")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) < 1 {
		return usageError("mail save needs a thread id")
	}
	want := 0
	if len(pos) > 1 && pos[1] != "all" {
		if want, err = strconv.Atoi(pos[1]); err != nil || want < 1 {
			return usageError("N is an attachment number from mail read, or all")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	saved, err := a.SaveThreadAttachments(ctx, pos[0], want, *dir)
	for _, p := range saved {
		fmt.Println(p)
	}
	return err
}

func chatSave(a *app.App, args []string) error {
	fs := flags("narada chat save", `narada chat save <message-id> [N|all] [--dir DIR]

Downloads a chat message's files (chat read --json shows the ids) into
DIR, default ~/Downloads/narada. Drive files open in the browser instead.`)
	dir := fs.String("dir", "", "where to save")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) < 1 {
		return usageError("chat save needs a message id (spaces/x/messages/y)")
	}
	want := 0
	if len(pos) > 1 && pos[1] != "all" {
		if want, err = strconv.Atoi(pos[1]); err != nil || want < 1 {
			return usageError("N is a file number, or all")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	saved, err := a.SaveChatFiles(ctx, pos[0], want, *dir)
	for _, p := range saved {
		fmt.Println(p)
	}
	return err
}

// FindSpace finds a space by id or (part of) its name.
func FindSpace(a *app.App, key string) (store.Space, error) {
	sps, err := a.Store.Spaces(nil, nil)
	if err != nil {
		return store.Space{}, err
	}
	var matches []store.Space
	for _, s := range sps {
		if s.Name == key || "spaces/"+key == s.Name {
			return s, nil
		}
		if strings.Contains(strings.ToLower(SpaceTitle(s)), strings.ToLower(key)) {
			matches = append(matches, s)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return store.Space{}, fmt.Errorf("no space matches %q (narada chat list)", key)
	}
	var names []string
	for _, m := range matches {
		names = append(names, SpaceTitle(m))
	}
	return store.Space{}, fmt.Errorf("%q matches several spaces: %s", key, strings.Join(names, ", "))
}

func SpaceTitle(s store.Space) string {
	switch {
	case s.Alias != "":
		return s.Alias
	case s.DisplayName != "":
		return s.DisplayName
	case s.Type == "DIRECT_MESSAGE":
		return "Direct message"
	case s.Type == "GROUP_CHAT":
		return "Group chat"
	}
	return s.Name
}

func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// ----------------------------------------------------------------- status

type Counts struct {
	Mail int `json:"mail"`
	Chat int `json:"chat"`
	// WhatsApp: chats with unread messages; -1 when WhatsApp isn't linked
	WhatsApp int               `json:"whatsapp"`
	Waiting  int               `json:"waiting_approval"`
	Errors   map[string]string `json:"errors"`
	// CatchingUp: threads a mail sync still has to download, per account
	CatchingUp map[string]int `json:"catching_up"`
	// SetAside: threads set aside after failing to download, per account
	SetAside map[string]int `json:"set_aside"`
	// Queued: threads with a change waiting to reach Gmail; Refused:
	// changes Gmail refused for good; Retrying: sends that failed for a
	// passing reason and go again by themselves (narada mail queue,
	// narada outbox)
	// Waiting: why an account's mail waits (a passing reason; it goes on
	// by itself), per account
	MailWaits map[string]string `json:"mail_waiting"`
	Queued    int               `json:"queued_threads"`
	Refused   int               `json:"refused_changes"`
	Retrying  int               `json:"retrying_sends"`
	// WaitingSignIn: sends and changes waiting for an account to sign in
	// again (narada auth add)
	WaitingSignIn int `json:"waiting_sign_in"`
}

func GetCounts(a *app.App) Counts {
	c := Counts{}
	inbox, _ := a.Store.Threads(store.ThreadQuery{Label: "INBOX", Unread: true})
	c.Mail = len(inbox)
	sps, _ := a.Store.Spaces(nil, nil)
	for _, s := range sps {
		if s.Unread > 0 {
			c.Chat++
		}
	}
	c.WhatsApp = -1
	if wa, ok := a.Store.WhatsApp(); ok {
		c.WhatsApp = 0
		sps, _ := a.Store.Spaces([]string{store.WhatsAppAccount}, nil)
		for _, s := range sps {
			if s.Unread > 0 {
				c.WhatsApp++
			}
		}
		if wa.LastError != "" {
			if c.Errors == nil {
				c.Errors = map[string]string{}
			}
			c.Errors[wa.Name] = wa.LastError
		}
	}
	w, _ := a.Store.Outbox(store.StatusApproval)
	c.Waiting = len(w)
	accs, _ := a.Store.Accounts()
	for _, x := range accs {
		if e := strings.Join(nonEmpty(x.LastError, prefixed("chat: ", x.ChatError)), "; "); e != "" {
			if c.Errors == nil {
				c.Errors = map[string]string{}
			}
			c.Errors[x.Name] = e
		}
		if n := a.Store.PendingCount(x.Name); n > 0 {
			if c.CatchingUp == nil {
				c.CatchingUp = map[string]int{}
			}
			c.CatchingUp[x.Name] = n
		}
	}
	c.MailWaits = map[string]string{}
	for _, x := range accs {
		if until := a.GmailRest(x.Name); time.Now().Before(until) {
			c.MailWaits[x.Name] = "Gmail asked narada to slow down; goes on at " + until.Format("15:04")
		} else if x.MailWait != "" {
			c.MailWaits[x.Name] = x.MailWait
		}
	}
	c.SetAside = map[string]int{}
	for _, x := range accs {
		if n := a.Store.SetAside(x.Name); n > 0 {
			c.SetAside[x.Name] = n
		}
	}
	if c.CatchingUp == nil {
		c.CatchingUp = map[string]int{}
	}
	if c.Errors == nil {
		c.Errors = map[string]string{}
	}
	for _, x := range accs {
		if n := a.Store.SignInWaits(x.Name); n > 0 {
			c.WaitingSignIn += n
			if c.Errors[x.Name] == "" {
				c.Errors[x.Name] = google.SignedOut + ": run narada auth add " + x.Name
			}
		}
	}
	c.Queued, c.Refused = a.Store.MailActionCounts("")
	c.Retrying = a.Store.RetryingSends()
	return c
}

func status(a *app.App, args []string) error {
	fs := flags("narada status", "narada status [--json | --tmux]\n\nUnread mail threads in the inbox, and chat spaces and WhatsApp chats with\nunread messages.\n--tmux prints a status-line segment (empty when there is nothing).")
	asJSON := fs.Bool("json", false, "JSON output")
	tmux := fs.Bool("tmux", false, "a tmux status-line segment")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	c := GetCounts(a)
	switch {
	case *asJSON:
		return printJSON(c)
	case *tmux:
		var parts []string
		if c.Waiting > 0 {
			parts = append(parts, fmt.Sprintf("#[fg=#{?@red,#{@red},red}]󰀦 %d#[default]", c.Waiting))
		}
		if c.Mail > 0 {
			parts = append(parts, fmt.Sprintf("󰇮 %d", c.Mail))
		}
		if c.Chat > 0 {
			parts = append(parts, fmt.Sprintf("󰭹 %d", c.Chat))
		}
		if c.WhatsApp > 0 {
			parts = append(parts, fmt.Sprintf("󰖣 %d", c.WhatsApp))
		}
		behind := 0
		for _, n := range c.CatchingUp {
			behind += n
		}
		if behind > 0 {
			parts = append(parts, fmt.Sprintf("󰇮 ↓%d", behind)) // catching up: on its way, nothing to do
		}
		if c.Refused > 0 {
			parts = append(parts, fmt.Sprintf("#[fg=#{?@red,#{@red},red}]󰇮 ✗%d#[default]", c.Refused)) // needs you
		} else if len(c.Errors) > 0 {
			parts = append(parts, "#[fg=#{?@red,#{@red},red}]󰇮 !#[default]") // narada doctor says what
		}
		fmt.Print(strings.Join(parts, "  "))
		return nil
	}
	fmt.Printf("mail: %d unread\nchat: %d spaces unread\n", c.Mail, c.Chat)
	if c.WhatsApp >= 0 {
		fmt.Printf("whatsapp: %d chats unread\n", c.WhatsApp)
	}
	if c.Waiting > 0 {
		fmt.Printf("waiting for your approval: %d (narada approve)\n", c.Waiting)
	}
	for acc, n := range c.CatchingUp {
		fmt.Printf("%s: catching up, %s still to download\n", acc, plural(n, "thread", "threads"))
	}
	for acc, why := range c.MailWaits {
		fmt.Printf("%s: %s; it goes on by itself\n", acc, why)
	}
	if c.Queued > 0 {
		fmt.Printf("on their way to Gmail: changes to %s (narada mail queue)\n", plural(c.Queued, "thread", "threads"))
	}
	if c.Refused > 0 {
		fmt.Printf("Gmail refused %s (narada mail queue)\n", plural(c.Refused, "change", "changes"))
	}
	if c.Retrying > 0 {
		fmt.Printf("sends going again by themselves: %d (narada outbox)\n", c.Retrying)
	}
	if c.WaitingSignIn > 0 {
		fmt.Printf("waiting for you to sign in again: %d (narada auth add)\n", c.WaitingSignIn)
	}
	for acc, e := range c.Errors {
		fmt.Printf("%s: %s\n", acc, e)
	}
	return nil
}

func syncCmd(a *app.App, args []string) error {
	fs := flags("narada sync", "narada sync [--account A]\n\nSync mail and chat now.")
	account := fs.String("account", "", "one account")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	ctx, cancel := ctxSignal()
	defer cancel()
	names := a.AccountNames()
	if *account != "" {
		acc, err := a.ResolveAccount(*account)
		if err != nil {
			return err
		}
		names = []string{acc.Name}
	}
	if len(names) == 0 {
		return errors.New("no account yet: run `narada auth add work`")
	}
	var failed bool
	tty := isTerminal(os.Stderr)
	for _, n := range names {
		start := time.Now()
		if until := a.GmailRest(n); time.Now().Before(until) {
			fmt.Fprintf(os.Stderr, "%s: Gmail asked narada to slow down; waiting until %s…\n", n, until.Format("15:04:05"))
		}
		if tty {
			a.Progress = func(done, total int) {
				fmt.Fprintf(os.Stderr, "\r%s: %d/%d threads…\033[K", n, done, total)
			}
		}
		_, err := a.SyncMail(ctx, n)
		a.Progress = nil
		if tty {
			fmt.Fprint(os.Stderr, "\r\033[K")
		}
		if errors.Is(err, app.ErrBusy) {
			// the background sync holds this account: say so, never "synced"
			msg := "the background sync is syncing it now"
			if acc, _ := a.Store.Account(n); acc.MailWait != "" {
				msg += " (" + acc.MailWait + ")"
			}
			if left := a.Store.PendingCount(n); left > 0 {
				msg += "; " + plural(left, "thread", "threads") + " still to come (narada mail queue)"
			}
			fmt.Fprintf(os.Stderr, "%s: %s\n", n, msg)
			_, _ = a.SyncChat(ctx, n)
			continue
		}
		if err == nil {
			_, err = a.SyncChat(ctx, n)
		}
		if err != nil {
			acc, _ := a.Store.Account(n)
			if google.IsTransient(err) {
				// passing: it goes on by itself; not a failure
				msg := firstNonEmpty(acc.MailWait, err.Error())
				if left := a.Store.PendingCount(n); left == 1 {
					msg += "; 1 thread still to come, it downloads by itself (narada mail queue)"
				} else if left > 1 {
					msg += fmt.Sprintf("; %d threads still to come, they download by themselves (narada mail queue)", left)
				} else {
					msg += "; it goes on by itself"
				}
				fmt.Fprintf(os.Stderr, "%s: %s\n", n, msg)
				continue
			}
			failed = true
			fmt.Fprintf(os.Stderr, "%s: %s\n", n, firstNonEmpty(acc.LastError, acc.ChatError, err.Error()))
			continue
		}
		if left := a.Store.PendingCount(n); left > 0 {
			fmt.Fprintf(os.Stderr, "%s: newest mail in (%s); %s still to come, by itself (narada mail queue)\n",
				n, time.Since(start).Round(100*time.Millisecond), plural(left, "older changed thread", "older changed threads"))
			continue
		}
		fmt.Fprintf(os.Stderr, "%s: synced in %s\n", n, time.Since(start).Round(100*time.Millisecond))
	}
	if !a.DaemonRunning() {
		// nobody else sends what is due, or takes queued mail changes
		a.DeliverDue(ctx)
		a.FlushMailChanges(ctx)
	}
	if failed {
		return exitError{1, ""}
	}
	return nil
}

// ----------------------------------------------------------------- outbox

// scheduleFlag reads --at into the message.
func scheduleFlag(out *store.Outgoing, at string) error {
	if strings.TrimSpace(at) == "" {
		return nil
	}
	t, err := app.ParseWhen(at, time.Now())
	if err != nil {
		return usageError("--at: %v", err)
	}
	out.ScheduledFor = t.UnixMilli()
	return nil
}

func outbox(a *app.App, args []string) error {
	if len(args) > 0 && args[0] == "reschedule" {
		if len(args) < 3 {
			return usageError("outbox reschedule <id> <when>")
		}
		id, err := strconv.ParseInt(strings.TrimPrefix(args[1], "#"), 10, 64)
		if err != nil {
			return usageError("bad id %q", args[1])
		}
		t, err := app.ParseWhen(strings.Join(args[2:], " "), time.Now())
		if err != nil {
			return err
		}
		if err := a.Reschedule(id, t); err != nil {
			return err
		}
		fmt.Printf("#%d goes out %s\n", id, t.Format("Mon 02 Jan 15:04"))
		return nil
	}
	if len(args) > 0 && args[0] == "cancel" {
		if len(args) != 2 {
			return usageError("outbox cancel <id>")
		}
		id, err := strconv.ParseInt(strings.TrimPrefix(args[1], "#"), 10, 64)
		if err != nil {
			return usageError("bad id %q", args[1])
		}
		if err := a.Cancel(id); err != nil {
			return err
		}
		fmt.Println("cancelled, " + a.AfterCancel(id))
		return nil
	}
	fs := flags("narada outbox", "narada outbox [--json]\nnarada outbox cancel <id>\nnarada outbox reschedule <id> <when>\n\nSends of the last week and scheduled ones: waiting for approval, scheduled, in the undo window, retrying (a passing failure; it goes again by itself), sent, failed.")
	asJSON := fs.Bool("json", false, "JSON output")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	items, err := a.Store.Outbox()
	if err != nil {
		return err
	}
	if *asJSON {
		if items == nil {
			items = []store.OutboxItem{}
		}
		return printJSON(items)
	}
	if len(items) == 0 {
		fmt.Println("nothing sent this week")
	}
	for _, it := range items {
		what := it.Out.Subject
		to := strings.Join(it.Out.To, ", ")
		if it.Kind == "chat" {
			what, to = oneLine(it.Out.Body, 40), it.Out.SpaceName
		}
		for _, f := range it.Out.Files {
			what = strings.TrimSpace(what + " 📎 " + f.Name)
		}
		status := it.Status
		if it.Status == store.StatusQueued && it.Error != "" {
			status = "retrying"
		}
		if it.Status == store.StatusQueued && it.Out.ScheduledFor > 0 {
			status = "scheduled"
			what += "  ⏰ " + app.SendTime(time.UnixMilli(it.Out.ScheduledFor), time.Now())
		}
		fmt.Printf("#%-4d %-9s %-5s %-6s %-28.28s %s\n", it.ID, status, it.Kind, it.Origin, to, what)
		if it.Error != "" && it.Status != store.StatusCancelled && it.Status != store.StatusSent {
			fmt.Printf("      %s\n", it.Error)
		}
	}
	return nil
}

// ------------------------------------------------------------ mail queue

// describeChange says what a mail change does, in words.
func describeChange(x store.MailAction) string {
	switch x.Op {
	case store.OpTrash:
		return "trash"
	case store.OpUntrash:
		return "untrash"
	}
	words := map[string][2]string{"UNREAD": {"unread", "read"}, "INBOX": {"unarchive", "archive"}, "STARRED": {"star", "unstar"}}
	var parts []string
	for _, l := range x.Add {
		if w, ok := words[l]; ok {
			parts = append(parts, w[0])
		} else {
			parts = append(parts, "label +"+l)
		}
	}
	for _, l := range x.Remove {
		if w, ok := words[l]; ok {
			parts = append(parts, w[1])
		} else {
			parts = append(parts, "label -"+l)
		}
	}
	return strings.Join(parts, ", ")
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// queueState is a change's state in the words `mail queue` uses, in text
// and JSON alike: waiting, sending, refused, done.
func queueState(x store.MailAction) string {
	switch x.State {
	case store.ActionRunning:
		return "sending"
	case store.ActionFailed:
		return "refused"
	case store.ActionDone:
		return "done"
	}
	return "waiting"
}

const queueHelp = `narada mail queue [--json]
narada mail queue retry <id>
narada mail queue cancel <id>
narada mail queue refetch

Work waiting for Gmail: threads a sync is still downloading, and changes
(read, archive, star, labels, trash) Gmail hasn't taken yet. Those go by
themselves. A change Gmail refused for good is put back here as it was and
stays listed with Gmail's reason until you retry or cancel it.
  retry <id>   send a refused change again, or a waiting one now
  cancel <id>  drop a waiting change (undone here) or a refused one
  refetch      try the threads set aside (Gmail kept failing to give them) again
`

func mailQueue(a *app.App, args []string) error {
	if len(args) > 0 && args[0] == "refetch" {
		if len(args) > 1 {
			return usageError("mail queue refetch takes no arguments")
		}
		n, err := a.Store.RefetchSetAside("")
		if err != nil {
			return err
		}
		a.Settle()
		switch n {
		case 0:
			fmt.Println("nothing set aside: every thread downloads normally")
		case 1:
			fmt.Println("1 thread back in the queue; the next sync tries it again")
		default:
			fmt.Printf("%d threads back in the queue; the next sync tries them again\n", n)
		}
		return nil
	}
	if len(args) > 0 && (args[0] == "retry" || args[0] == "cancel") {
		if len(args) != 2 {
			return usageError("mail queue %s needs a change id (narada mail queue lists them)", args[0])
		}
		id, err := strconv.ParseInt(strings.TrimPrefix(args[1], "#"), 10, 64)
		if err != nil {
			return usageError("bad change id %q (narada mail queue lists them)", args[1])
		}
		x, err := a.Store.MailAction(id)
		if err != nil {
			return fmt.Errorf("no change #%d (narada mail queue lists them)", id)
		}
		if args[0] == "cancel" {
			if err := a.CancelMailChange(id); err != nil {
				return err
			}
			if x.State == store.ActionFailed {
				fmt.Printf("Dropped #%d (%s, %s); it was already back as it was\n", id, describeChange(x), plural(len(x.Threads), "thread", "threads"))
			} else {
				fmt.Printf("Cancelled #%d (%s, %s): undone here; Gmail never got it\n", id, describeChange(x), plural(len(x.Threads), "thread", "threads"))
			}
			return nil
		}
		ctx, cancel := ctxSignal()
		defer cancel()
		if x.State == store.ActionQueued {
			_ = a.Store.DeferMailAction(id, 0) // its turn is now
			a.FlushMailChanges(ctx)
			x, _ = a.Store.MailAction(id)
			if x.State == store.ActionDone {
				fmt.Printf("#%d went to Gmail\n", id)
			} else {
				next := ""
				if x.NextAt > time.Now().UnixMilli() {
					next = "; next try " + time.UnixMilli(x.NextAt).Format("15:04:05")
				}
				fmt.Printf("#%d waits: %s%s, it goes by itself\n", id, firstNonEmpty(x.Error, "Gmail hasn't taken it yet"), next)
			}
			return nil
		}
		err = a.RetryMailChange(ctx, id)
		switch {
		case err == nil:
			fmt.Printf("#%d went to Gmail\n", id)
		case app.IsQueued(err):
			a.Settle()
			fmt.Printf("#%d: %v\n", id, err)
		default:
			return err
		}
		return nil
	}
	if len(args) > 0 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Print(queueHelp)
		return nil
	}
	fs := flags("narada mail queue", queueHelp)
	asJSON := fs.Bool("json", false, "JSON output")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return usageError("unknown mail queue command %q: retry <id>, cancel <id> or refetch", pos[0])
	}
	_ = a.Store.RecoverMailActions() // what a dead process left "sending"
	acts, err := a.Store.MailActions()
	if err != nil {
		return err
	}
	// done ones only while fresh (the last hour) and when they did something
	var show []store.MailAction
	for _, x := range acts {
		if x.State == store.ActionDone && (x.DoneCount == 0 || time.Since(time.UnixMilli(x.Created)) > time.Hour) {
			continue
		}
		show = append(show, x)
	}
	accs, _ := a.Store.Accounts()
	if *asJSON {
		type accOut struct {
			Account    string `json:"account"`
			CatchingUp int    `json:"catching_up"`
			SetAside   int    `json:"set_aside"`
		}
		type change struct {
			ID      int64    `json:"id"`
			Account string   `json:"account"`
			What    string   `json:"what"`
			State   string   `json:"state"`
			Threads []string `json:"threads"`
			Done    int      `json:"done"`
			Add     []string `json:"add"`
			Remove  []string `json:"remove"`
			Error   string   `json:"error"`
			NextTry string   `json:"next_try"`
		}
		out := struct {
			Accounts []accOut `json:"accounts"`
			Changes  []change `json:"changes"`
		}{Accounts: []accOut{}, Changes: []change{}}
		for _, x := range accs {
			out.Accounts = append(out.Accounts, accOut{x.Name, a.Store.PendingCount(x.Name), a.Store.SetAside(x.Name)})
		}
		for _, x := range show {
			c := change{ID: x.ID, Account: x.Account, What: describeChange(x), State: queueState(x), Threads: nonNilList(x.Threads),
				Done: x.DoneCount, Add: nonNilList(x.Add), Remove: nonNilList(x.Remove), Error: x.Error}
			if x.State == store.ActionQueued && x.NextAt > time.Now().UnixMilli() {
				c.NextTry = time.UnixMilli(x.NextAt).Format(time.RFC3339)
			}
			out.Changes = append(out.Changes, c)
		}
		return printJSON(out)
	}
	quiet := true
	for _, x := range accs {
		if n := a.Store.PendingCount(x.Name); n > 0 {
			quiet = false
			fmt.Printf("%s: catching up, %s still to download (newest first)\n", x.Name, plural(n, "thread", "threads"))
		}
		if n := a.Store.SetAside(x.Name); n > 0 {
			quiet = false
			it := "them"
			if n == 1 {
				it = "it"
			}
			fmt.Printf("%s: %s set aside: Gmail kept failing to give %s (narada mail queue refetch tries again)\n", x.Name, plural(n, "thread", "threads"), it)
		}
	}
	for _, x := range show {
		quiet = false
		var state string
		switch x.State {
		case store.ActionDone:
			state = "done      " + plural(x.DoneCount, "thread", "threads")
		case store.ActionFailed:
			state = "refused   " + plural(len(x.Threads), "thread", "threads")
		case store.ActionRunning:
			state = "sending   " + plural(len(x.Threads), "thread", "threads") + " left"
		default:
			state = "waiting   " + plural(len(x.Threads), "thread", "threads")
			if x.NextAt > time.Now().UnixMilli() {
				state += ", next try " + time.UnixMilli(x.NextAt).Format("15:04:05")
			}
		}
		fmt.Printf("#%-4d %-8s %-12s %s\n", x.ID, x.Account, describeChange(x), state)
		if x.Error != "" {
			fmt.Printf("      %s\n", x.Error)
		}
		if x.State == store.ActionFailed {
			fmt.Printf("      narada mail queue retry %d · narada mail queue cancel %d\n", x.ID, x.ID)
		}
	}
	if quiet {
		fmt.Println("nothing waiting: Gmail has everything")
	} else if !a.DaemonRunning() {
		fmt.Fprintln(os.Stderr, "narada: the background sync isn't running: waiting work goes when narada runs (narada service install)")
	}
	return nil
}

func nonNilList(x []string) []string {
	if x == nil {
		return []string{}
	}
	return x
}

func nonEmpty(xs ...string) []string {
	var out []string
	for _, x := range xs {
		if x != "" {
			out = append(out, x)
		}
	}
	return out
}

func prefixed(p, s string) string {
	if s == "" {
		return ""
	}
	return p + s
}

func isTerminal(f *os.File) bool { return term.IsTerminal(int(f.Fd())) }
