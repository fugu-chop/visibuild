package game_test

import (
	"context"
	"errors"
	"testing"

	"visibuild/internal/card"
	"visibuild/internal/game"
)

// fakeStore is an in-memory game.CardStore.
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

// mkCard builds a card whose answer IDs are id*10+1..4, with answer 2 correct.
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
	if g.ID == "" || g.Phase != game.AwaitingAnswer || g.Current.Card.ID != 2 || len(g.Current.Answers) != 4 {
		t.Errorf("game = %+v", g)
	}
}

func TestAnswer_Correct(t *testing.T) {
	svc, st := newService(mkCard(1, ""), mkCard(2, ""))
	st.cards[0].Weight, st.cards[1].Weight = 3, 3
	g, _ := svc.Start(ctx, "")
	cur := g.Current

	res, err := svc.Answer(ctx, g.ID, cur.Seq, correctID(cur.Card))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Correct || res.Next == nil {
		t.Fatalf("result = %+v, want correct with next turn", res)
	}
	if res.Next.Card.ID == cur.Card.ID {
		t.Error("next question repeats the previous one")
	}
	if res.Next.Seq != cur.Seq+1 {
		t.Errorf("next seq = %d, want %d", res.Next.Seq, cur.Seq+1)
	}
	if w := st.weight(cur.Card.ID); w != 2 {
		t.Errorf("weight after correct = %d, want 2", w)
	}
}

func TestAnswer_WrongThenNext(t *testing.T) {
	svc, st := newService(mkCard(1, ""), mkCard(2, ""))
	g, _ := svc.Start(ctx, "")
	cur := g.Current

	res, err := svc.Answer(ctx, g.ID, cur.Seq, wrongID(cur.Card))
	if err != nil {
		t.Fatal(err)
	}
	if res.Correct || res.Next != nil || res.CorrectAnswer.ID != correctID(cur.Card) || res.Reason != "R" {
		t.Errorf("result = %+v", res)
	}
	if w := st.weight(cur.Card.ID); w != 2 {
		t.Errorf("weight after wrong = %d, want 2", w)
	}
	if g, _ := svc.Get(g.ID); g.Phase != game.Reviewing {
		t.Errorf("phase = %v, want Reviewing", g.Phase)
	}

	next, err := svc.Next(ctx, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	if next.Card.ID == cur.Card.ID || next.Seq != cur.Seq+1 {
		t.Errorf("next turn = %+v", next)
	}
}

func TestAnswer_OnlyOncePerTurn(t *testing.T) {
	svc, _ := newService(mkCard(1, "")) // single card: the same card comes back
	g, _ := svc.Start(ctx, "")
	seq, ansID := g.Current.Seq, correctID(g.Current.Card)

	if _, err := svc.Answer(ctx, g.ID, seq, ansID); err != nil {
		t.Fatal(err)
	}
	// Same card is on screen again, but the old seq must not count twice.
	if _, err := svc.Answer(ctx, g.ID, seq, ansID); !errors.Is(err, game.ErrStaleTurn) {
		t.Errorf("resubmit err = %v, want ErrStaleTurn", err)
	}
}

func TestAnswer_RejectedWhileReviewing(t *testing.T) {
	svc, _ := newService(mkCard(1, ""), mkCard(2, ""))
	g, _ := svc.Start(ctx, "")
	_, _ = svc.Answer(ctx, g.ID, g.Current.Seq, wrongID(g.Current.Card))

	if _, err := svc.Answer(ctx, g.ID, g.Current.Seq, correctID(g.Current.Card)); !errors.Is(err, game.ErrStaleTurn) {
		t.Errorf("err = %v, want ErrStaleTurn", err)
	}
}

func TestNext_RejectedWhileAwaitingAnswer(t *testing.T) {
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

	res, _ := svc.Answer(ctx, g.ID, g.Current.Seq, correctID(g.Current.Card)) // right
	_, _ = svc.Answer(ctx, g.ID, res.Next.Seq, wrongID(res.Next.Card))        // wrong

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

func TestEndAll(t *testing.T) {
	svc, _ := newService(mkCard(1, ""), mkCard(2, ""))
	g, _ := svc.Start(ctx, "")
	svc.EndAll()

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
