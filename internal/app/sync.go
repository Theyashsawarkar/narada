package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf16"

	"github.com/Theyashsawarkar/narada/internal/chatfmt"
	"github.com/Theyashsawarkar/narada/internal/google"
	"github.com/Theyashsawarkar/narada/internal/mime"
	"github.com/Theyashsawarkar/narada/internal/store"
)

// News is what a sync found that deserves a notification.
type News struct {
	Account string
	Title   string
	Body    string
	Key     string // thread id or space name, to open it
	Chat    bool
}

// SyncMail brings an account's mail up to date: the change feed when
// there is a history id, else (first run, or the id expired) a fresh
// sync of the last InitialDays.
func (a *App) SyncMail(ctx context.Context, account string) ([]News, error) {
	acc, err := a.Store.Account(account)
	if err != nil {
		return nil, err
	}
	c, err := a.Client(account)
	if err != nil {
		_ = a.Store.SetError(account, err.Error()) // not signed in: the screen and the bar say so
		return nil, err
	}
	unlock, ok := a.lock("mail-" + account)
	if !ok {
		return nil, ErrBusy // another narada is syncing this account right now
	}
	defer unlock()
	before := a.stored(account).Load()
	news, err := a.syncMail(ctx, c, acc)
	if err != nil {
		if google.IsAuthExpired(err) {
			a.ForgetClient(account) // a sign-in elsewhere is picked up
		}
		if google.IsTransient(err) && a.stored(account).Load() > before {
			// Gmail slowed it down, but the newest mail is in and the
			// rest is on its way: not an error, the next sync goes on
			_ = a.Store.SetMailProgress(account)
			return news, nil
		}
		switch {
		case errors.Is(ctx.Err(), context.Canceled):
			// stopped by us (narada quitting): nothing to say
		case errors.As(err, new(*threadError)):
			// one thread Gmail won't give: the rest of the mail is fine;
			// it is tried a few more times, then set aside (listed)
			_ = a.Store.SetMailWait(account, fmt.Sprintf("Gmail couldn't give a thread (%s); trying again, set aside after %d tries",
				strings.TrimPrefix(a.explain(account, err), "Gmail refused it: "), 5))
			return news, nil
		case google.IsTransient(err):
			// passing: mail waits, it isn't broken (no red, no "failed")
			_ = a.Store.SetMailWait(account, a.explain(account, err))
		default:
			_ = a.Store.SetError(account, a.explain(account, err))
		}
		return news, err
	}
	// then a slice of older mail, until the whole mailbox is here
	if _, err := a.backfill(ctx, c, acc.Name, BackfillBudget); err != nil && ctx.Err() == nil {
		if google.IsTransient(err) {
			_ = a.Store.SetMailWait(account, "older mail: "+a.explain(account, err)) // passing
		} else {
			_ = a.Store.SetError(account, "older mail: "+a.explain(account, err))
		}
	}
	return news, nil
}

// BackfillBudget is how many older threads one sync downloads: ~1,500
// quota units, well inside Gmail's per-minute limit next to the rest.
var BackfillBudget = 150

// KeepQuery turns the keep setting into the Gmail search the backfill
// covers ("" = everything; ok=false: no backfill).
func KeepQuery(keep string) (q string, ok bool) {
	keep = strings.ToLower(strings.TrimSpace(keep))
	switch keep {
	case "", "all":
		return "", true
	case "none", "no", "off", "0":
		return "", false
	}
	n, unit := keep[:len(keep)-1], keep[len(keep)-1:]
	if _, err := strconv.Atoi(n); err != nil {
		return "", true
	}
	switch unit {
	case "d", "m", "y":
		return "newer_than:" + n + unit, true
	case "w":
		w, _ := strconv.Atoi(n)
		return fmt.Sprintf("newer_than:%dd", 7*w), true
	}
	return "", true
}

