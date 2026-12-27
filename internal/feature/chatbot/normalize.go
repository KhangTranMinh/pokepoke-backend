package chatbot

// Chuẩn hóa câu hỏi: chữ thường, bỏ dấu, chỉ giữ a-z 0-9. Dấu không bị vứt hẳn mà ghi lại theo từng từ,
// vì "là" (từ nối) và "lá" (hệ cỏ) bỏ dấu giống nhau.

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Input bounds: the API allows 200 characters (api.md §17.2); the byte bound
// only keeps normalisation cheap for a caller that did not check.
const (
	maxTextRunes = 200
	maxTextBytes = 4096
)

// token is one word of a normalised sentence.
type token struct {
	s string // a-z 0-9 only
	// marks are the Vietnamese diacritics the word was typed with, sorted, so
	// tone placement ("khoẻ" / "khỏe") does not matter. "" when typed without.
	marks string
}

const dStroke = 'đ'

// tokenize splits text into normalised words. Both Unicode compositions give
// the same result.
func tokenize(text string) []token {
	if len(text) > maxTextBytes {
		text = text[:maxTextBytes]
	}
	text = norm.NFC.String(strings.ToValidUTF8(text, " "))
	if utf8.RuneCountInString(text) > maxTextRunes {
		text = string([]rune(text)[:maxTextRunes])
	}
	var (
		out   []token
		word  strings.Builder
		marks []rune
	)
	flush := func() {
		if word.Len() == 0 {
			marks = marks[:0]
			return
		}
		slices.Sort(marks)
		out = append(out, token{s: word.String(), marks: string(marks)})
		word.Reset()
		marks = marks[:0]
	}
	for _, r := range norm.NFKD.String(text) {
		r = unicode.ToLower(r)
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			word.WriteRune(r)
		case r == dStroke:
			word.WriteByte('d')
			marks = append(marks, dStroke)
		case unicode.Is(unicode.Mn, r):
			if word.Len() > 0 {
				marks = append(marks, r)
			}
		case r == '\'' || r == '’':
			// "farfetch'd" is one word.
		case r == '♀' || r == '♂':
			flush()
			if r == '♀' {
				out = append(out, token{s: "f"})
			} else {
				out = append(out, token{s: "m"})
			}
		default:
			flush()
		}
	}
	flush()
	return out
}

// plain is the normalised form of s without diacritics, words joined by one space.
func plain(s string) string {
	ts := tokenize(s)
	words := make([]string, len(ts))
	for i, t := range ts {
		words[i] = t.s
	}
	return strings.Join(words, " ")
}

// expand replaces chatbot abbreviations word by word ("ko" -> "khong").
func expand(ts []token, shortcuts map[string]string) []token {
	out := make([]token, 0, len(ts))
	for _, t := range ts {
		full, ok := shortcuts[t.s]
		if !ok || t.marks != "" {
			out = append(out, t)
			continue
		}
		for _, w := range strings.Fields(full) {
			out = append(out, token{s: w})
		}
	}
	return out
}

// phrase is a rule phrase prepared for matching.
type phrase []token

func newPhrase(s string) phrase { return tokenize(s) }

// at reports whether p starts at ts[i] and none of those words is used. With
// strict, a word typed with diacritics must carry the same ones as the phrase.
func (p phrase) at(ts []token, i int, used []bool, strict bool) bool {
	if len(p) == 0 || i+len(p) > len(ts) {
		return false
	}
	for j, w := range p {
		t := ts[i+j]
		if (used != nil && used[i+j]) || t.s != w.s || (strict && t.marks != "" && t.marks != w.marks) {
			return false
		}
	}
	return true
}
