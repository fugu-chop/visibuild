// Package game runs flashcard games: picking questions, checking answers and
// adjusting card weights.
package game

import (
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"sync"

	"visibuild/internal/card"
)

// CardStore is what the game needs from persistence. Defined here, by the consumer,
// so tests can pass a fake.
type CardStore interface {
	Cards(ctx context.Context, category string) ([]card.Card, error)
	SetWeight(ctx context.Context, cardID int64, weight int) error
}

type Phase int

const (
	AwaitingAnswer Phase = iota
	Reviewing            // answered wrong; showing the reason until the user picks Next
)

// Turn is one showing of a question.
type Turn struct {
	// Seq goes up on every showing. Answers must quote it, so a stale or repeated
	// submit is rejected even when a one-card deck shows the same card again.
	Seq     int
	Card    card.Card
	Answers []card.Answer // shuffled once per showing
}

// Game is a snapshot of a game's state. Service returns copies, so callers can read
// it without holding the lock.
type Game struct {
	ID       string
	Category string
	Phase    Phase
	Current  Turn
	Score    Score
}

// Result is the outcome of answering.
type Result struct {
	Correct       bool
	CorrectAnswer card.Answer
	Reason        string
	Next          *Turn // set when correct: the game moves straight on
}

type Score struct {
	Correct  int
	Answered int
}

// Percent returns the share answered correctly. ok is false when nothing was
// answered, so the UI can say so instead of showing 0%.
func (s Score) Percent() (pct float64, ok bool) {
	if s.Answered == 0 {
		return 0, false
	}
	return float64(s.Correct) * 100 / float64(s.Answered), true
}

// Service holds the games in progress. They live in memory only: there is one user
// and no history is required. An ended game is removed from the map.
type Service struct {
	store CardStore
	rnd   Random

	// mu guards games, and rnd too: math/rand/v2's Rand is not safe for concurrent use.
	mu    sync.Mutex
	games map[string]*Game
}

func NewService(store CardStore, rnd Random) *Service {
	return &Service{store: store, rnd: rnd, games: map[string]*Game{}}
}

// Start begins a game in category ("" means all categories).
func (s *Service) Start(ctx context.Context, category string) (Game, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	turn, err := s.nextTurn(ctx, category, 0, 0)
	if err != nil {
		return Game{}, fmt.Errorf("game.Start category=%q: %w", category, err)
	}
	// The ID only has to be unique (so an old URL never matches a new game after a
	// restart); it doesn't affect play, so it isn't drawn from the seeded rnd.
	g := &Game{ID: rand.Text(), Category: category, Phase: AwaitingAnswer, Current: turn}
	s.games[g.ID] = g
	return *g, nil
}

func (s *Service) Get(id string) (Game, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	g, ok := s.games[id]
	if !ok {
		return Game{}, fmt.Errorf("game.Get id=%s: %w", id, ErrGameEnded)
	}
	return *g, nil
}

// Answer records the answer to the question on screen. seq must match the current
// turn, and each turn can be answered once.
func (s *Service) Answer(ctx context.Context, id string, seq int, answerID int64) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	g, ok := s.games[id]
	if !ok {
		return Result{}, fmt.Errorf("game.Answer id=%s: %w", id, ErrGameEnded)
	}
	cur := g.Current
	if g.Phase != AwaitingAnswer || seq != cur.Seq {
		return Result{}, fmt.Errorf("game.Answer id=%s seq=%d current=%d phase=%d: %w",
			id, seq, cur.Seq, g.Phase, ErrStaleTurn)
	}
	chosen, ok := cur.Card.Answer(answerID)
	if !ok {
		return Result{}, fmt.Errorf("game.Answer id=%s card=%d answer=%d: %w", id, cur.Card.ID, answerID, ErrInvalidAnswer)
	}

	// Save the weight before changing game state: if it fails nothing has been
	// counted, and the user can submit again.
	w := card.NextWeight(cur.Card.Weight, chosen.Correct)
	if err := s.store.SetWeight(ctx, cur.Card.ID, w); err != nil {
		return Result{}, fmt.Errorf("game.Answer id=%s card=%d: %w", id, cur.Card.ID, err)
	}

	res := Result{Correct: chosen.Correct, CorrectAnswer: cur.Card.CorrectAnswer(), Reason: cur.Card.Reason}
	g.Score.Answered++
	if !chosen.Correct {
		g.Phase = Reviewing
		return res, nil
	}

	g.Score.Correct++
	next, err := s.nextTurn(ctx, g.Category, cur.Card.ID, cur.Seq)
	if err != nil {
		// The answer is already counted; leave the user in review so Next can retry the pick.
		g.Phase = Reviewing
		return Result{}, fmt.Errorf("game.Answer id=%s pick next: %w", id, err)
	}
	g.Current = next
	res.Next = &next
	return res, nil
}

// Next moves on after a wrong answer.
func (s *Service) Next(ctx context.Context, id string) (Turn, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	g, ok := s.games[id]
	if !ok {
		return Turn{}, fmt.Errorf("game.Next id=%s: %w", id, ErrGameEnded)
	}
	if g.Phase != Reviewing {
		return Turn{}, fmt.Errorf("game.Next id=%s: not reviewing: %w", id, ErrStaleTurn)
	}
	next, err := s.nextTurn(ctx, g.Category, g.Current.Card.ID, g.Current.Seq)
	if err != nil {
		return Turn{}, fmt.Errorf("game.Next id=%s: %w", id, err)
	}
	g.Current, g.Phase = next, AwaitingAnswer
	return next, nil
}

// Stop ends the game and returns its score.
func (s *Service) Stop(id string) (Score, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	g, ok := s.games[id]
	if !ok {
		return Score{}, fmt.Errorf("game.Stop id=%s: %w", id, ErrGameEnded)
	}
	delete(s.games, id)
	return g.Score, nil
}

// EndAll ends every game. A new upload calls it, because the games' cards no longer exist.
func (s *Service) EndAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.games)
}

// nextTurn reloads cards (for fresh weights), picks one and shuffles its answers.
// The caller must hold s.mu.
func (s *Service) nextTurn(ctx context.Context, category string, lastID int64, lastSeq int) (Turn, error) {
	cards, err := s.store.Cards(ctx, category)
	if err != nil {
		return Turn{}, fmt.Errorf("load cards: %w", err)
	}
	c, err := Pick(s.rnd, cards, lastID)
	if err != nil {
		return Turn{}, err
	}
	// Clone: slicing c.Answers would share its memory and shuffle Card.Answers as well.
	answers := slices.Clone(c.Answers[:])
	s.rnd.Shuffle(len(answers), func(i, j int) { answers[i], answers[j] = answers[j], answers[i] })
	return Turn{Seq: lastSeq + 1, Card: c, Answers: answers}, nil
}
