package app

import (
	"context"
	"encoding/json"
	"errors"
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

// zzPhone changes a thread at Gmail the way another device would.
func zzPhone(g *fake.Server, thread string, add, remove []string) {
	b, _ := json.Marshal(map[string][]string{"addLabelIds": add, "removeLabelIds": remove})
	r := httptest.NewRequest("POST", "/gmail/v1/users/me/threads/"+thread+"/modify", strings.NewReader(string(b)))
	g.ServeHTTP(httptest.NewRecorder(), r)
}

func zzThreadOf(g *fake.Server, msg string) string {
	for _, m := range g.Messages {
		if m.ID == msg {
			return m.ThreadID
		}
	}
	return ""
}

// ---------------------------------------------- heartbeat vs saves

// A heartbeat every millisecond while a long change saves after every
// call: the owner must never lose its own claim.
func TestZZ2HeartbeatVsSave(t *testing.T) {
	quickLimits(t)
	old, oldB := heartbeatEvery, batchIDs
	heartbeatEvery, batchIDs = time.Millisecond, 2
	t.Cleanup(func() { heartbeatEvery, batchIDs = old, oldB })
	g := fake.New()
	g.Seed()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/batchModify") {
			time.Sleep(15 * time.Millisecond)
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
	_ = a.Store.AddAccount(store.Account{Name: "work", Chat: true})
	ctx := context.Background()
	ids := addMails(g, 40, time.Now().Add(-time.Hour))
	a.SyncAll(ctx)
	b, _ := Open() // a second process recovering all the while
	t.Cleanup(func() { b.Close() })
	stopRec := make(chan struct{})
	go func() {
		for {
			select {
			case <-stopRec:
				return
			default:
				_ = b.Store.RecoverMailActions()
				b.flushMailActions(ctx)
			}
		}
	}()
	err = a.ModifyMany(ctx, "work", ids, nil, []string{"UNREAD"})
	if err != nil && !IsQueued(err) {
		t.Fatalf("%v (%s)", err, zzStates(a))
	}
	for i := 0; i < 200; i++ { // b may have claimed it first
		if q, _ := a.Store.MailActionCounts(""); q == 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	close(stopRec)
	acts, _ := a.Store.MailActions()
	if len(acts) != 1 || acts[0].State != store.ActionDone || acts[0].DoneCount != 40 {
		t.Fatalf("%s", zzStates(a))
	}
	n := countRequests(g, func(r string) bool { return strings.HasSuffix(r, "/batchModify") })
	singles := countRequests(g, func(r string) bool { return strings.HasSuffix(r, "/modify") })
	if n != 19 || singles != 2 {
		t.Errorf("%d batch calls + %d single for 40 threads in pairs (want 19 + 2): some went twice (lost claim?)", n, singles)
	}
}

// --------------------------------------- a truly dead process's claim

// A process died while sending (its claim is just under five minutes
// old) and nothing else is queued: the deliverer must wake when it goes
// stale and finish it, without spinning meanwhile.
func TestZZ2DeadOwnerTakenOverByNextStale(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.SyncAll(ctx)
	id, _ := a.Store.AddMailAction(store.MailAction{Account: "work", Op: store.OpModify, Threads: []string{"t-ci"}, Remove: []string{"INBOX"}})
	if _, ok, _ := a.Store.ClaimMailAction(id); !ok {
		t.Fatal("claim")
	}
	db := zzDB(t, a)
	_, _ = db.Exec(`UPDATE mail_actions SET next_at=? WHERE id=?`, time.Now().Add(-store.StaleAfter+2*time.Second).UnixMilli(), id)
	before := a.DeliverRuns()
	go a.RunDeliverer(ctx, nil)
	time.Sleep(1500 * time.Millisecond)
	if !slices.Contains(gmailLabels(g, "t-ci"), "INBOX") {
		t.Fatal("taken over before it went stale")
	}
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) && slices.Contains(gmailLabels(g, "t-ci"), "INBOX") {
		time.Sleep(50 * time.Millisecond)
	}
	if slices.Contains(gmailLabels(g, "t-ci"), "INBOX") {
		t.Fatalf("a dead process's change was never taken over: %s", zzStates(a))
	}
	if runs := a.DeliverRuns() - before; runs > 8 {
		t.Errorf("the deliverer ran %d times waiting for a stale claim", runs)
	}
	// and afterwards it rests
	r0 := a.DeliverRuns()
	time.Sleep(time.Second)
	if r := a.DeliverRuns() - r0; r > 2 {
		t.Errorf("after the takeover: %d runs in a second", r)
	}
}

// ----------------------------- the peek at Gmail's change feed mid-run

// Another device stars one of the threads and archives another after the
// last sync; a 3-thread "read" runs and peeks. Here must end as Gmail.
func TestZZ2PeekAppliesOtherDevicesChanges(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	ids := addMails(g, 4, time.Now().Add(-time.Hour))
	a.SyncAll(ctx)
	zzPhone(g, ids[0], []string{"STARRED"}, nil)
	zzPhone(g, ids[3], nil, []string{"INBOX"}) // not in the change
	if err := a.MailVerb(ctx, "work", "read", ids[:3]); err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		gm, l := gmailLabels(g, id), zzLocal(t, a, "work", id)
		for _, lab := range []string{"INBOX", "UNREAD", "STARRED"} {
			if slices.Contains(gm, lab) != slices.Contains(l, lab) {
				t.Errorf("%s %s: Gmail %v here %v", id, lab, gm, l)
			}
		}
	}
}

