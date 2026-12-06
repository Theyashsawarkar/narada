package whatsapp

import "testing"

func TestReplaceTagWholeTagsOnly(t *testing.T) {
	got := replaceTag("@123456789012345 and @1234567890123456, @123456789012345.", "123456789012345", "919800000055")
	if got != "@919800000055 and @1234567890123456, @919800000055." {
		t.Fatalf("%q", got)
	}
}