// backfill downloads up to budget threads not in the local copy yet,
// newest first, a page at a time, remembering where it got to. Returns
// how many it fetched.
func (a *App) backfill(ctx context.Context, c *google.Client, account string, budget int) (int, error) {
	acc, err := a.Store.Account(account)
	if err != nil || acc.MailSynced == 0 {
		return 0, err
	}
	q, ok := KeepQuery(a.Config.Keep)
	if !ok {
		return 0, nil
	}
	if a.Store.PendingCount(account) > 0 {
		return 0, nil // new mail first: older mail once the queue is empty
	}
	b := a.Store.Backfill(account)
	if b.Query != q { // first run, or keep changed: start over
		b = store.Backfill{Query: q}
	}
	if b.Done {
		return 0, nil
	}
	if b.Total == 0 || b.Page == "" {
		if n, err := c.ThreadsTotal(ctx); err == nil {
			b.Total = n
		}
	}
	fetched := 0
	for pages := 0; fetched < budget && pages < 10; pages++ {
		ids, next, err := c.ThreadsPage(ctx, q, b.Page, 100)
		if err != nil {
			return fetched, err
		}
		var missing []string
		for _, id := range ids {
			if !a.Store.HasThread(account, id) {
				missing = append(missing, id)
			}
		}
		if len(missing) > 0 {
			if _, err := a.fetchThreads(ctx, c, acc, missing, false); err != nil {
				var te *threadError
				if !errors.As(err, &te) {
					return fetched, err // the page is kept: tried again next time
				}
				// threads that fail for their own reason go to the download
				// queue (tried a few times, then set aside); the page goes on
				if err := a.Store.AddPendingLast(account, te.ids); err != nil {
					return fetched, err
				}
				for _, id := range te.ids {
					a.Store.PendingFailed(account, id, store.SetAsideTries)
				}
			}
			fetched += len(missing)
		}
		b.Page = next
		if next == "" {
			b.Done = true
		}
		if err := a.Store.SetBackfill(account, b); err != nil {
			return fetched, err
		}
		if b.Done {
			break
		}
	}
	return fetched, nil
}

func (a *App) syncMail(ctx context.Context, c *google.Client, acc store.Account) ([]News, error) {
	historyID := acc.HistoryID
	fresh := acc.HistoryID == ""
	if !fresh {
		ch, hid, err := c.Changes(ctx, acc.HistoryID)
		if google.IsNotFound(err) {
			fresh = true
		} else if err != nil {
			return nil, err
		} else {
			// label changes (yours from any device, narada's own) are laid
			// straight on the local copy: no download for them; only
			// threads with new or deleted messages, or not here yet, are
			// fetched
			ids := ch.Threads
			for _, id := range ch.Deleted {
				_ = a.Store.ForgetVersion(acc.Name, id) // stale: the download replaces it
			}
			for _, l := range ch.Labels {
				if thread, ok := a.Store.ApplyMessageLabels(acc.Name, l.MsgID, l.Add, l.Remove, l.HistoryID); ok {
					a.overlayQueued(acc.Name, thread)
				} else {
					ids = append(ids, l.ThreadID)
				}
			}
			// the changed threads are safe in the queue: the history id
			// moves on now, so a rate limit or a crash halfway through the
			// downloads never makes the next sync start over
			if err := a.Store.AddPending(acc.Name, ids, true); err != nil {
				return nil, err
			}
			if err := a.Store.SetHistoryID(acc.Name, hid); err != nil {
				return nil, err
			}
			historyID = hid
		}
	}
	if fresh {
		email, hid, err := c.Profile(ctx)
		if err != nil {
			return nil, err
		}
		if acc.Email == "" && email != "" {
			acc.Email = email
			_ = a.Store.AddAccount(acc)
		}
		ids, err := c.ListThreads(ctx, fmt.Sprintf("newer_than:%dd", a.Config.InitialDays), nil, a.Config.MaxThreads)
		if err != nil {
			return nil, err
		}
		// threads fetched in the last day are kept, not fetched again
		cutoff := time.Now().Add(-24 * time.Hour).UnixMilli()
		var todo []string
		for i := len(ids) - 1; i >= 0; i-- { // oldest first: the newest is fetched first
			if !a.Store.FetchedSince(acc.Name, ids[i], cutoff) {
				todo = append(todo, ids[i])
			}
		}
		if err := a.Store.AddPending(acc.Name, todo, false); err != nil {
			return nil, err
		}
		if labels, err := c.Labels(ctx); err == nil {
			var ls []store.Label
			for _, l := range labels {
				ls = append(ls, store.Label{ID: l.ID, Name: l.Name, Type: strings.ToLower(l.Type)})
			}
			_ = a.Store.PutLabels(acc.Name, ls)
		}
		if err := a.Store.SetHistoryID(acc.Name, hid); err != nil {
			return nil, err
		}
		historyID = hid
	}
	// sections with a server-side query
	for _, s := range a.allSections() {
		if s.Query == "" {
			continue
		}
		ids, err := c.ListThreads(ctx, s.Query, nil, 100)
		if err != nil {
			// one section's query failing doesn't hold up the mail: it
			// keeps its threads and is asked again next time
			log.Printf("%s: section %s: %v", acc.Name, s.Name, err)
			if google.IsRateLimit(err) || google.IsAuthExpired(err) {
				break
			}
			continue
		}
		if err := a.Store.SetSectionThreads(acc.Name, s.Name, ids); err != nil {
			return nil, err
		}
		var missing []string
		for i := len(ids) - 1; i >= 0; i-- {
			if !a.Store.HasThread(acc.Name, ids[i]) {
				missing = append(missing, ids[i])
			}
		}
		// older mail a section found waits behind new mail
		if err := a.Store.AddPendingLast(acc.Name, missing); err != nil {
			return nil, err
		}
	}
	news, done, progressed, err := a.drainPending(ctx, c, acc)
	if err != nil {
		var te *threadError
		if errors.As(err, &te) && progressed {
			_ = a.Store.SetMailProgress(acc.Name) // the rest came: only these wait
		}
		return news, err
	}
	if !done {
		// out of time for this round: what came is kept, the next sync
		// goes on from here (newest mail in only if anything came)
		if progressed {
			return news, a.Store.SetMailProgress(acc.Name)
		}
		return news, nil
	}
	return news, a.Store.SetHistory(acc.Name, historyID)
}

