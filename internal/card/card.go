// Package card holds the flashcard types shared by every other package, plus the
// pure weighting rule. It does no I/O.
package card

// Weight bounds. The cap stops one card crowding out the rest; the floor keeps every
// card pickable.
const (
	MinWeight = 1
	MaxWeight = 10
)

// Card is a persisted question with its four answers.
type Card struct {
	ID       int64
	Question string
	Category string
	Reason   string
	Weight   int
	Answers  [4]Answer
}

// Answer has a stable ID so the browser submits the ID, never an on-screen position.
type Answer struct {
	ID      int64
	Text    string
	Correct bool
}

// NewCard is a validated card from an upload, before the database assigns IDs.
type NewCard struct {
	Question     string
	Category     string
	Reason       string
	Answers      [4]string
	CorrectIndex int // 0..3
}

// NextWeight is the single source of truth for weighting: a wrong answer adds 1,
// a right answer subtracts 1, and the result stays within [MinWeight, MaxWeight].
func NextWeight(current int, correct bool) int {
	next := current + 1
	if correct {
		next = current - 1
	}
	return min(max(next, MinWeight), MaxWeight)
}

// CorrectAnswer returns the answer marked correct. A valid card always has exactly one.
func (c Card) CorrectAnswer() Answer {
	for _, a := range c.Answers {
		if a.Correct {
			return a
		}
	}
	return Answer{}
}

// Answer finds one of this card's answers by ID.
func (c Card) Answer(id int64) (Answer, bool) {
	for _, a := range c.Answers {
		if a.ID == id {
			return a, true
		}
	}
	return Answer{}, false
}
