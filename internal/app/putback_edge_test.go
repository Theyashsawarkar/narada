package app

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Theyashsawarkar/narada/internal/fake"
)

// a thread of 3 messages: two read, the newest unread, one starred
func zz11Thread(g *fake.Server) (th string, ids []string) {
	t0 := time.Now().Add(-3 * time.Hour)
	first := g.AddMail(fake.Message{From: "a <a@example.com>", Subject: "mix", Body: "1", Labels: []string{"INBOX", "STARRED"}, Date: t0})
	th = zzThreadOf(g, first)
	ids = append(ids, first,
		g.AddMail(fake.Message{ThreadID: th, From: "a <a@example.com>", Subject: "Re: mix", Body: "2", Labels: []string{"INBOX"}, Date: t0.Add(time.Minute)}),
		g.AddMail(fake.Message{ThreadID: th, From: "a <a@example.com>", Subject: "Re: mix", Body: "3", Labels: []string{"INBOX", "UNREAD"}, Date: t0.Add(2 * time.Minute)}))
	return th, ids
}

func zz11Gmail(g *fake.Server, id string) []string {
	for _, m := range g.Messages {
		if m.ID == id {
			return append([]string(nil), m.Labels...)
		}
	}
	return nil
}

func zz11Compare(t *testing.T, a *App, g *fake.Server, th string, ids []string, labs []string, when string) {
	t.Helper()
	here := map[string][]string{}
	for _, m := range zz9Msgs(t, a, th) {
		here[m.ID] = m.Labels
	}
	for _, id := range ids {
		for _, l := range labs {
			if slices.Contains(zz11Gmail(g, id), l) != slices.Contains(here[id], l) {
				t.Errorf("%s: message %s %s: Gmail %v here %v", when, id, l, zz11Gmail(g, id), here[id])
			}
		}
	}
	gm, lo := gmailLabels(g, th), zzLocal(t, a, "work", th)
	for _, l := range labs {
		if slices.Contains(gm, l) != slices.Contains(lo, l) {
			t.Errorf("%s: thread %s: Gmail %v here %v (%s)", when, l, gm, lo, zzStates(a))
		}
	}
}

// Refused read-shown of the newest message, reads of Gmail down: the
// put-back gives UNREAD to every message (also the two that were read).
func TestZZ11RefusedShownReadPutBack(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	th, ids := zz11Thread(g)
	a.SyncAll(ctx)
	var getDown atomic.Bool
	getDown.Store(true)
	g.SetFault(func(m, p string) (int, string) {
		if strings.HasSuffix(p, "/batchModify") {
			return 400, "Invalid argument"
		}
		if getDown.Load() && m == "GET" && strings.Contains(p, "/threads/") {
			return 503, "backend error"
		}
		return 0, ""
	})
	_ = a.MarkShownRead(ctx, "work", th, zz9Msgs(t, a, th))
	a.bg.Wait()
	zz11Compare(t, a, g, th, ids, []string{"UNREAD", "STARRED", "INBOX"}, "after put-back")
	getDown.Store(false)
	_, _ = a.SyncMail(ctx, "work")
	zz11Compare(t, a, g, th, ids, []string{"UNREAD", "STARRED", "INBOX"}, "after the next sync")
}

// Refused unstar of the thread: the put-back gives STARRED to every
// message, Gmail had it on one.
func TestZZ11RefusedUnstarPutBack(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	th, ids := zz11Thread(g)
	a.SyncAll(ctx)
	g.SetFault(func(m, p string) (int, string) {
		if strings.HasSuffix(p, "/"+th+"/modify") {
			return 400, "Invalid argument"
		}
		if m == "GET" && strings.Contains(p, "/threads/") {
			return 503, "backend error"
		}
		return 0, ""
	})
	_ = a.Star(ctx, "work", th, false)
	a.bg.Wait()
	zz11Compare(t, a, g, th, ids, []string{"STARRED", "UNREAD"}, "after put-back")
	g.SetFault(nil)
	_, _ = a.SyncMail(ctx, "work")
	zz11Compare(t, a, g, th, ids, []string{"STARRED", "UNREAD"}, "after the next sync")
}

// Mixed changes, then label events from another device; here must equal
// Gmail per message and per thread after the sync.
func TestZZ11HistoryAfterMixed(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	th, ids := zz11Thread(g)
	a.SyncAll(ctx)
	_ = a.Archive(ctx, "work", th)
	_ = a.MarkShownRead(ctx, "work", th, zz9Msgs(t, a, th))
	_ = a.Trash(ctx, "work", th)
	_ = a.Untrash(ctx, "work", th)
	zzPhone(g, th, []string{"Label_1"}, nil)
	_ = a.Modify(ctx, "work", th, nil, []string{"STARRED"})
	_, _ = a.SyncMail(ctx, "work")
	zz11Compare(t, a, g, th, ids, []string{"INBOX", "UNREAD", "STARRED", "TRASH", "Label_1"}, "after sync")
}

// Untrash: the bin call goes, the inbox call fails for a while, then
// goes; or is refused for good (put back, then Gmail's truth).
func TestZZ11UntrashHalfway(t *testing.T) {
	for _, final := range []int{503, 400} {
		t.Run(map[int]string{503: "retry", 400: "refused"}[final], func(t *testing.T) {
			quickLimits(t)
			a, g := setup(t)
			ctx := context.Background()
			th, ids := zz11Thread(g)
			a.SyncAll(ctx)
			_ = a.Trash(ctx, "work", th)
			var fail atomic.Bool
			fail.Store(true)
			g.SetFault(func(m, p string) (int, string) {
				if fail.Load() && strings.HasSuffix(p, "/"+th+"/modify") {
					return final, "no"
				}
				return 0, ""
			})
			err := a.Untrash(ctx, "work", th)
			t.Logf("untrash: %v", err)
			if final == 503 {
				fail.Store(false)
				zzDrain(a, 5)
			}
			a.bg.Wait()
			fail.Store(false)
			_, _ = a.SyncMail(ctx, "work")
			zz11Compare(t, a, g, th, ids, []string{"INBOX", "TRASH"}, "end")
		})
	}
}