// A queued archive was laid over a sync (messages stored archived); the
// user cancels it while Gmail can't be read; another device then marks
// the thread read. The next peek (any 3-thread change) recomputes the
// thread from its messages: the thread drops out of the inbox here,
// though Gmail has it in the inbox and nothing asks for an archive.
func TestZZ2PeekAfterCancelLosesInbox(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	ids := addMails(g, 4, time.Now().Add(-time.Hour))
	a.SyncAll(ctx)
	x := ids[3]
	var modDown, getDown atomic.Bool
	g.SetFault(func(m, p string) (int, string) {
		if modDown.Load() && strings.HasSuffix(p, "/modify") {
			return 503, "backend error"
		}
		if getDown.Load() && m == "GET" && strings.Contains(p, "/threads/") {
			return 503, "backend error"
		}
		return 0, ""
	})
	modDown.Store(true)
	if err := a.Archive(ctx, "work", x); !IsQueued(err) {
		t.Fatal(err)
	}
	zzPhone(g, x, []string{"STARRED"}, nil) // makes the sync download x (archive laid over it)
	_, _ = a.SyncMail(ctx, "work")
	getDown.Store(true)
	acts, _ := a.Store.MailActions()
	if err := a.CancelMailChange(acts[0].ID); err != nil {
		t.Fatal(err)
	}
	a.bg.Wait()
	if !slices.Contains(zzLocal(t, a, "work", x), "INBOX") {
		t.Fatalf("cancel didn't put it back: %v", zzLocal(t, a, "work", x))
	}
	modDown.Store(false)
	zzPhone(g, x, nil, []string{"UNREAD"})
	if err := a.MailVerb(ctx, "work", "star", ids[:3]); err != nil {
		t.Fatal(err)
	}
	if l := zzLocal(t, a, "work", x); !slices.Contains(l, "INBOX") {
		t.Errorf("after a peek: %s here %v, Gmail %v (no change asks for an archive)", x, l, gmailLabels(g, x))
	}
}

// --------------------------------------- restoreLabels without Before

// A thread still downloading (no local copy) is archived by id; it
// downloads while the archive waits; Gmail then refuses it. With no
// labels from before, the put-back guesses "it was in the inbox": here
// it shows in the inbox, at Gmail it never was.
func TestZZ2PutBackWithoutBefore(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	mid := g.AddMail(fake.Message{From: "x <x@example.com>", Subject: "filtered", Body: "b", Labels: []string{"Label_1", "UNREAD"}, Date: time.Now()})
	p := zzThreadOf(g, mid)
	_ = a.Store.AddPending("work", []string{p}, false)
	var phase atomic.Int32
	g.SetFault(func(m, path string) (int, string) {
		if strings.Contains(path, "/threads/"+p+"/modify") {
			if phase.Load() == 0 {
				return 503, "backend error"
			}
			return 400, "Invalid label"
		}
		if phase.Load() == 1 && m == "GET" && strings.Contains(path, "/threads/") {
			return 503, "backend error"
		}
		return 0, ""
	})
	if err := a.MailVerbIDs(ctx, "archive", []string{p}); !IsQueued(err) {
		t.Fatalf("archive of a downloading thread: %v", err)
	}
	_, _ = a.SyncMail(ctx, "work") // p arrives
	if !a.Store.HasThread("work", p) {
		t.Fatal("never downloaded")
	}
	phase.Store(1)
	zzAllDue(a)
	a.flushMailActions(ctx)
	a.bg.Wait()
	if l := zzLocal(t, a, "work", p); slices.Contains(l, "INBOX") {
		t.Errorf("put back into the inbox it never was in: here %v, Gmail %v", l, gmailLabels(g, p))
	}
}

