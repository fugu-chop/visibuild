package store_test

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"visibuild/internal/card"
	"visibuild/internal/store"
)

func open(t *testing.T) *store.SQLite {
	t.Helper()
	s, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func newCard(q, cat string) card.NewCard {
	return card.NewCard{Question: q, Category: cat, Reason: "because",
		Answers: [4]string{"a", "b", "c", "d"}, CorrectIndex: 2}
}

func TestReplaceAll_StoresCardsWithAnswersAndDefaultWeight(t *testing.T) {
	ctx := context.Background()
	s := open(t)

	if err := s.ReplaceAll(ctx, []card.NewCard{newCard("Q1", "Maths")}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Cards(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d cards, want 1", len(got))
	}
	c := got[0]
	if c.Question != "Q1" || c.Category != "Maths" || c.Reason != "because" || c.Weight != card.MinWeight {
		t.Errorf("card = %+v", c)
	}
	// Answers come back in file order with the right one flagged.
	for i, a := range c.Answers {
		if a.Text != []string{"a", "b", "c", "d"}[i] || a.Correct != (i == 2) || a.ID == 0 {
			t.Errorf("answer %d = %+v", i, a)
		}
	}
}

func TestReplaceAll_WipesOldDataAndResetsWeights(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	_ = s.ReplaceAll(ctx, []card.NewCard{newCard("Old", "X")})
	old, _ := s.Cards(ctx, "")
	_ = s.SetWeight(ctx, old[0].ID, 7)

	if err := s.ReplaceAll(ctx, []card.NewCard{newCard("Old", "X"), newCard("New", "Y")}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Cards(ctx, "")
	if len(got) != 2 {
		t.Fatalf("got %d cards, want 2", len(got))
	}
	for _, c := range got {
		if c.Weight != card.MinWeight {
			t.Errorf("%q weight = %d, want reset to %d", c.Question, c.Weight, card.MinWeight)
		}
	}
}

func TestReplaceAll_FailureLeavesExistingData(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	_ = s.ReplaceAll(ctx, []card.NewCard{newCard("Keep", "X")})

	// Duplicate (category, question) violates the UNIQUE constraint partway through the tx.
	err := s.ReplaceAll(ctx, []card.NewCard{newCard("Dup", "Y"), newCard("Dup", "Y")})
	if err == nil {
		t.Fatal("expected error from duplicate insert")
	}
	got, _ := s.Cards(ctx, "")
	if len(got) != 1 || got[0].Question != "Keep" {
		t.Errorf("cards after failed replace = %+v, want only Keep", got)
	}
}

func TestCategoriesAndFilter(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	_ = s.ReplaceAll(ctx, []card.NewCard{newCard("1", "Maths"), newCard("2", "Geo"), newCard("3", "Maths")})

	cats, err := s.Categories(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"Geo", "Maths"}; !slices.Equal(cats, want) {
		t.Errorf("Categories = %v, want %v", cats, want)
	}
	maths, _ := s.Cards(ctx, "Maths")
	if len(maths) != 2 {
		t.Errorf("Maths cards = %d, want 2", len(maths))
	}
}

func TestSetWeight(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	_ = s.ReplaceAll(ctx, []card.NewCard{newCard("Q", "C")})
	cs, _ := s.Cards(ctx, "")

	if err := s.SetWeight(ctx, cs[0].ID, 4); err != nil {
		t.Fatal(err)
	}
	cs, _ = s.Cards(ctx, "")
	if cs[0].Weight != 4 {
		t.Errorf("weight = %d, want 4", cs[0].Weight)
	}
	if err := s.SetWeight(ctx, 999, 4); err == nil {
		t.Error("SetWeight on missing card: want error")
	}
}
