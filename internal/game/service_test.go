package game_test

import (
	"context"
	"errors"
	"testing"

	"visibuild/internal/card"
	"visibuild/internal/game"
)

type fakeStore struct {
	cards     []card.Card
	weightErr error
}

func (f *fakeStore) Cards(_ context.Context, category string) ([]card.Card, error) {
	var out []card.Card
	for _, c := range f.cards {
		if category == "" || c.Category == category {
			out = append(out, c)
		}
	}
	return out, nil
}

func (f *fakeStore) SetWeight(_ context.Context, id int64, w int) error {
	if f.weightErr != nil {
		return f.weightErr
	}
	for i := range f.cards {
		if f.cards[i].ID == id {
			f.cards[i].Weight = w
		}
	}
	return nil
}

func (f *fakeStore) weight(id int64) int {
	for _, c := range f.cards {
		if c.ID == id {
			return c.Weight
		}
	}
	return -1
}

// mkCard makes answer 2 correct, so wrongID can rely on answer 1 being wrong.
func mkCard(id int64, category string) card.Card {
	c := card.Card{ID: id, Category: category, Question: "Q", Reason: "R", Weight: 1}
	for i := range c.Answers {
		c.Answers[i] = card.Answer{ID: id*10 + int64(i+1), Correct: i == 1}
	}
	return c
}

func correctID(c card.Card) int64 { return c.CorrectAnswer().ID }
func wrongID(c card.Card) int64   { return c.Answers[0].ID }

var ctx = context.Background()

func newService(cs ...card.Card) (*game.Service, *fakeStore) {
	st := &fakeStore{cards: cs}
	return game.NewService(st, seeded()), st
}

func TestStart_NoCards(t *testing.T) {
	svc, _ := newService(mkCard(1, "Maths"))
	if _, err := svc.Start(ctx, "Geo"); !errors.Is(err, game.ErrNoCards) {
		t.Fatalf("err = %v, want ErrNoCards", err)
	}
}

func TestStart_ShowsFirstQuestion(t *testing.T) {
	svc, _ := newService(mkCard(1, "Maths"), mkCard(2, "Geo"))
	g, err := svc.Start(ctx, "Geo")
	if err != nil {
		t.Fatal(err)
	}
	if g.ID == "" || g.Outcome != game.Unanswered || g.Current.Card.ID != 2 || len(g.Current.Answers) != 4 {
		t.Errorf("game = %+v", g)
	}
}

