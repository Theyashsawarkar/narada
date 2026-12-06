package app

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
)

// A whole-thread unstar waits (503); the phone stars the second message;
// a sync applies it; then Gmail refuses the unstar. The put-back sets
// every message's STARRED to how it was before the unstar, wiping the
// phone's star here (Gmail has it).
func TestZZ13PutBackWipesOtherDevice(t *testing.T) {
	for _, c := range []struct {
		name   string
		do     func(a *App, ctx context.Context, th string) error
		phone  func(ids []string) (string, []string, []string)
		labels []string
	}{
		{"unstar-vs-phone-star", func(a *App, ctx context.Context, th string) error { return a.Star(ctx, "work", th, false) },
			func(ids []string) (string, []string, []string) { return ids[1], []string{"STARRED"}, nil }, []string{"STARRED"}},
		{"archive-vs-phone-inbox-other-label", func(a *App, ctx context.Context, th string) error {
			return a.Modify(ctx, "work", th, []string{"Label_1"}, []string{"INBOX"})
		}, func(ids []string) (string, []string, []string) { return ids[2], []string{"Label_1"}, nil }, []string{"Label_1", "INBOX"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			quickLimits(t)
			a, g := setup(t)
			ctx := context.Background()
			th, ids := zz11Thread(g)
			a.SyncAll(ctx)
			var phase atomic.Int32
			g.SetFault(func(m, p string) (int, string) {
				if strings.HasSuffix(p, "/"+th+"/modify") || strings.HasSuffix(p, "/batchModify") && phase.Load() != 1 {
					switch phase.Load() {
					case 0:
						return 503, "backend error"
					case 2:
						return 400, "Invalid argument"
					}
				}
				if phase.Load() == 2 && m == "GET" && strings.Contains(p, "/threads/") {
					return 503, "backend error"
				}
				return 0, ""
			})
			_ = c.do(a, ctx, th) // queued
			phase.Store(1)
			id, add, rem := c.phone(ids)
			zz12PhoneMsg(g, id, add, rem)
			_, _ = a.SyncMail(ctx, "work")
			phase.Store(2)
			zzAllDue(a)
			a.flushMailActions(ctx)
			a.bg.Wait()
			// While it waited, the sync laid the waiting change over the
			// other device's (what you did wins locally until Gmail says
			// otherwise), so the put-back can't know what that device did:
			// the refetch every put-back starts says it, or, when Gmail
			// can't be read then (as here), the next sync. That is the
			// guarantee checked here.
			g.SetFault(nil)
			_, _ = a.SyncMail(ctx, "work")
			zz11Compare(t, a, g, th, ids, c.labels, "after the next sync")
		})
	}
}
