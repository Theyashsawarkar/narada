package whatsapp

import "testing"

// E8: replaceTag swaps "@<id>" inside an address-like word too: only the
// character after is checked, not the one before.
func TestE2EReplaceTagWholeTagOnly(t *testing.T) {
	const id, pn = "123456789012345", "919800000055"
	got := replaceTag("write to ops@"+id+".example or ask @"+id, id, pn)
	want := "write to ops@" + id + ".example or ask @" + pn
	if got != want {
		t.Fatalf("\n got %q\nwant %q", got, want)
	}
	if got := replaceTag("@"+id+"abc", id, pn); got != "@"+id+"abc" {
		t.Fatalf("tag followed by letters rewritten: %q", got)
	}
}