// Verbs by id on threads still downloading, with a batch of local ones.
func TestZZ2MailVerbIDsPending(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	ids := addMails(g, 4, time.Now().Add(-2*time.Hour))
	a.SyncAll(ctx)
	var pend []string
	for i := 0; i < 2; i++ {
		mid := g.AddMail(fake.Message{From: "x <x@example.com>", Subject: "new", Body: "b", Labels: []string{"INBOX", "UNREAD"}, Date: time.Now()})
		pend = append(pend, zzThreadOf(g, mid))
	}
	_ = a.Store.AddPending("work", pend, true)
	all := append(append([]string{}, ids...), pend...)
	if err := a.MailVerbIDs(ctx, "read", all); err != nil {
		t.Fatalf("%v (%s)", err, zzStates(a))
	}
	for _, id := range all {
		if slices.Contains(gmailLabels(g, id), "UNREAD") {
			t.Errorf("%s still unread at Gmail", id)
		}
	}
	_, _ = a.SyncMail(ctx, "work")
	for _, id := range pend {
		if l := zzLocal(t, a, "work", id); slices.Contains(l, "UNREAD") {
			t.Errorf("pending %s here after sync: %v", id, l)
		}
	}
	// an id neither here nor downloading still fails, with nothing changed
	if err := a.MailVerbIDs(ctx, "archive", []string{ids[0], "nope"}); err == nil {
		t.Error("unknown id said ok")
	}
	if !slices.Contains(zzLocal(t, a, "work", ids[0]), "INBOX") {
		t.Error("unknown id, but the known one was archived")
	}
}

// ---------------------------------- chains of 3+ with a refusal inside

func TestZZ2ChainWithRefusalInside(t *testing.T) {
	type step struct {
		verb   string
		add    []string
		remove []string
		bad    bool // Gmail refuses this one for good
	}
	cases := map[string][]step{
		"star,label(bad),archive":       {{verb: "m", add: []string{"STARRED"}}, {verb: "m", add: []string{"Label_9"}, bad: true}, {verb: "m", remove: []string{"INBOX"}}},
		"archive,label(bad),unarchive":  {{verb: "m", remove: []string{"INBOX"}}, {verb: "m", add: []string{"Label_9"}, bad: true}, {verb: "m", add: []string{"INBOX"}}},
		"label(bad),unlabel,label(bad)": {{verb: "m", add: []string{"Label_9"}, bad: true}, {verb: "m", remove: []string{"Label_9"}}, {verb: "m", add: []string{"Label_9"}, bad: true}},
		"trash,label(bad),untrash,read": {{verb: "trash"}, {verb: "m", add: []string{"Label_9"}, bad: true}, {verb: "untrash"}, {verb: "m", remove: []string{"UNREAD"}}},
	}
	for name, steps := range cases {
		t.Run(name, func(t *testing.T) {
			quickLimits(t)
			a, g := setup(t)
			ctx := context.Background()
			ids := addMails(g, 1, time.Now().Add(-time.Hour))
			a.SyncAll(ctx)
			th := ids[0]
			var down atomic.Bool
			down.Store(true)
			g.SetFault(func(m, p string) (int, string) {
				if m == "POST" && strings.Contains(p, "/threads/") {
					if down.Load() {
						return 503, "backend error"
					}
					return 0, ""
				}
				return 0, ""
			})
			// expected: every good step applied in order, bad ones skipped
			want := map[string]bool{"INBOX": true, "UNREAD": true}
			for _, s := range steps {
				var err error
				switch s.verb {
				case "trash":
					err = a.Trash(ctx, "work", th)
				case "untrash":
					err = a.Untrash(ctx, "work", th)
				default:
					err = a.Modify(ctx, "work", th, s.add, s.remove)
				}
				if err == nil {
					t.Fatalf("nil while Gmail is down")
				}
				add, rem := s.add, s.remove
				if s.verb == "trash" {
					add, rem = []string{"TRASH"}, []string{"INBOX"}
				}
				if s.verb == "untrash" {
					add, rem = []string{"INBOX"}, []string{"TRASH"}
				}
				if !s.bad {
					for _, l := range add {
						want[l] = true
					}
					for _, l := range rem {
						delete(want, l)
					}
				}
			}
			down.Store(false)
			// Gmail refuses Label_9 additions for good
			g.SetFault(func(m, p string) (int, string) {
				return 0, ""
			})
			// emulate a refusal of adding Label_9 only: wrap via fault on body is not possible; use path + op state
			acts, _ := a.Store.MailActions()
			badIDs := map[int64]bool{}
			for _, x := range acts {
				if slices.Contains(x.Add, "Label_9") {
					badIDs[x.ID] = true
				}
			}
			var cur atomic.Int64
			g.SetFault(func(m, p string) (int, string) {
				if m == "POST" && strings.HasSuffix(p, "/modify") && badIDs[cur.Load()] {
					return 400, "Invalid label: Label_9"
				}
				return 0, ""
			})
			for round := 0; round < 10; round++ {
				zzAllDue(a)
				due, _ := a.Store.DueMailActions()
				if len(due) == 0 {
					break
				}
				for _, x := range due {
					cur.Store(x.ID)
					_, _ = a.runMailAction(ctx, x.ID)
				}
			}
			a.bg.Wait()
			gm := gmailLabels(g, th)
			l := zzLocal(t, a, "work", th)
			for _, lab := range []string{"INBOX", "UNREAD", "STARRED", "Label_9", "TRASH"} {
				if slices.Contains(gm, lab) != want[lab] {
					t.Errorf("Gmail %s: %v want %v (Gmail %v) %s", lab, slices.Contains(gm, lab), want[lab], gm, zzStates(a))
				}
				if slices.Contains(l, lab) != want[lab] {
					t.Errorf("here %s: %v want %v (here %v)", lab, slices.Contains(l, lab), want[lab], l)
				}
			}
			if q, _ := a.Store.MailActionCounts("work"); q != 0 {
				t.Errorf("left queued: %s", zzStates(a))
			}
		})
	}
}

