package app

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/Theyashsawarkar/narada/internal/store"
)

// R4-1. The heartbeat goroutine isn't waited for: a TouchClaim already
// under way when the send ends lands after RetryClaim put the row back
// in the queue, and (its claim token still on the row) takes it back to
// "sending". Nobody is sending it: it sits there until it goes stale
// (5 min), then RecoverSending counts a try and adds 2 min.
func TestEdge4HeartbeatResurrectsRetriedRow(t *testing.T) {
	a, e := edgeSetup(t)
	ctx := context.Background()
	old := sendHeartbeat
	sendHeartbeat = 200 * time.Microsecond
	t.Cleanup(func() { sendHeartbeat = old })
	e.g.SetFault(func(method, path string) (int, string) {
		if isMailSend(path) {
			return 503, "backend error"
		}
		return 0, ""
	})
	e.setHook(func(r *http.Request, body []byte) (bool, chan struct{}) {
		if isMailSend(r.URL.Path) {
			time.Sleep(3 * time.Millisecond) // a few heartbeats during the send
		}
		return false, nil
	})
	var ids []int64
	for i := 0; i < 40; i++ {
		it, _ := a.Queue("work", "mail", store.Outgoing{To: []string{"priya.k@example.com"}, Subject: fmt.Sprint("hb", i), Body: "b"}, OriginYou)
		ids = append(ids, it.ID)
	}
	for round := 0; round < 5; round++ {
		a.DeliverDue(ctx)
		time.Sleep(50 * time.Millisecond)
		for _, id := range ids {
			if got := item(t, a, id); got.Status == store.StatusSending {
				t.Fatalf("round %d: #%d is %q with nobody sending it (error %q)", round, id, got.Status, got.Error)
			}
		}
		dbExec(t, a, `UPDATE outbox SET send_at=? WHERE status='queued'`, time.Now().Add(-time.Second).UnixMilli())
	}
}
