package card_test

import (
	"testing"

	"visibuild/internal/card"
)

func TestNextWeight(t *testing.T) {
	tests := []struct {
		name    string
		current int
		correct bool
		want    int
	}{
		{"wrong raises weight", 1, false, 2},
		{"right lowers weight", 5, true, 4},
		{"never below min", card.MinWeight, true, card.MinWeight},
		{"never above max", card.MaxWeight, false, card.MaxWeight},
		// Out-of-range input is clamped too, so a bad stored value self-heals.
		{"clamps out-of-range low", 0, false, card.MinWeight},
		{"clamps out-of-range high", 15, true, card.MaxWeight},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := card.NextWeight(tt.current, tt.correct); got != tt.want {
				t.Errorf("NextWeight(%d, %v) = %d, want %d", tt.current, tt.correct, got, tt.want)
			}
		})
	}
}

func TestCorrectAnswer(t *testing.T) {
	c := card.Card{Answers: [4]card.Answer{
		{ID: 1, Text: "3"}, {ID: 2, Text: "4", Correct: true}, {ID: 3, Text: "5"}, {ID: 4, Text: "22"},
	}}
	if got := c.CorrectAnswer(); got.ID != 2 {
		t.Errorf("CorrectAnswer().ID = %d, want 2", got.ID)
	}
}

func TestHasAnswer(t *testing.T) {
	c := card.Card{Answers: [4]card.Answer{{ID: 1}, {ID: 2, Correct: true}, {ID: 3}, {ID: 4}}}
	if _, ok := c.Answer(3); !ok {
		t.Error("Answer(3) not found, want found")
	}
	if _, ok := c.Answer(99); ok {
		t.Error("Answer(99) found, want not found")
	}
}