func TestAnswer_CorrectWaitsForNext(t *testing.T) {
	svc, st := newService(mkCard(1, ""), mkCard(2, ""))
	st.cards[0].Weight, st.cards[1].Weight = 3, 3
	g, _ := svc.Start(ctx, "")
	cur := g.Current

	res, err := svc.Answer(ctx, g.ID, cur.Seq, correctID(cur.Card))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Correct || res.CorrectAnswer.ID != correctID(cur.Card) {
		t.Errorf("result = %+v, want correct", res)
	}
	if w := st.weight(cur.Card.ID); w != 2 {
		t.Errorf("weight after correct = %d, want 2", w)
	}
	// The question stays on screen until the user asks for the next one.
	assertAnswered(t, svc, g.ID, cur, game.Correct)

	next, err := svc.Next(ctx, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	if next.Card.ID == cur.Card.ID || next.Seq != cur.Seq+1 {
		t.Errorf("next turn = %+v, want a different card with seq %d", next, cur.Seq+1)
	}
	// The previous turn's outcome must not leak into the new one.
	if g, _ := svc.Get(g.ID); g.Outcome != game.Unanswered {
		t.Errorf("outcome after Next = %v, want Unanswered", g.Outcome)
	}
}

func TestAnswer_WrongWaitsForNext(t *testing.T) {
	svc, st := newService(mkCard(1, ""), mkCard(2, ""))
	g, _ := svc.Start(ctx, "")
	cur := g.Current

	res, err := svc.Answer(ctx, g.ID, cur.Seq, wrongID(cur.Card))
	if err != nil {
		t.Fatal(err)
	}
	if res.Correct || res.CorrectAnswer.ID != correctID(cur.Card) || res.Reason != "R" {
		t.Errorf("result = %+v", res)
	}
	if w := st.weight(cur.Card.ID); w != 2 {
		t.Errorf("weight after wrong = %d, want 2", w)
	}
	assertAnswered(t, svc, g.ID, cur, game.Wrong)

	next, err := svc.Next(ctx, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	if next.Card.ID == cur.Card.ID || next.Seq != cur.Seq+1 {
		t.Errorf("next turn = %+v", next)
	}
}

func assertAnswered(t *testing.T, svc *game.Service, id string, turn game.Turn, want game.Outcome) {
	t.Helper()
	g, err := svc.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if g.Outcome != want || g.Current.Seq != turn.Seq {
		t.Errorf("outcome=%v seq=%d; want %v, %d", g.Outcome, g.Current.Seq, want, turn.Seq)
	}
}

func TestOutcome_Answered(t *testing.T) {
	for o, want := range map[game.Outcome]bool{game.Unanswered: false, game.Correct: true, game.Wrong: true} {
		if got := o.Answered(); got != want {
			t.Errorf("%v.Answered() = %v, want %v", o, got, want)
		}
	}
}

func TestAnswer_OnlyOncePerTurn(t *testing.T) {
	for _, tc := range []struct {
		name  string
		first func(card.Card) int64
	}{{"after correct", correctID}, {"after wrong", wrongID}} {
		t.Run(tc.name, func(t *testing.T) {
			svc, _ := newService(mkCard(1, ""), mkCard(2, ""))
			g, _ := svc.Start(ctx, "")
			if _, err := svc.Answer(ctx, g.ID, g.Current.Seq, tc.first(g.Current.Card)); err != nil {
				t.Fatal(err)
			}
			if _, err := svc.Answer(ctx, g.ID, g.Current.Seq, correctID(g.Current.Card)); !errors.Is(err, game.ErrStaleTurn) {
				t.Errorf("second answer err = %v, want ErrStaleTurn", err)
			}
		})
	}
}

// A one-card deck shows the same card again; the old seq must not count twice.
func TestAnswer_SingleCardOldSeqRejected(t *testing.T) {
	svc, _ := newService(mkCard(1, ""))
	g, _ := svc.Start(ctx, "")
	seq, ansID := g.Current.Seq, correctID(g.Current.Card)

	_, _ = svc.Answer(ctx, g.ID, seq, ansID)
	if _, err := svc.Next(ctx, g.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Answer(ctx, g.ID, seq, ansID); !errors.Is(err, game.ErrStaleTurn) {
		t.Errorf("old seq err = %v, want ErrStaleTurn", err)
	}
}

func TestNext_RejectedWhileUnanswered(t *testing.T) {
	svc, _ := newService(mkCard(1, ""), mkCard(2, ""))
	g, _ := svc.Start(ctx, "")
	if _, err := svc.Next(ctx, g.ID); !errors.Is(err, game.ErrStaleTurn) {
		t.Errorf("err = %v, want ErrStaleTurn", err)
	}
}

func TestAnswer_FromAnotherCard(t *testing.T) {
	svc, _ := newService(mkCard(1, ""), mkCard(2, ""))
	g, _ := svc.Start(ctx, "")
	other := mkCard(3, "") // answer IDs that belong to no card on screen

	if _, err := svc.Answer(ctx, g.ID, g.Current.Seq, correctID(other)); !errors.Is(err, game.ErrInvalidAnswer) {
		t.Errorf("err = %v, want ErrInvalidAnswer", err)
	}
}

func TestAnswer_StoreFailureKeepsTurn(t *testing.T) {
	svc, st := newService(mkCard(1, ""), mkCard(2, ""))
	g, _ := svc.Start(ctx, "")
	st.weightErr = errors.New("disk full")

	if _, err := svc.Answer(ctx, g.ID, g.Current.Seq, correctID(g.Current.Card)); err == nil {
		t.Fatal("want error")
	}
	// Nothing counted, so the user can retry the same answer.
	st.weightErr = nil
	if _, err := svc.Answer(ctx, g.ID, g.Current.Seq, correctID(g.Current.Card)); err != nil {
		t.Errorf("retry err = %v", err)
	}
}

func TestStop_Score(t *testing.T) {
	svc, _ := newService(mkCard(1, ""), mkCard(2, ""))
	g, _ := svc.Start(ctx, "")

	_, _ = svc.Answer(ctx, g.ID, g.Current.Seq, correctID(g.Current.Card))
	next, _ := svc.Next(ctx, g.ID)
	_, _ = svc.Answer(ctx, g.ID, next.Seq, wrongID(next.Card))

	score, err := svc.Stop(g.ID)
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := score.Percent(); !ok || p != 50 {
		t.Errorf("Percent = (%v, %v), want (50, true)", p, ok)
	}
	if _, err := svc.Get(g.ID); !errors.Is(err, game.ErrGameEnded) {
		t.Errorf("Get after stop err = %v, want ErrGameEnded", err)
	}
}

func TestStop_NothingAnswered(t *testing.T) {
	svc, _ := newService(mkCard(1, ""))
	g, _ := svc.Start(ctx, "")
	score, _ := svc.Stop(g.ID)
	if _, ok := score.Percent(); ok {
		t.Error("Percent ok = true with no answers, want false")
	}
}

// The score page is fetched with GET after Stop, so the score must outlive the game.
func TestScore_AvailableAfterStop(t *testing.T) {
	svc, _ := newService(mkCard(1, ""), mkCard(2, ""))
	g, _ := svc.Start(ctx, "")
	_, _ = svc.Answer(ctx, g.ID, g.Current.Seq, correctID(g.Current.Card))
	stopped, _ := svc.Stop(g.ID)

	for range 2 { // e.g. a page refresh: reading it again gives the same score
		got, err := svc.Score(g.ID)
		if err != nil || got != stopped {
			t.Fatalf("Score = (%+v, %v), want (%+v, nil)", got, err, stopped)
		}
	}
}

func TestScore_UnknownOrRunningGame(t *testing.T) {
	svc, _ := newService(mkCard(1, ""))
	g, _ := svc.Start(ctx, "")
	if _, err := svc.Score(g.ID); !errors.Is(err, game.ErrGameEnded) {
		t.Errorf("running game err = %v, want ErrGameEnded", err)
	}
	if _, err := svc.Score("nope"); !errors.Is(err, game.ErrGameEnded) {
		t.Errorf("unknown game err = %v, want ErrGameEnded", err)
	}
}

// Only the latest stopped game's score is kept: one user, so memory stays bounded.
func TestScore_OnlyLatestKept(t *testing.T) {
	svc, _ := newService(mkCard(1, ""))
	a, _ := svc.Start(ctx, "")
	_, _ = svc.Stop(a.ID)
	b, _ := svc.Start(ctx, "")
	_, _ = svc.Stop(b.ID)

	if _, err := svc.Score(a.ID); !errors.Is(err, game.ErrGameEnded) {
		t.Errorf("older score err = %v, want ErrGameEnded", err)
	}
	if _, err := svc.Score(b.ID); err != nil {
		t.Errorf("latest score err = %v", err)
	}
}

// Only one game runs at a time: starting another (e.g. in a second tab) ends the first.
func TestStart_EndsPreviousGame(t *testing.T) {
	svc, _ := newService(mkCard(1, ""), mkCard(2, ""))
	old, _ := svc.Start(ctx, "")
	cur, _ := svc.Start(ctx, "")

	if _, err := svc.Get(old.ID); !errors.Is(err, game.ErrGameEnded) {
		t.Errorf("Get old err = %v, want ErrGameEnded", err)
	}
	if _, err := svc.Answer(ctx, old.ID, old.Current.Seq, correctID(old.Current.Card)); !errors.Is(err, game.ErrGameEnded) {
		t.Errorf("Answer old err = %v, want ErrGameEnded", err)
	}
	if _, err := svc.Next(ctx, old.ID); !errors.Is(err, game.ErrGameEnded) {
		t.Errorf("Next old err = %v, want ErrGameEnded", err)
	}
	if _, err := svc.Stop(old.ID); !errors.Is(err, game.ErrGameEnded) {
		t.Errorf("Stop old err = %v, want ErrGameEnded", err)
	}
	if _, err := svc.Get(cur.ID); err != nil {
		t.Errorf("Get current err = %v", err)
	}
}

func TestEndCurrent(t *testing.T) {
	svc, _ := newService(mkCard(1, ""), mkCard(2, ""))
	g, _ := svc.Start(ctx, "")
	svc.EndCurrent()

	if _, err := svc.Answer(ctx, g.ID, g.Current.Seq, correctID(g.Current.Card)); !errors.Is(err, game.ErrGameEnded) {
		t.Errorf("Answer err = %v, want ErrGameEnded", err)
	}
	if _, err := svc.Next(ctx, g.ID); !errors.Is(err, game.ErrGameEnded) {
		t.Errorf("Next err = %v, want ErrGameEnded", err)
	}
	if _, err := svc.Stop(g.ID); !errors.Is(err, game.ErrGameEnded) {
		t.Errorf("Stop err = %v, want ErrGameEnded", err)
	}
}

func TestShuffle_Deterministic(t *testing.T) {
	a, _ := newService(mkCard(1, ""))
	b, _ := newService(mkCard(1, ""))
	ga, _ := a.Start(ctx, "")
	gb, _ := b.Start(ctx, "")
	for i := range ga.Current.Answers {
		if ga.Current.Answers[i].ID != gb.Current.Answers[i].ID {
			t.Fatal("same seed gave different answer order")
		}
	}
}
