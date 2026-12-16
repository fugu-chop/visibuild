// Package upload replaces the question set from an uploaded CSV file.
package upload

import (
	"context"
	"fmt"
	"io"

	"visibuild/internal/card"
	"visibuild/internal/csvimport"
)

type Replacer interface {
	ReplaceAll(ctx context.Context, cards []card.NewCard) error
}

type GameEnder interface {
	EndAll()
}

type Service struct {
	store Replacer
	games GameEnder
}

func NewService(store Replacer, games GameEnder) *Service {
	return &Service{store: store, games: games}
}

// Upload is all-or-nothing. It checks the whole file, then replaces every card in one
// transaction, and only then ends the games in progress. If the save fails, the old
// cards are untouched and games can carry on.
func (s *Service) Upload(ctx context.Context, r io.Reader) error {
	cards, err := csvimport.Parse(r)
	if err != nil {
		return err // *csvimport.ValidationError: user input, shown as-is
	}
	if err := s.store.ReplaceAll(ctx, cards); err != nil {
		return fmt.Errorf("upload.Upload save %d cards: %w", len(cards), err)
	}
	s.games.EndAll()
	return nil
}