// RefusedError / QueuedError still add up across accounts after the fixes.
func TestZZ2ResultKinds(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	a.SyncAll(ctx)
	g.SetFault(func(m, p string) (int, string) {
		if strings.HasSuffix(p, "/modify") {
			return 400, "Invalid label"
		}
		return 0, ""
	})
	err := a.Modify(ctx, "work", "t-ci", []string{"Label_9"}, nil)
	var r *RefusedError
	if !errors.As(err, &r) || IsQueued(err) {
		t.Errorf("refused: %#v", err)
	}
}

// The refetch after a refusal reads Gmail before a later change to the
// same thread goes, and lands after it went: the later change is no
// longer queued, so nothing lays it over the stale copy. Here shows the
// thread without the star Gmail has.
func TestZZ2StaleRefetchAfterRefusal(t *testing.T) {
	quickLimits(t)
	g := fake.New()
	g.Seed()
	var hold atomic.Bool
	got := make(chan struct{}, 4)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hold.Load() && r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/threads/t-ci") {
			rec := httptest.NewRecorder()
			g.ServeHTTP(rec, r) // Gmail answers now…
			got <- struct{}{}
			<-release // …and the answer arrives later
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
	_ = a.Store.AddAccount(store.Account{Name: "work", Chat: true})
	ctx := context.Background()
	a.SyncAll(ctx)
	var phase atomic.Int32
	g.SetFault(func(m, p string) (int, string) {
		if strings.HasSuffix(p, "/t-ci/modify") {
			switch phase.Load() {
			case 0:
				return 503, "backend error"
			case 1:
				return 400, "Invalid label: Label_9"
			}
		}
		return 0, ""
	})
	_ = a.Modify(ctx, "work", "t-ci", []string{"Label_9"}, nil) // queued
	_ = a.Star(ctx, "work", "t-ci", false)                      // queued behind (t-ci is starred? use Label_1)
	_ = a.Modify(ctx, "work", "t-ci", []string{"Label_1"}, nil)
	acts, _ := a.Store.DueMailActions()
	zzAllDue(a)
	acts, _ = a.Store.MailActions()
	var first, later []int64
	for _, x := range acts {
		if slices.Contains(x.Add, "Label_9") {
			first = append(first, x.ID)
		} else {
			later = append(later, x.ID)
		}
	}
	hold.Store(true)
	phase.Store(1)
	_, _ = a.runMailAction(ctx, first[0]) // refused: put back (a refetch, if any, starts)
	select {                              // narada now leaves a thread with changes in flight to the sync
	case <-got:
	case <-time.After(time.Second):
	}
	phase.Store(2)
	slices.Sort(later)
	for _, id := range later {
		_, _ = a.runMailAction(ctx, id) // the later changes go
	}
	close(release)
	a.bg.Wait()
	gm, l := gmailLabels(g, "t-ci"), zzLocal(t, a, "work", "t-ci")
	for _, lab := range []string{"Label_1", "STARRED", "Label_9"} {
		if slices.Contains(gm, lab) != slices.Contains(l, lab) {
			t.Errorf("%s: Gmail %v, here %v (%s)", lab, gm, l, zzStates(a))
		}
	}
	hold.Store(false)
	_, _ = a.SyncMail(ctx, "work")
	t.Logf("after the next sync: here %v, Gmail %v", zzLocal(t, a, "work", "t-ci"), gmailLabels(g, "t-ci"))
}
