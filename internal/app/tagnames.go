package app

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// reAtName is an "@" that starts a word made of letters: a person called by
// name. (A number is already a tag; an email address has a letter before.)
var reAtName = regexp.MustCompile(`(?:^|[\s(\[{"'“‘«])@(\p{L}[\p{L}\p{M}\p{N}_-]*)`)

// TagNames turns each "@Name" in a message to a group into a real tag, "@" and
// the member's number: WhatsApp only notifies those, and "@Asha" as plain text
// looks like a tag to whoever sent it. A name fits one member by the whole name
// or one word of it; when nobody or several fit it is an error, so the message
// doesn't go out with a tag that reaches nobody.
func (a *App) TagNames(space, text string) (string, error) {
	found := reAtName.FindAllStringSubmatchIndex(text, -1)
	if len(found) == 0 {
		return text, nil
	}
	people := a.WhatsAppPeople(space)
	var b strings.Builder
	done := 0
	for _, f := range found {
		start, end := f[2], f[3]
		if start < done {
			continue // inside the name before it
		}
		word := text[start:end]
		var full, part []string // numbers; full: the longest whole name written here
		longest := 0
		for _, p := range people {
			number, _, _ := strings.Cut(p.JID, "@")
			if n := startsWithName(text[start:], p.Name); n > longest {
				longest, full = n, []string{number}
			} else if n > 0 && n == longest {
				full = append(full, number)
			}
			for _, w := range strings.FieldsFunc(p.Name, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsMark(r) && !unicode.IsNumber(r) }) {
				if strings.EqualFold(w, word) {
					part = append(part, number)
					break
				}
			}
		}
		who := part
		if longest > 0 {
			who, end = full, start+longest
		}
		switch len(who) {
		case 1:
			b.WriteString(text[done:start] + who[0])
			done = end
		case 0:
			return "", fmt.Errorf("nobody called %q is known in this group, so @%s would tag nobody: write @ and their number with country code, or leave out the @", word, word)
		default:
			return "", fmt.Errorf("@%s could be %d people here (+%s): write @ and the number of the one you mean", word, len(who), strings.Join(who, ", +"))
		}
	}
	return b.String() + text[done:], nil
}

// startsWithName is how many bytes of s the whole name takes at its start (any
// case, ending at a word's end), 0 when s doesn't start with it.
func startsWithName(s, name string) int {
	if name == "" || len(s) < len(name) || !strings.EqualFold(s[:len(name)], name) {
		return 0
	}
	if next, _ := utf8.DecodeRuneInString(s[len(name):]); len(s) > len(name) && (unicode.IsLetter(next) || unicode.IsNumber(next)) {
		return 0
	}
	return len(name)
}