// stored counts the threads this process has stored for an account (a
// sync that stored any made progress, whatever else went wrong).
func (a *App) stored(account string) *atomic.Int64 {
	v, _ := a.storedN.LoadOrStore(account, new(atomic.Int64))
	return v.(*atomic.Int64)
}

// pendingChunk is the most queued threads one round of downloads takes.
var pendingChunk = 60

// drainReserve is the time a sync keeps back at the end: it stops
// downloading with this much left, so it ends cleanly, not mid-thread.
var drainReserve = 20 * time.Second

// drainPending downloads the queued threads, newest first, until none are
// left (done), the time is nearly up, or Google refuses.
func (a *App) drainPending(ctx context.Context, c *google.Client, acc store.Account) (news []News, done, progressed bool, err error) {
	total, fetched := a.Store.PendingCount(acc.Name), 0
	progress := a.Progress // one bar over every round
	stored := a.stored(acc.Name).Load()
	// threads that failed for their own reason this time: left for the
	// next sync (and set aside after a few), never blocking the rest
	var own *threadError
	skip := map[string]bool{}
	finish := func(done bool, err error) ([]News, bool, bool, error) {
		if err == nil && own != nil {
			err = own
		}
		progressed = a.stored(acc.Name).Load() > stored
		return news, done, progressed, err
	}
	for {
		chunk := pendingChunk
		if dl, ok := ctx.Deadline(); ok {
			left := time.Until(dl) - drainReserve
			if left <= 0 {
				return finish(false, nil)
			}
			// as many as the pace allows in the time left (10 units each)
			rate, _ := c.Throttled()
			chunk = min(chunk, max(6, int(left.Seconds()*rate/10)))
		}
		batch, err := a.Store.Pending(acc.Name, chunk+len(skip))
		if err != nil {
			return finish(false, err)
		}
		var ids []string
		notify := map[string]bool{}
		for _, p := range batch {
			if !skip[p.ID] && len(ids) < chunk {
				ids = append(ids, p.ID)
				notify[p.ID] = p.Notify
				skip[p.ID] = true // once per drain: one still queued after it waits for the next sync
			}
		}
		if len(ids) == 0 {
			return finish(a.Store.PendingCount(acc.Name) == 0, nil)
		}
		base := fetched
		var each func(d, t int)
		if progress != nil {
			each = func(d, _ int) { progress(base+d, max(total, base+d)) }
		}
		n, err := a.fetchThreadsNotify(ctx, c, acc, ids, notify, each)
		fetched += len(ids)
		news = append(news, n...)
		var te *threadError
		switch {
		case errors.As(err, &te):
			if own == nil {
				own = &threadError{err: te.err}
			}
			own.ids = append(own.ids, te.ids...)
		case err != nil:
			if errors.Is(err, context.DeadlineExceeded) && ctx.Err() != nil {
				return finish(false, nil) // our own time ran out: the rest next time
			}
			return finish(false, err)
		}
	}
}

