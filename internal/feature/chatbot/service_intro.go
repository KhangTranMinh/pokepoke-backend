package chatbot

import (
	"context"
	"fmt"
)

// Intro is the body of GET /v1/chatbot/intro.
type Intro struct {
	Bubbles       []Bubble `json:"bubbles"`
	Suggestions   []string `json:"suggestions"`
	CreditCost    int64    `json:"creditCost"`
	CreditBalance int64    `json:"creditBalance"`
}

// Intro is what a new chatbot shows, with the price and the balance of userID.
func (s *Service) Intro(ctx context.Context, userID string) (Intro, error) {
	account, err := s.credits.Balance(ctx, userID)
	if err != nil {
		return Intro{}, fmt.Errorf("chatbot intro: %w", err)
	}
	bubbles, suggestions := s.engine.Intro()
	return Intro{Bubbles: bubbles, Suggestions: suggestions, CreditCost: s.cost, CreditBalance: account.Balance}, nil
}
