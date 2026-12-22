package whatsapp

import "testing"

func TestRefineMimeOfficeFiles(t *testing.T) {
	cases := map[string]string{
		"a.xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		"a.docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		"a.zip":  "application/zip",
		"a.png":  "image/png",
	}
	for name, want := range cases {
		sniffed := "application/zip"
		if name == "a.png" {
			sniffed = "image/png"
		}
		if got := refineMime(sniffed, "/x/"+name); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
}