func dedupe(ids []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// fetchThreads downloads threads into the local copy (notify: tell about
// new mail in them).
func (a *App) fetchThreads(ctx context.Context, c *google.Client, acc store.Account, ids []string, notify bool) ([]News, error) {
	n := map[string]bool{}
	for _, id := range ids {
		n[id] = notify
	}
	return a.fetchThreadsNotify(ctx, c, acc, ids, n, a.Progress)
}

// fetchThreadsNotify downloads threads, six at a time. Each one fetched
// (or found gone) leaves the pending queue. When Google says "too fast"
// no more are started: the rest wait in the queue for the next sync.
func (a *App) fetchThreadsNotify(ctx context.Context, c *google.Client, acc store.Account, ids []string, notify map[string]bool, progress func(done, total int)) ([]News, error) {
	type res struct {
		id      string
		t       google.GmailThread
		err     error
		started int64 // when its download began
	}
	// background work: what you do goes before it in Gmail's pace
	wctx, stop := context.WithCancel(google.LowPriority(ctx))
	defer stop()
	jobs := make(chan string)
	out := make(chan res)
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for id := range jobs {
				started := time.Now().UnixMilli()
				t, err := c.GetThread(wctx, id)
				out <- res{id, t, err, started}
			}
		}()
	}
	go func() {
		defer close(jobs)
		for _, id := range ids {
			select {
			case jobs <- id:
			case <-wctx.Done():
				return
			}
		}
	}()
	go func() { wg.Wait(); close(out) }()

	// news only for mail of the last day at most: a sync catching up
	// after a week away doesn't announce the whole week
	since := max(acc.MailSynced-60_000, time.Now().Add(-24*time.Hour).UnixMilli())
	var news []News
	var firstErr error
	var own *threadError // threads that failed for their own reason
	done := 0
	for r := range out {
		done++
		if progress != nil {
			progress(done, len(ids))
		}
		if r.err != nil {
			if google.IsNotFound(r.err) {
				_ = a.Store.DeleteThread(acc.Name, r.id)
				_ = a.Store.DonePending(acc.Name, r.id)
				continue
			}
			if ownFault(r.err) {
				// this thread's own failure: the others go on
				if own == nil {
					own = &threadError{err: r.err}
				}
				own.ids = append(own.ids, r.id)
			} else if firstErr == nil || errors.Is(firstErr, context.Canceled) && ctx.Err() == nil {
				firstErr = r.err
			}
			switch {
			case google.IsRateLimit(r.err) || google.IsAuthExpired(r.err):
				stop() // the others stop too: no use asking again now
			case ownFault(r.err) && ctx.Err() == nil && wctx.Err() == nil:
				// this thread itself fails (too big, unreadable): a few
				// more tries, then set aside so it can't block the rest
				if a.Store.PendingFailed(acc.Name, r.id, store.SetAsideTries) {
					log.Printf("%s: thread %s set aside after 5 failed downloads: %v", acc.Name, r.id, r.err)
				}
			}
			continue
		}
		t, msgs := convertThread(acc, r.t)
		a.applyQueuedChanges(acc.Name, &t, msgs, r.started)
		err := store.ErrOlder // a copy that can't be placed against a change of unknown version: as an older one
		if !a.Store.UnknownDoneSince(acc.Name, r.id, r.started) {
			err = a.Store.PutThread(acc.Name, t, msgs)
		}
		if err != nil {
			if errors.Is(err, store.ErrOlder) {
				// Gmail's copy was from before a change already here:
				// fetched again (still queued), never taken for stored; one
				// that keeps coming back older is set aside like a thread
				// that keeps failing (it can't block the account for good)
				if a.Store.HasPending(acc.Name, r.id) {
					a.Store.PendingFailed(acc.Name, r.id, store.SetAsideTries)
				} else {
					_ = a.Store.AddPending(acc.Name, []string{r.id}, false)
				}
				continue
			}
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		_ = a.Store.DonePending(acc.Name, r.id)
		a.stored(acc.Name).Add(1)
		for _, m := range msgs {
			sent := has(m.Labels, "SENT")
			if sent {
				for _, addr := range append(mime.ParseList(m.To), mime.ParseList(m.Cc)...) {
					_ = a.Store.NoteContact(acc.Name, addr, "", true, m.Date)
				}
			} else {
				_ = a.Store.NoteContact(acc.Name, m.FromAddr, m.FromName, false, m.Date)
			}
			if notify[r.id] && !sent && m.Date > since && has(m.Labels, "UNREAD") && has(m.Labels, "INBOX") &&
				a.Store.FirstNotify(acc.Name, "m:"+m.ID) {
				news = append(news, News{Account: acc.Name, Title: displayName(m.FromName, m.FromAddr), Body: m.Subject, Key: t.ID})
			}
		}
	}
	if firstErr != nil {
		return news, firstErr
	}
	if err := ctx.Err(); err != nil {
		return news, err
	}
	if own != nil {
		return news, own
	}
	return news, nil
}

// ownFault: a download failed because of the thread itself (Gmail
// refused it, or sent what can't be read), not because it was stopped,
// slowed down, signed out or refused for the whole account. Only those
// count toward setting a thread aside.
func ownFault(err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) ||
		google.IsTransient(err) || google.IsAuthExpired(err) || google.IsRateLimit(err) {
		return false
	}
	var e *google.APIError
	if errors.As(err, &e) {
		// Gmail refusing this one thread (not the account, not a sign-in)
		return e.Status >= 400 && e.Status < 500 && e.Status != 401 && e.Status != 403 && e.Status != 404 && e.Status != 429
	}
	// an answer that can't be read
	var se *json.SyntaxError
	var te *json.UnmarshalTypeError
	return errors.As(err, &se) || errors.As(err, &te) || errors.Is(err, io.ErrUnexpectedEOF)
}

// threadError is a download that failed because of the thread itself
// (ownFault); the rest of the mail is fine.
type threadError struct {
	ids []string
	err error // the first one's
}

func (e *threadError) Error() string {
	return fmt.Sprintf("%d thread(s) %s: %v", len(e.ids), strings.Join(e.ids, ", "), e.err)
}
func (e *threadError) Unwrap() error { return e.err }

