package app

import (
	"context"
	"strings"
	"testing"

	"github.com/Theyashsawarkar/narada/internal/store"
)

// An agent wrote "@Name" in a group: plain text, so nobody was notified.
func TestTagNames(t *testing.T) {
	a, _ := setupWhatsApp(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if ok, err := a.StartWhatsApp(ctx); !ok || err != nil {
		t.Fatal(ok, err)
	}
	const trek = "120363000000000001@g.us"
	// a second Kunal joins, with a longer name
	if err := a.Store.SetWhatsAppMembers(trek, []string{"919800000002@s.whatsapp.net", "919800000003@s.whatsapp.net", "919800000004@s.whatsapp.net", "919800000005@s.whatsapp.net", "919800000006@s.whatsapp.net"}); err != nil {
		t.Fatal(err)
	}
	if err := a.Store.PutUser(store.WhatsAppAccount, "919800000005@s.whatsapp.net", "Kunal Rao ( Client )", ""); err != nil {
		t.Fatal(err)
	}
	if err := a.Store.PutUser(store.WhatsAppAccount, "919800000006@s.whatsapp.net", "Meera Rao", ""); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ in, want, wrong string }{
		{in: "@Sneha see this", want: "@919800000003 see this"},
		{in: "ok (@ravi) and @Ravi Kulkarni, look", want: "ok (@919800000002) and @919800000002, look"},
		{in: "@919800000003 done", want: "@919800000003 done"},
		{in: "@Kunal Rao ( Client ) sir, look", want: "@919800000005 sir, look"},
		{in: "@Kunal hi", want: "@919800000004 hi"}, // his whole name
		{in: "@client sir", want: "@919800000005 sir"},
		{in: "@Rao sir", wrong: "2 people"},
		{in: "mail asha@example.com, 5 @ 20", want: "mail asha@example.com, 5 @ 20"},
		{in: "@Snehal hi", wrong: "nobody called"},
		{in: "@Nobody hi", wrong: "nobody called"},
	} {
		got, err := a.TagNames(trek, c.in)
		if c.wrong != "" {
			if err == nil || !strings.Contains(err.Error(), c.wrong) || got != "" {
				t.Errorf("%q: got %q, %v; want an error with %q", c.in, got, err, c.wrong)
			}
		} else if err != nil || got != c.want {
			t.Errorf("%q: got %q, %v; want %q", c.in, got, err, c.want)
		}
	}
}
