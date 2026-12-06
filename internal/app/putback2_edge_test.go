package app

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Theyashsawarkar/narada/internal/fake"
)

func zz12PhoneMsg(g *fake.Server, msg string, add, remove []string) {
	b, _ := json.Marshal(map[string]any{"ids": []string{msg}, "addLabelIds": add, "removeLabelIds": remove})
	r := httptest.NewRequest("POST", "/gmail/v1/users/me/messages/batchModify", strings.NewReader(string(b)))
	g.ServeHTTP(httptest.NewRecorder(), r)
}

// A read of two shown messages waits (503), another device reads the
// third (not shown), a sync applies that; then Gmail refuses the read.
// The put-back must not touch the message the change never named.
func TestZZ12PutBackSparesUnnamedMessage(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	th, ids := zz11Thread(g)
	a.SyncAll(ctx)
	var phase atomic.Int32
	g.SetFault(func(m, p string) (int, string) {
		if strings.HasSuffix(p, "/batchModify") {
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
	msgs := zz9Msgs(t, a, th)
	var shown = msgs[:0:0]
	for _, m := range msgs {
		if m.ID != ids[2] {
			shown = append(shown, m)
		}
	}
	// make the first two unread so the read changes them
	phase.Store(1)
	zz12PhoneMsg(g, ids[0], []string{"UNREAD"}, nil)
	zz12PhoneMsg(g, ids[1], []string{"UNREAD"}, nil)
	_, _ = a.SyncMail(ctx, "work")
	phase.Store(0)
	shown = shown[:0]
	for _, m := range zz9Msgs(t, a, th) {
		if m.ID != ids[2] {
			shown = append(shown, m)
		}
	}
	_ = a.MarkShownRead(ctx, "work", th, shown) // queued (503)
	phase.Store(1)
	zz12PhoneMsg(g, ids[2], nil, []string{"UNREAD"}) // the phone reads the unshown one
	_, _ = a.SyncMail(ctx, "work")
	phase.Store(2)
	zzAllDue(a)
	a.flushMailActions(ctx)
	a.bg.Wait()
	zz11Compare(t, a, g, th, ids, []string{"UNREAD", "STARRED"}, "after put-back")
	g.SetFault(nil)
	_, _ = a.SyncMail(ctx, "work")
	zz11Compare(t, a, g, th, ids, []string{"UNREAD", "STARRED"}, "after the next sync")
}

// Cancel an earlier queued change while a later one waits: messages go
// back for the earlier one, and the later one is laid over them.
func TestZZ12CancelEarlierKeepsLater(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	th, ids := zz11Thread(g)
	a.SyncAll(ctx)
	var down atomic.Bool
	down.Store(true)
	zzDown(g, &down)
	_ = a.Star(ctx, "work", th, false)                      // A1 unstar (tried, queued)
	_ = a.MarkShownRead(ctx, "work", th, zz9Msgs(t, a, th)) // A2 read, behind
	_ = a.Modify(ctx, "work", th, []string{"Label_1"}, nil) // A3 label, behind
	acts, _ := a.Store.MailActions()
	var first int64
	for _, x := range acts {
		if first == 0 || x.ID < first {
			first = x.ID
		}
	}
	if err := a.CancelMailChange(first); err != nil {
		t.Fatal(err)
	}
	down.Store(false)
	zzDrain(a, 6)
	a.bg.Wait()
	zz11Compare(t, a, g, th, ids, []string{"UNREAD", "STARRED", "Label_1"}, "end")
}

// A refused change over several threads at once (by id): each thread's
// messages go back as they were.
func TestZZ12RefusedManyThreads(t *testing.T) {
	quickLimits(t)
	a, g := setup(t)
	ctx := context.Background()
	th1, ids1 := zz11Thread(g)
	th2, ids2 := zz11Thread(g)
	th3, ids3 := zz11Thread(g)
	a.SyncAll(ctx)
	g.SetFault(func(m, p string) (int, string) {
		if strings.HasSuffix(p, "/batchModify") || strings.HasSuffix(p, "/modify") {
			return 403, "Insufficient Permission"
		}
		if m == "GET" && strings.Contains(p, "/threads/") {
			return 503, "backend error"
		}
		return 0, ""
	})
	_ = a.MailVerbIDs(ctx, "unstar", []string{th1, th2, th3})
	a.bg.Wait()
	for _, x := range []struct {
		th  string
		ids []string
	}{{th1, ids1}, {th2, ids2}, {th3, ids3}} {
		zz11Compare(t, a, g, x.th, x.ids, []string{"UNREAD", "STARRED"}, "after put-back")
	}
}