// overlayQueued lays the changes still waiting to reach Gmail over a
// thread's labels in the local copy (after Gmail's own news about it).
func (a *App) overlayQueued(account, thread string) {
	for _, ch := range a.Store.QueuedLabelChanges(account, thread) {
		add, remove := opLabels(ch.Op, ch.Add, ch.Remove)
		_ = a.applyLocally(account, thread, ch.Messages, ch.Op, len(ch.Threads), add, remove)
	}
}

// ErrBusy: another narada (the background sync) is syncing this account
// right now; what it brings is in the local copy when it's done.
var ErrBusy = errors.New("the background sync is syncing it now")

// applyQueuedChanges lays the label changes still waiting to reach Gmail
// over a thread Gmail just sent, so a sync never undoes on the screen
// what you did a moment ago (it is in the queue, on its way).
func (a *App) applyQueuedChanges(account string, t *store.Thread, msgs []store.Message, started int64) {
	// changes that reached Gmail after this download began (its copy is
	// from before them), then those still on their way
	changes := append(a.Store.DoneSince(account, t.ID, started, t.Version), a.Store.QueuedLabelChanges(account, t.ID)...)
	for _, ch := range changes {
		add, remove := ch.Add, ch.Remove
		switch ch.Op {
		case store.OpTrash:
			add, remove = []string{"TRASH"}, []string{"INBOX"}
		case store.OpUntrash:
			add, remove = []string{"INBOX"}, []string{"TRASH"}
		}
		if len(ch.Messages) > 0 {
			// it names its messages: only those (a reply that came after
			// it keeps its own labels), and the thread's from its messages
			all := make([][]string, len(msgs))
			for i := range msgs {
				if slices.Contains(ch.Messages, msgs[i].ID) {
					msgs[i].Labels = changeLabels(msgs[i].Labels, add, remove)
				}
				all[i] = msgs[i].Labels
			}
			t.Labels = store.ThreadLabelsFrom(all)
			continue
		}
		t.Labels = changeLabels(t.Labels, add, remove)
		for i := range msgs {
			msgs[i].Labels = changeLabels(msgs[i].Labels, add, remove)
		}
	}
}

func changeLabels(labels, add, remove []string) []string {
	set := map[string]bool{}
	for _, l := range labels {
		set[l] = true
	}
	for _, l := range add {
		set[l] = true
	}
	for _, l := range remove {
		delete(set, l)
	}
	out := make([]string, 0, len(set))
	for l := range set {
		out = append(out, l)
	}
	sort.Strings(out)
	return out
}

