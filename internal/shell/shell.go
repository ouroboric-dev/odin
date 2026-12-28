// Package shell makes the commands that Odin prints for a person, who gives them to sh, bash, zsh or fish: each reads a command
// as exactly the words that it was made of. No other package quotes a word. It imports nothing of Odin, so that every package can
// use it.
package shell

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Unquoted is the characters that stand in a word with no quotes, as a pattern has them between brackets.
const Unquoted = `A-Za-z0-9_@%+=:,./-`

// plain matches a word that every shell reads as it is, with no quotes: % and = do not begin one.
var plain = regexp.MustCompile(`^[A-Za-z0-9_@+:,./-][` + Unquoted + `]*$`)

// Copyable reports whether s can stand in a command that a person copies from a terminal or a page: each character of it
// is one that shows.
func Copyable(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) })
}

// Line is the command of words, for a person to copy. With a word that is not Copyable there is no command: Line then says
// what to do by hand, as a phrase that stands where the command would. No shell runs the phrase alone: its brackets are a mistake
// in each. fish looks for programs named by and a when text stands before it; the words are quoted, so nothing in them runs.
func Line(words ...string) string {
	return LineOr("(by hand (a command cannot hold a character that does not show): "+byHand(words)+")", words...)
}

// LineOr is Line, with instead for what to do by hand.
func LineOr(instead string, words ...string) string {
	out := make([]string, 0, len(words))
	for _, w := range words {
		if !Copyable(w) {
			return instead
		}
		out = append(out, word(w))
	}
	return strings.Join(out, " ")
}

// byHand names words as no command: the first, then the others.
func byHand(words []string) string {
	named := make([]string, 0, len(words))
	for _, w := range words {
		named = append(named, word(Shown(w)))
	}
	if len(named) == 1 {
		return named[0]
	}
	return named[0] + ", with the words " + strings.Join(named[1:], " ")
}

// word is s, which is Copyable, as one word. A quote mark and a backslash stand outside the quotes, each after a backslash,
// since fish reads a backslash between quotes and sh does not.
func word(s string) string {
	if plain.MatchString(s) {
		return s
	}
	if s == "" {
		return "''"
	}
	var b strings.Builder
	for s != "" {
		i := strings.IndexAny(s, `'\`)
		if i == 0 {
			b.WriteString(`\` + s[:1])
			s = s[1:]
			continue
		}
		if i < 0 {
			i = len(s)
		}
		b.WriteString("'" + s[:i] + "'")
		s = s[i:]
	}
	return b.String()
}

// Shown is a text as a terminal or a page shows it: each character that does not show, which a terminal could act on, is
// escaped where it stands. A command in the text stays as it is, since Line makes none with such a character.
func Shown(s string) string {
	if Copyable(s) {
		return s
	}
	var b strings.Builder
	for s != "" {
		r, n := utf8.DecodeRuneInString(s)
		if unicode.IsPrint(r) && (r != utf8.RuneError || n > 1) {
			b.WriteString(s[:n])
		} else {
			q := strconv.Quote(s[:n])
			b.WriteString(q[1 : len(q)-1])
		}
		s = s[n:]
	}
	return b.String()
}
