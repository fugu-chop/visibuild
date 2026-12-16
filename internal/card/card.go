// Package card does no I/O, so every other package can share its types and the
// weighting rule can be tested without fakes.
package card

// The cap stops one card crowding out the rest; the floor keeps every card pickable.
const (
	MinWeight = 1
	MaxWeight = 10
)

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
	CorrectIndex int // 0-based, unlike the CSV's 1-based correct column
}

// NextWeight is the only place the weighting rule lives; the database's CHECK
// constraint is just a backstop.
func NextWeight(current int, correct bool) int {
	next := current + 1
	if correct {
		next = current - 1
	}
	return min(max(next, MinWeight), MaxWeight)
}

// CorrectAnswer can't fail in practice: a valid card always has exactly one.
func (c Card) CorrectAnswer() Answer {
	for _, a := range c.Answers {
		if a.Correct {
			return a
		}
	}
	return Answer{}
}

func (c Card) Answer(id int64) (Answer, bool) {
	for _, a := range c.Answers {
		if a.ID == id {
			return a, true
		}
	}
	return Answer{}, false
}