func has(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func displayName(name, addr string) string {
	if name != "" {
		return name
	}
	return addr
}

func convertThread(acc store.Account, gt google.GmailThread) (store.Thread, []store.Message) {
	t := store.Thread{Account: acc.Name, ID: gt.ID}
	t.Version, _ = strconv.ParseInt(gt.HistoryID, 10, 64)
	labels := map[string]bool{}
	allTrash := true
	var names []string
	seenName := map[string]bool{}
	var msgs []store.Message
	for _, gm := range gt.Messages {
		body, htmlBody, atts := mime.Bodies(gm.Payload)
		fromName, fromAddr := mime.ParseAddress(mime.DecodeHeader(gm.Payload.Header("From")))
		date, _ := strconv.ParseInt(gm.InternalDate, 10, 64)
		m := store.Message{
			Account: acc.Name, ID: gm.ID, ThreadID: gt.ID, FromAddr: fromAddr, FromName: fromName,
			To: mime.DecodeHeader(gm.Payload.Header("To")), Cc: mime.DecodeHeader(gm.Payload.Header("Cc")),
			ReplyTo: gm.Payload.Header("Reply-To"), Subject: mime.DecodeHeader(gm.Payload.Header("Subject")),
			Date: date, Labels: gm.LabelIDs, Body: body, HTML: htmlBody, MessageID: gm.Payload.Header("Message-ID"),
			References: gm.Payload.Header("References"),
		}
		for _, at := range atts {
			m.Attachments = append(m.Attachments, store.Attachment{Name: at.Name, Type: at.Type, Size: at.Size})
		}
		msgs = append(msgs, m)
		trashed := has(gm.LabelIDs, "TRASH") || has(gm.LabelIDs, "SPAM")
		if !trashed {
			allTrash = false
			for _, l := range gm.LabelIDs {
				labels[l] = true
			}
		}
		who := "me"
		if !has(gm.LabelIDs, "SENT") && !strings.EqualFold(fromAddr, acc.Email) {
			who = firstName(displayName(fromName, fromAddr))
		}
		if !seenName[who] {
			seenName[who] = true
			names = append(names, who)
		}
		if date >= t.LastDate {
			t.LastDate = date
			t.LastFrom = displayName(fromName, fromAddr)
			if who == "me" {
				t.LastFrom = "me"
			}
			t.Snippet = mime.Clean(html.UnescapeString(gm.Snippet))
		}
		if t.Subject == "" {
			t.Subject = m.Subject
		}
	}
	if allTrash {
		for _, gm := range gt.Messages {
			for _, l := range gm.LabelIDs {
				labels[l] = true
			}
		}
	}
	for l := range labels {
		t.Labels = append(t.Labels, l)
	}
	sort.Strings(t.Labels)
	t.Participants = strings.Join(names, ", ")
	if t.Subject == "" {
		t.Subject = "(no subject)"
	}
	return t, msgs
}

func firstName(s string) string {
	if i := strings.IndexAny(s, " @"); i > 0 {
		return s[:i]
	}
	return s
}

// SyncChat brings an account's Google Chat spaces up to date.
func (a *App) SyncChat(ctx context.Context, account string) ([]News, error) {
	acc, err := a.Store.Account(account)
	if err != nil {
		return nil, err
	}
	if !acc.Chat {
		return nil, nil
	}
	c, err := a.Client(account)
	if err != nil {
		return nil, err
	}
	unlock, ok := a.lock("chat-" + account)
	if !ok {
		return nil, nil
	}
	defer unlock()
	news, err := a.syncChat(ctx, c, acc)
	if err != nil {
		if !errors.Is(ctx.Err(), context.Canceled) { // stopped by us (narada quitting): not an error
			_ = a.Store.SetChatError(account, a.explain(account, err))
		}
	}
	return news, err
}

func (a *App) syncChat(ctx context.Context, c *google.Client, acc store.Account) ([]News, error) {
	me := acc.ChatUser
	myName := ""
	if me == "" {
		// Chat's user ids are People ids. Without the People API, chat
		// still works; only your own messages and others' names can't be
		// told, so names fall back to "user 1234".
		if res, name, email, err := c.Person(ctx, "me"); err == nil {
			me = "users/" + strings.TrimPrefix(res, "people/")
			myName = name
			_ = a.Store.PutUser(acc.Name, me, name, email)
			_ = a.Store.SetChatSynced(acc.Name, me)
		}
	} else {
		myName, _, _ = a.Store.User(acc.Name, me)
	}
	spaces, err := c.Spaces(ctx)
	if err != nil {
		return nil, err
	}
	// read times marked while Chat couldn't be reached, before Chat's own
	// are read back below
	a.flushChatReads(ctx, c, acc.Name)
	if me == "" {
		// without the People API: you are the one member every DM has
		if id := a.findMe(ctx, c, spaces); id != "" {
			me = id
			_ = a.Store.SetChatSynced(acc.Name, me)
			_ = a.Store.ResetDMTitles(acc.Name) // they were built with you in them
			if n, _, ok := a.Store.User(acc.Name, me); ok {
				myName = n
			}
		}
	}
	firstRun := acc.ChatSynced == 0
	cutoff := time.Now().AddDate(0, 0, -a.Config.InitialDays)
	var (
		news    []News
		newsMu  sync.Mutex
		firstEr error
	)
	// what we had, in one query (not one per space)
	cachedSpaces := map[string]store.Space{}
	if all, err := a.Store.Spaces([]string{acc.Name}, nil); err == nil {
		for _, sp := range all {
			cachedSpaces[sp.Name] = sp
		}
	}
	syncSpace := func(gs google.ChatSpace) error {
		if gs.SingleUserBotDM {
			return nil
		}
		active := google.ParseTime(gs.LastActiveTime)
		cached, known := cachedSpaces[gs.Name]
		sp := store.Space{Account: acc.Name, Name: gs.Name, DisplayName: mime.Clean(gs.DisplayName), Type: gs.SpaceType, LastActive: active.UnixMilli(),
			Threaded: gs.SpaceThreadState == "THREADED_MESSAGES", Members: gs.MembershipCount.People}
		// a DM or group without a title: work one out, but a failed try
		// waits 6 hours (each costs Google calls on every sync otherwise)
		if sp.DisplayName == "" && (!known || cached.DisplayName == "" || strings.Contains(cached.DisplayName, "user ")) &&
			a.Store.TryAgain(acc.Name, "title:"+gs.Name, 6*time.Hour) {
			name := a.dmName(ctx, c, acc.Name, gs.Name, me)
			if name == "" && gs.SpaceType == "DIRECT_MESSAGE" && me != "" {
				// an old DM: its latest messages name the other person
				if msgs, err := c.Messages(ctx, gs.Name, time.Time{}, 10); err == nil {
					for _, m := range msgs {
						if m.Sender.Name != me && m.Sender.DisplayName != "" {
							name = mime.Clean(m.Sender.DisplayName)
							_ = a.Store.PutUser(acc.Name, m.Sender.Name, name, "")
						}
					}
				}
			}
			if name != "" {
				sp.DisplayName = name
				_ = a.Store.RenameSpace(acc.Name, gs.Name, name)
			} else {
				_ = a.Store.Tried(acc.Name, "title:"+gs.Name)
			}
		}
		if err := a.Store.PutSpace(sp); err != nil {
			return err
		}
		if known && cached.SyncedTo >= active.UnixMilli() {
			// nothing new; but read elsewhere (the browser, the phone)?
			if cached.LastRead < cached.LastActive && !a.Store.ChatReadIsPending(acc.Name, gs.Name) {
				if rt, err := c.ReadTime(ctx, gs.Name); err == nil && rt.UnixMilli() > cached.LastRead {
					_ = a.Store.ForceSpaceRead(acc.Name, gs.Name, rt.UnixMilli())
				}
			}
			return nil
		}
		if !known && active.Before(cutoff) {
			return nil // old and never opened: skip until it moves
		}
		var after time.Time
		if known && cached.SyncedTo > 0 {
			after = time.UnixMilli(cached.SyncedTo)
		}
		msgs, err := c.Messages(ctx, gs.Name, after, 50)
		if err != nil {
			return fmt.Errorf("%s: %w", gs.Name, err)
		}
		var out []store.ChatMessage
		var newest int64
		for _, m := range msgs {
			cm := a.chatMessage(ctx, c, acc.Name, gs.Name, m)
			created, name := cm.Created, cm.SenderName
			out = append(out, cm)
			if created > newest {
				newest = created
			}
			mention := myName != "" && strings.Contains(strings.ToLower(m.Text), "@"+strings.ToLower(firstName(myName)))
			if !firstRun && (me == "" || m.Sender.Name != me) && (gs.SpaceType == "DIRECT_MESSAGE" || mention) && a.Store.FirstNotify(acc.Name, "c:"+m.Name) {
				title := name
				if gs.SpaceType != "DIRECT_MESSAGE" {
					title = name + " in " + sp.DisplayName
				}
				newsMu.Lock()
				news = append(news, News{Account: acc.Name, Title: title, Body: m.Text, Key: gs.Name, Chat: true})
				newsMu.Unlock()
			}
		}
		if err := a.Store.PutChatMessages(out); err != nil {
			return err
		}
		if newest == 0 {
			newest = active.UnixMilli()
		}
		_ = a.Store.SetSpaceSynced(acc.Name, gs.Name, newest)
		if a.Store.ChatReadIsPending(acc.Name, gs.Name) {
			// what you did here hasn't reached Chat yet: it stands
		} else if rt, err := c.ReadTime(ctx, gs.Name); err == nil && !rt.IsZero() {
			_ = a.Store.ForceSpaceRead(acc.Name, gs.Name, rt.UnixMilli())
		} else if !known {
			_ = a.Store.ForceSpaceRead(acc.Name, gs.Name, newest)
		}
		return nil
	}
	// a few spaces at a time: each call takes ~0.5 s, one after another
	// made a sync of a busy account take many seconds
	work := make(chan google.ChatSpace)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for gs := range work {
				if err := syncSpace(gs); err != nil {
					newsMu.Lock()
					if firstEr == nil {
						firstEr = err
					}
					newsMu.Unlock()
				}
			}
		}()
	}
	for _, gs := range spaces {
		work <- gs
	}
	close(work)
	wg.Wait()
	if firstEr != nil {
		return news, firstEr
	}
	return news, a.Store.SetChatSynced(acc.Name, me)
}

