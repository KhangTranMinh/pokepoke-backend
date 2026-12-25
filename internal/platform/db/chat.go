package db

import (
	"context"
	"fmt"
)

// ChatSignature is compared to decide whether the chat index must be rebuilt
// (see the ChatSignature query).
type ChatSignature struct {
	Details, NewestDetail, NewestCatalog, Images, ImageIDs int64
}

// ChatPokemon is one visible catalog row with its stored detail payload
// ("" when the detail is not cached yet).
type ChatPokemon struct {
	ListedPokemon
	Payload string
}

// ChatSignature reads the current signature of the chat index sources.
func (d *DB) ChatSignature(ctx context.Context) (ChatSignature, error) {
	r, err := d.ReadQ.ChatSignature(ctx)
	if err != nil {
		return ChatSignature{}, fmt.Errorf("chat signature: %w", err)
	}
	return ChatSignature{Details: r.Details, NewestDetail: r.NewestDetail, NewestCatalog: r.NewestCatalog, Images: r.Images, ImageIDs: r.ImageIds}, nil
}

// ChatCatalog returns the visible catalog in PokeAPI order with details.
func (d *DB) ChatCatalog(ctx context.Context) ([]ChatPokemon, error) {
	rows, err := d.ReadQ.ListChatPokemon(ctx)
	if err != nil {
		return nil, fmt.Errorf("chat catalog: %w", err)
	}
	out := make([]ChatPokemon, len(rows))
	for i, r := range rows {
		out[i] = ChatPokemon{
			ListedPokemon: ListedPokemon{ID: r.ID, Name: r.Name, Types: r.Types, ImageStatus: r.ImageStatus},
			Payload:       r.Payload,
		}
	}
	return out, nil
}
