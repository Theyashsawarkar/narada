package mime

import (
	"encoding/base64"
	stdmime "mime"
	"mime/multipart"
	stdmail "net/mail"
	"strings"
	"testing"
)

func TestHTMLToText(t *testing.T) {
	got := HTMLToText(`<html><head><style>p{}</style></head><body><p>Hi&nbsp;there,</p><p>See <a href="https://x.example/pr/1">the PR</a><br>and <b>reply</b>.</p><ul><li>one</li><li>two</li></ul></body></html>`)
	got = tidy(got)
	for _, want := range []string{"Hi there,", "See the PR (https://x.example/pr/1)", "and reply.", "• one", "• two"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	if strings.Contains(got, "p{}") {
		t.Errorf("style leaked: %q", got)
	}
}

func TestTextPrefersPlain(t *testing.T) {
	enc := func(s string) string { return base64.URLEncoding.EncodeToString([]byte(s)) }
	p := Part{MimeType: "multipart/mixed", Parts: []Part{
		{MimeType: "multipart/alternative", Parts: []Part{
			{MimeType: "text/plain", Body: struct {
				AttachmentID string `json:"attachmentId"`
				Size         int    `json:"size"`
				Data         string `json:"data"`
			}{Data: enc("plain body\r\n")}},
			{MimeType: "text/html", Body: struct {
				AttachmentID string `json:"attachmentId"`
				Size         int    `json:"size"`
				Data         string `json:"data"`
			}{Data: enc("<p>html body</p>")}},
		}},
		{MimeType: "application/pdf", Filename: "a.pdf", Body: struct {
			AttachmentID string `json:"attachmentId"`
			Size         int    `json:"size"`
			Data         string `json:"data"`
		}{AttachmentID: "x", Size: 2048}},
	}}
	body, atts := Text(p)
	if body != "plain body" || len(atts) != 1 || atts[0].Name != "a.pdf" {
		t.Fatalf("got %q %+v", body, atts)
	}
}

func TestBuild(t *testing.T) {
	raw, err := Build(Draft{From: "me@x.example", To: []string{"Priya <priya@x.example>"}, Subject: "Re: Thursday — ok?", Body: "Yes.\nThanks", InReplyTo: "<a@b>"})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := base64.URLEncoding.DecodeString(raw)
	s := string(b)
	for _, want := range []string{"To: Priya <priya@x.example>", "In-Reply-To: <a@b>", "Content-Transfer-Encoding: base64"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in\n%s", want, s)
		}
	}
	msg, err := stdmail.ReadMessage(strings.NewReader(s))
	if err != nil {
		t.Fatal(err)
	}
	if got := DecodeHeader(msg.Header.Get("Subject")); got != "Re: Thursday — ok?" {
		t.Errorf("subject reads back as %q", got)
	}
}

// A long subject in an Indian script stays within mail's line limit and
// reads back whole; an attachment name with quotes can't break its header.
func TestBuildLongSubjectAndOddNames(t *testing.T) {
	subj := strings.Repeat("नमस्ते मित्र, बैठक गुरुवार को है। ", 6)
	raw, err := Build(Draft{From: "me@x.example", To: []string{"a@x.example"}, Subject: subj, Body: "b",
		Files: []File{{Name: `a"b; c.txt`, Type: "text/plain", Data: []byte("x")}, {Name: "रिपोर्ट.pdf", Type: "application/pdf", Data: []byte("y")}}})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := base64.URLEncoding.DecodeString(raw)
	for _, line := range strings.Split(string(b), "\r\n") {
		if len(line) > 998 {
			t.Fatalf("a %d-byte line", len(line))
		}
	}
	msg, err := stdmail.ReadMessage(strings.NewReader(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	if got := DecodeHeader(msg.Header.Get("Subject")); got != subj {
		t.Fatalf("subject reads back as %q", got)
	}
	_, params, err := stdmime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	mr := multipart.NewReader(msg.Body, params["boundary"])
	var names []string
	for {
		part, err := mr.NextPart()
		if err != nil {
			break
		}
		if fn := part.FileName(); fn != "" {
			names = append(names, fn)
		}
	}
	if strings.Join(names, "|") != `a"b; c.txt|रिपोर्ट.pdf` {
		t.Fatalf("attachment names read back as %q", names)
	}
	if _, err := Build(Draft{To: []string{"nope"}}); err == nil {
		t.Error("bad address accepted")
	}
	if _, err := Build(Draft{}); err == nil {
		t.Error("no recipients accepted")
	}
}

func TestAddresses(t *testing.T) {
	if n, a := ParseAddress(`"Kulkarni, Priya" <priya@x.example>`); n != "Kulkarni, Priya" || a != "priya@x.example" {
		t.Errorf("%q %q", n, a)
	}
	if got := ParseList("A <a@x.example>, b@y.example"); len(got) != 2 || got[1] != "b@y.example" {
		t.Errorf("%v", got)
	}
	if ReplySubject("Re: x") != "Re: x" || ReplySubject("x") != "Re: x" {
		t.Error("reply subject")
	}
}

func TestClean(t *testing.T) {
	in := "Invoice\x1b]52;c;ZXZpbA==\x07 due\x1b[2J‮nuf‬\ttab\nline"
	if got := Clean(in); got != "Invoice]52;c;ZXZpbA== due[2Jnuf\ttab\nline" {
		t.Errorf("%q", got)
	}
}

// English words stay plain (Gmail shows a space where an encoded word is
// cut between ASCII letters: "FacultyDek ho"), every subject decodes back
// exactly, and no line is longer than mail allows.
func TestEncodeHeaderKeepsEnglishWordsWhole(t *testing.T) {
	dec := new(stdmime.WordDecoder)
	for _, s := range []string{
		"Freelance Full-Stack Developer – FacultyDekho Lecture Marketplace",
		"नमस्ते दुनिया यह एक बहुत लंबा हिंदी विषय है जो कई शब्दों में बँटेगा और फिर भी सही आएगा",
		"Re: मीटिंग at 5pm – कल confirm करना, thanks!",
		"Plain ASCII subject stays as it is",
		"emoji 🎉🎉🎉🎉🎉🎉🎉🎉🎉🎉🎉🎉🎉🎉 party",
	} {
		enc := EncodeHeader(s)
		got, err := dec.DecodeHeader(strings.ReplaceAll(enc, "\r\n ", " "))
		if err != nil || got != s {
			t.Fatalf("%q: encoded %q decodes to %q (%v)", s, enc, got, err)
		}
		for _, line := range strings.Split("Subject: "+enc, "\r\n") {
			if len(line) > 78 {
				t.Fatalf("%q: line of %d characters: %q", s, len(line), line)
			}
		}
		for _, w := range strings.Fields(s) {
			if isASCII(w) && !strings.Contains(enc, w) {
				t.Fatalf("%q: the English word %q was encoded: %q", s, w, enc)
			}
		}
	}
}