// chatMessage turns one of Chat's messages into the local copy's form,
// learning the sender's name on the way.
func (a *App) chatMessage(ctx context.Context, c *google.Client, account, space string, m google.ChatMsg) store.ChatMessage {
	name := mime.Clean(m.Sender.DisplayName)
	if name != "" {
		// Chat names its senders: remember them for DM titles too
		if known, _, ok := a.Store.User(account, m.Sender.Name); !ok || known != name {
			_ = a.Store.PutUser(account, m.Sender.Name, name, "")
		}
	} else {
		name = a.userName(ctx, c, account, m.Sender.Name)
	}
	cm := store.ChatMessage{Account: account, Name: m.Name, Space: space, Thread: m.Thread.Name, Sender: m.Sender.Name,
		SenderName: name, Text: mime.Clean(m.Display()), Formatted: chatFormatted(a, account, m), Created: google.ParseTime(m.CreateTime).UnixMilli()}
	if q := m.QuotedMessageMetadata; q != nil {
		cm.Quoted = q.Name
	}
	cm.Reactions = reactionSummary(m)
	cm.Edited = m.LastUpdateTime != "" && m.LastUpdateTime != m.CreateTime
	for _, at := range m.Attachment {
		f := store.ChatFile{Name: mime.Clean(at.ContentName), Type: at.ContentType}
		if at.AttachmentDataRef != nil {
			f.Ref = at.AttachmentDataRef.ResourceName
		}
		if at.DriveDataRef != nil {
			f.Drive = at.DriveDataRef.DriveFileID
		}
		cm.Files = append(cm.Files, f)
	}
	return cm
}

