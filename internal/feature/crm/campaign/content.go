package campaign

// Chữ của tin: vi bắt buộc, en tùy chọn (design.md §13.8), lưu JSON. Biến cá nhân hóa {ten}, {so_credit},
// {ten_qua}; biến nào dùng thì phải có chữ thay thế của đúng ngôn ngữ đó.

import (
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The personal variables.
const (
	VarName   = "ten"
	VarCredit = "so_credit"
	VarReward = "ten_qua"
)

var variables = []string{VarName, VarCredit, VarReward}

// Variables lists the personal variables.
func Variables() []string { return slices.Clone(variables) }

// Lengths in characters.
const (
	MaxTitle    = 80
	MaxBody     = 300
	MaxButton   = 30
	MaxFallback = 40
)

// Languages of a message.
const (
	LangVI = "vi"
	LangEN = "en"
)

// Text is the words of one language.
type Text struct {
	Title     string            `json:"title"`
	Body      string            `json:"body"`
	Button    string            `json:"button"`
	Fallbacks map[string]string `json:"fallbacks,omitempty"` // by variable
}

// Content is the words of a message; EN may be empty.
type Content struct {
	VI Text `json:"vi"`
	EN Text `json:"en"`
}

// Empty reports a language nothing was typed for.
func (t Text) Empty() bool {
	return t.Title == "" && t.Body == "" && t.Button == "" && len(t.Fallbacks) == 0
}

func (t Text) trimmed() Text {
	out := Text{Title: strings.TrimSpace(t.Title), Body: strings.TrimSpace(t.Body), Button: strings.TrimSpace(t.Button)}
	for _, v := range variables {
		if f := strings.TrimSpace(t.Fallbacks[v]); f != "" {
			if out.Fallbacks == nil {
				out.Fallbacks = map[string]string{}
			}
			out.Fallbacks[v] = f
		}
	}
	return out
}

func (c Content) trimmed() Content { return Content{VI: c.VI.trimmed(), EN: c.EN.trimmed()} }

var placeholder = regexp.MustCompile(`\{([^{}]*)\}`)

var errBraces = errors.New("a { or } that is not a variable")

// used lists the variables of s; an unknown variable or a lone brace is an error.
func used(s string) ([]string, error) {
	var out []string
	for _, m := range placeholder.FindAllStringSubmatch(s, -1) {
		if !slices.Contains(variables, m[1]) {
			return nil, errors.New("unknown variable {" + m[1] + "}; use {ten}, {so_credit} or {ten_qua}")
		}
		out = append(out, m[1])
	}
	if strings.ContainsAny(placeholder.ReplaceAllString(s, ""), "{}") {
		return nil, errBraces
	}
	return out, nil
}

func badLine(s string, lines bool) bool {
	return !utf8.ValidString(s) || strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) && (!lines || r != '\n' && r != '\r') })
}

// check puts the problems of one language into e; field names are "<lang>_<part>".
func (t Text) check(lang string, e ValidationError, inApp bool) {
	need := map[string]bool{}
	for _, f := range []struct {
		name, value string
		max         int
		lines       bool
	}{{"title", t.Title, MaxTitle, false}, {"body", t.Body, MaxBody, true}, {"button", t.Button, MaxButton, false}} {
		field := lang + "_" + f.name
		vars, err := used(f.value)
		switch {
		case f.value == "" && (inApp || f.name != "button"):
			e[field] = "required"
		case utf8.RuneCountInString(f.value) > f.max:
			e[field] = "at most " + strconv.Itoa(f.max) + " characters"
		case badLine(f.value, f.lines):
			e[field] = "no control characters"
		case err != nil:
			e[field] = err.Error()
		}
		for _, v := range vars {
			need[v] = true
		}
	}
	for _, v := range variables {
		field, value := lang+"_fallback_"+v, t.Fallbacks[v]
		switch {
		case value == "" && need[v]:
			e[field] = "required because the text uses {" + v + "}"
		case utf8.RuneCountInString(value) > MaxFallback || badLine(value, false) || strings.ContainsAny(value, "{}"):
			e[field] = "plain text of at most " + strconv.Itoa(MaxFallback) + " characters"
		}
	}
}

// validate: the button is needed by the in-app message only.
func (c Content) validate(e ValidationError, inApp bool) {
	c.VI.check(LangVI, e, inApp)
	if !c.EN.Empty() {
		c.EN.check(LangEN, e, inApp)
	}
}

// Render puts the values of one account into s; an empty value takes the
// fallback.
func (t Text) Render(s string, values map[string]string) string {
	return placeholder.ReplaceAllStringFunc(s, func(m string) string {
		name := m[1 : len(m)-1]
		if v := strings.TrimSpace(values[name]); v != "" {
			return v
		}
		return t.Fallbacks[name]
	})
}

// For picks the language of a locale such as "en-US": English when there is an
// English text, else Vietnamese.
func (c Content) For(locale string) Text {
	if !c.EN.Empty() && strings.HasPrefix(strings.ToLower(locale), LangEN) {
		return c.EN
	}
	return c.VI
}

func (c Content) encode() (string, error) {
	b, err := json.Marshal(c)
	return string(b), err
}

func decodeContent(s string) (Content, error) {
	var c Content
	err := json.Unmarshal([]byte(s), &c)
	return c, err
}
