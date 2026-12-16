package game

import (
	"context"
	"crypto/rand"
	"fmt"
	"math"
	"slices"
	"sync"

	"visibuild/internal/card"
)

// CardStore is defined here, by its consumer, so tests can pass a fake.
type CardStore interface {
	Cards(ctx context.Context, category string) ([]card.Card, error)
	SetWeight(ctx context.Context, cardID int64, weight int) error
}

// Outcome is the current turn's state. It replaces a phase flag plus a separate
// "was it correct" bool, which allowed combinations that meant nothing. Unanswered is
// the zero value, so a new turn needs no explicit reset.
type Outcome int

const (
	Unanswered Outcome = iota
	Correct
	Wrong
)

func (o Outcome) Answered() bool { return o != Unanswered }

func (o Outcome) String() string {
	switch o {
	case Unanswered:
		return "Unanswered"
	case Correct:
		return "Correct"
	case Wrong:
		return "Wrong"
	}
	return fmt.Sprintf("Outcome(%d)", int(o))
}

func outcomeOf(correct bool) Outcome {
	if correct {
		return Correct
	}
	return Wrong
}

type Turn struct {
	// Seq goes up on every showing. Answers must quote it, so a stale or repeated
	// submit is rejected even when a one-card deck shows the same card again.
	Seq     int
	Card    card.Card
	Answers []card.Answer
}

// Service returns copies of Game, so callers can read one without holding the lock.
type Game struct {
	ID       string
	Category string
	Current  Turn
	// Outcome is kept so a page reload shows the same outcome screen.
	Outcome Outcome
	Score   Score
}

type Result struct {
	Correct       bool
	CorrectAnswer card.Answer
	Reason        string
}

type Score struct {
	Correct  int
	Answered int
}

// Percent's ok is false when nothing was answered, so the UI can say so instead of
// showing 0%. A partly-correct score stays within 1..99: plain rounding would show
// 199/200 as 100% and 1/201 as 0%, which misreport the result.
func (s Score) Percent() (pct int, ok bool) {
	if s.Answered == 0 {
		return 0, false
	}
	pct = int(math.Round(float64(s.Correct) * 100 / float64(s.Answered)))
	if s.Correct > 0 && s.Correct < s.Answered {
		pct = min(max(pct, 1), 99)
	}
	return pct, true
}

// Service keeps the game in memory only: there is one user and no history is
// required. Only one game runs at a time, so starting another (say, in a second tab)
// ends the first; requests still carry the game ID so the old tab sees it ended.
type Service struct {
	store CardStore
	rnd   Random

	// mu guards current, and rnd too: math/rand/v2's Rand is not safe for concurrent use.
	mu      sync.Mutex
	current *Game
	// lastStopped keeps the most recent stopped game's score, so the score page can be
	// a GET (refresh-safe) after Stop's POST. One user, so one score is enough.
	lastStopped struct {
		id    string
		score Score
	}
}

func NewService(store CardStore, rnd Random) *Service {
	return &Service{store: store, rnd: rnd}
}

// lookup returns the current game only if id names it. The caller must hold s.mu.
func (s *Service) lookup(id string) (*Game, bool) {
	if s.current == nil || s.current.ID != id {
		return nil, false
	}
	return s.current, true
}

// Start treats an empty category as all categories.
func (s *Service) Start(ctx context.Context, category string) (Game, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	turn, err := s.nextTurn(ctx, category, 0, 0)
	if err != nil {
		return Game{}, fmt.Errorf("game.Start category=%q: %w", category, err)
	}
	// The ID only has to be unique (so an old URL never matches a new game after a
	// restart); it doesn't affect play, so it isn't drawn from the seeded rnd.
	g := &Game{ID: rand.Text(), Category: category, Current: turn}
	s.current = g
	return *g, nil
}

func (s *Service) Get(id string) (Game, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	g, ok := s.lookup(id)
	if !ok {
		return Game{}, fmt.Errorf("game.Get id=%s: %w", id, ErrGameEnded)
	}
	return *g, nil
}

func (s *Service) Answer(ctx context.Context, id string, seq int, answerID int64) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	g, ok := s.lookup(id)
	if !ok {
		return Result{}, fmt.Errorf("game.Answer id=%s: %w", id, ErrGameEnded)
	}
	cur := g.Current
	if g.Outcome.Answered() || seq != cur.Seq {
		return Result{}, fmt.Errorf("game.Answer id=%s seq=%d current=%d outcome=%s: %w",
			id, seq, cur.Seq, g.Outcome, ErrStaleTurn)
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

	g.Score.Answered++
	if chosen.Correct {
		g.Score.Correct++
	}
	// Both outcomes wait for Next, so the user decides when to move on.
	g.Outcome = outcomeOf(chosen.Correct)
	return Result{Correct: chosen.Correct, CorrectAnswer: cur.Card.CorrectAnswer(), Reason: cur.Card.Reason}, nil
}

func (s *Service) Next(ctx context.Context, id string) (Turn, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	g, ok := s.lookup(id)
	if !ok {
		return Turn{}, fmt.Errorf("game.Next id=%s: %w", id, ErrGameEnded)
	}
	if !g.Outcome.Answered() {
		return Turn{}, fmt.Errorf("game.Next id=%s: current question not answered: %w", id, ErrStaleTurn)
	}
	next, err := s.nextTurn(ctx, g.Category, g.Current.Card.ID, g.Current.Seq)
	if err != nil {
		return Turn{}, fmt.Errorf("game.Next id=%s: %w", id, err)
	}
	g.Current, g.Outcome = next, Unanswered
	return next, nil
}

func (s *Service) Stop(id string) (Score, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	g, ok := s.lookup(id)
	if !ok {
		return Score{}, fmt.Errorf("game.Stop id=%s: %w", id, ErrGameEnded)
	}
	s.current = nil
	s.lastStopped.id, s.lastStopped.score = id, g.Score
	return g.Score, nil
}

// Score only knows the most recently stopped game; any other ID, including a game
// still running, gives ErrGameEnded.
func (s *Service) Score(id string) (Score, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if id == "" || id != s.lastStopped.id {
		return Score{}, fmt.Errorf("game.Score id=%s: no final score: %w", id, ErrGameEnded)
	}
	return s.lastStopped.score, nil
}

// EndCurrent exists for uploads: a new upload deletes the cards the game was using.
func (s *Service) EndCurrent() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.current = nil
}

// nextTurn reloads cards every time so picks use fresh weights. The caller must hold s.mu.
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
