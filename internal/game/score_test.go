package game_test

import (
	"testing"

	"visibuild/internal/game"
)

// 100% must mean every answer was right, and 0% that none were; partial scores
// round normally but stay within 1..99.
func TestScorePercent(t *testing.T) {
	tests := []struct {
		correct, answered int
		want              int
	}{
		{2, 3, 67},      // ordinary rounding
		{1, 3, 33},      //
		{1, 2, 50},      //
		{200, 200, 100}, // all right
		{0, 5, 0},       // none right
		{199, 200, 99},  // would round to 100
		{1, 201, 1},     // would round to 0
	}
	for _, tt := range tests {
		got, ok := game.Score{Correct: tt.correct, Answered: tt.answered}.Percent()
		if !ok || got != tt.want {
			t.Errorf("Percent(%d of %d) = (%d, %v), want (%d, true)", tt.correct, tt.answered, got, ok, tt.want)
		}
	}
}

func TestScorePercent_NothingAnswered(t *testing.T) {
	if _, ok := (game.Score{}).Percent(); ok {
		t.Error("ok = true with nothing answered, want false")
	}
}
