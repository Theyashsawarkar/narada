package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Theyashsawarkar/narada/internal/whatsapp"
)

func TestE2EStatusItemSendsNoReceipt(t *testing.T) {
	m, w := waModel(t, whatsapp.StatusChat)
	for s := 0; s < 8; s++ {
		m.sec = s
		m.reload()
		for i, sp := range m.spaces {
			if strings.HasPrefix(sp.Name, whatsapp.StatusChat) {
				m.sel = i
				m.loadPreview(true)
				cur, _ := m.curSpace()
				t.Logf("sec %d: status item %q unread=%d key=%q", s, sp.Name, cur.Unread, m.shownKey())
				w.Read = nil
				m = quickSeen(m)
				for k := 0; k < 3; k++ {
					m = seenTick(m)
					time.Sleep(80 * time.Millisecond)
				}
				time.Sleep(200 * time.Millisecond)
				if len(w.Read) > 0 {
					t.Fatalf("receipt for %v while a status was shown", w.Read)
				}
				return
			}
		}
	}
	t.Log("no status item found in any section")
}