// chatFormatted is a message's Markdown, its mention tags turned into names:
// as the plain text spells them, else as we know them.
func chatFormatted(a *App, account string, m google.ChatMsg) string {
	if m.FormattedText == "" {
		return ""
	}
	u := utf16.Encode([]rune(m.Text))
	named := map[string]string{}
	for _, an := range m.Annotations {
		if an.UserMention != nil && an.StartIndex >= 0 && an.Length > 0 && an.StartIndex+an.Length <= len(u) {
			named[an.UserMention.User.Name] = string(utf16.Decode(u[an.StartIndex : an.StartIndex+an.Length]))
		}
	}
	return mime.Clean(chatfmt.Mentions(m.FormattedText, func(user string) string {
		if n := named[user]; n != "" {
			return n
		}
		if n, _, ok := a.Store.User(account, user); ok && n != "" {
			return "@" + n
		}
		return ""
	}))
}

// reactionSummary is "👍 2 · 😂 1".
func reactionSummary(m google.ChatMsg) string {
	var parts []string
	for _, r := range m.EmojiReactionSummaries {
		if r.Emoji.Unicode != "" && r.ReactionCount > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", r.Emoji.Unicode, r.ReactionCount))
		}
	}
	return strings.Join(parts, " · ")
}

// findMe intersects the members of a few DMs: the one user in all of them
// is the account's own chat user.
func (a *App) findMe(ctx context.Context, c *google.Client, spaces []google.ChatSpace) string {
	var common map[string]bool
	n := 0
	for _, sp := range spaces {
		if sp.SpaceType != "DIRECT_MESSAGE" || sp.SingleUserBotDM {
			continue
		}
		members, err := c.Members(ctx, sp.Name)
		if err != nil || len(members) != 2 {
			continue
		}
		set := map[string]bool{members[0]: true, members[1]: true}
		if common == nil {
			common = set
		} else {
			for k := range common {
				if !set[k] {
					delete(common, k)
				}
			}
		}
		if n++; n >= 4 || len(common) <= 1 && n >= 2 {
			break
		}
	}
	if len(common) == 1 && n >= 2 {
		for k := range common {
			return k
		}
	}
	return ""
}

func (a *App) userName(ctx context.Context, c *google.Client, account, user string) string {
	if user == "" {
		return ""
	}
	if name, _, ok := a.Store.User(account, user); ok && name != "" {
		return name
	}
	fallback := "user " + tail(strings.TrimPrefix(user, "users/"), 4)
	// a failed lookup is retried every 6 hours, and never stored as a name
	if !a.Store.TryAgain(account, "person:"+user, 6*time.Hour) {
		return fallback
	}
	_, name, email, err := c.Person(ctx, user)
	if err != nil || name == "" && email == "" {
		_ = a.Store.Tried(account, "person:"+user)
		return fallback
	}
	if name == "" {
		name = email
	}
	name = mime.Clean(name)
	_ = a.Store.PutUser(account, user, name, mime.Clean(email))
	return name
}

func tail(s string, n int) string {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}

func (a *App) dmName(ctx context.Context, c *google.Client, account, space, me string) string {
	members, err := c.Members(ctx, space)
	if err != nil {
		return ""
	}
	var names []string
	unknown := 0
	for _, m := range members {
		if m == me {
			continue
		}
		n := a.userName(ctx, c, account, m)
		if strings.HasPrefix(n, "user ") {
			unknown++
			continue
		}
		names = append(names, n)
	}
	if len(names) == 0 {
		return "" // keep trying; a placeholder title helps nobody
	}
	if len(members) > 2 {
		// a group: first names, at most three
		for i, n := range names {
			names[i] = firstName(n)
		}
	}
	extra := unknown
	if len(names) > 3 {
		extra += len(names) - 3
		names = names[:3]
	}
	title := strings.Join(names, ", ")
	if extra > 0 {
		title += fmt.Sprintf(" +%d", extra)
	}
	return title
}

// SyncAll syncs every account's mail and chat; errors are per account.
func (a *App) SyncAll(ctx context.Context) ([]News, map[string]error) {
	errs := map[string]error{}
	var news []News
	names := a.AccountNames()
	for i, name := range names {
		// each account gets its share of the time left, so the first one
		// catching up never leaves the others none
		actx, cancel := ctx, context.CancelFunc(func() {})
		if dl, ok := ctx.Deadline(); ok {
			actx, cancel = context.WithTimeout(ctx, time.Until(dl)/time.Duration(len(names)-i))
		}
		n, err := a.SyncMail(actx, name)
		cancel()
		news = append(news, n...)
		if err != nil && !errors.Is(err, ErrBusy) { // busy: the other narada brings it
			errs[name] = err
		}
		n, err = a.SyncChat(ctx, name)
		news = append(news, n...)
		if err != nil && errs[name] == nil {
			errs[name] = err
		}
	}
	return news, errs
}
