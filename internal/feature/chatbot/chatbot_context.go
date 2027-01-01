package chatbot

// Ngữ cảnh giữa hai câu hỏi, do app giữ hộ.

import (
	"encoding/base64"
	"encoding/json"
	"slices"
)

// maxContextLen is the longest context accepted (api.md §17.2).
const maxContextLen = 512

// chatbotContext is what the next message needs from this one. It travels through
// the client as an opaque string; the server keeps no conversation.
type chatbotContext struct {
	Pokemon int64  `json:"p,omitempty"` // Pokémon talked about last
	Pending string `json:"i,omitempty"` // intent waiting for a Pokémon
	Stat    string `json:"s,omitempty"` // of the pending intent
	Type    string `json:"y,omitempty"` // of the pending intent
}

func (c chatbotContext) encode() string {
	if c == (chatbotContext{}) {
		return ""
	}
	b, err := json.Marshal(c)
	if err != nil {
		return "" // cannot happen: strings and an int
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// decodeContext ignores anything it did not write itself (api.md §17.2).
func (r *ruleSet) decodeContext(s string, x *index) chatbotContext {
	var c chatbotContext
	if s == "" || len(s) > maxContextLen {
		return chatbotContext{}
	}
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || json.Unmarshal(b, &c) != nil {
		return chatbotContext{}
	}
	if _, ok := x.byID[c.Pokemon]; !ok {
		c.Pokemon = 0
	}
	if !slices.Contains(statKeys, c.Stat) {
		c.Stat = ""
	}
	if !slices.Contains(typeKeys, c.Type) {
		c.Type = ""
	}
	// Only a question that was really waiting for a Pokémon, with all it needs.
	if in := r.intents[c.Pending]; in == nil || in.Needs["pokemon"] == 0 ||
		(in.Needs["stat"] > 0 && c.Stat == "") || (in.Needs["type"] > 0 && c.Type == "") {
		c.Pending = ""
	}
	return c
}
