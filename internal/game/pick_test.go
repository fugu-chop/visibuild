package game_test

import (
	"errors"
	"math/rand/v2"
	"testing"

	"visibuild/internal/card"
	"visibuild/internal/game"
)

func seeded() *rand.Rand { return rand.New(rand.NewPCG(1, 2)) }

func cards(weights ...int) []card.Card {
	out := make([]card.Card, len(weights))
	for i, w := range weights {
		out[i] = card.Card{ID: int64(i + 1), Weight: w}
	}
	return out
}

func TestPick_NoCards(t *testing.T) {
	if _, err := game.Pick(seeded(), nil, 0); !errors.Is(err, game.ErrNoCards) {
		t.Fatalf("err = %v, want ErrNoCards", err)
	}
}

func TestPick_SingleCardRepeats(t *testing.T) {
	got, err := game.Pick(seeded(), cards(1), 1)
	if err != nil || got.ID != 1 {
		t.Fatalf("Pick = (%d, %v), want (1, nil)", got.ID, err)
	}
}

func TestPick_NeverRepeatsLast(t *testing.T) {
	rnd := seeded()
	cs := cards(1, 10) // last card heavily weighted: exclusion must still win
	for range 1000 {
		got, err := game.Pick(rnd, cs, 2)
		if err != nil {
			t.Fatal(err)
		}
		if got.ID == 2 {
			t.Fatal("picked last-shown card")
		}
	}
}

func TestPick_Deterministic(t *testing.T) {
	cs := cards(1, 2, 3, 4)
	a, b := seeded(), seeded()
	for range 50 {
		x, _ := game.Pick(a, cs, 0)
		y, _ := game.Pick(b, cs, 0)
		if x.ID != y.ID {
			t.Fatal("same seed gave different picks")
		}
	}
}

func TestPick_RespectsWeights(t *testing.T) {
	rnd := seeded()
	cs := cards(1, 9)
	counts := map[int64]int{}
	const n = 10000
	for range n {
		c, _ := game.Pick(rnd, cs, 0)
		counts[c.ID]++
	}
	// Expect ~10% vs ~90%. Wide tolerance: checks behaviour, not the RNG.
	if share := float64(counts[2]) / n; share < 0.85 || share > 0.95 {
		t.Errorf("weight-9 card share = %.3f, want ~0.90", share)
	}
}
