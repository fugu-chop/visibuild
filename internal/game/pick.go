package game

import "visibuild/internal/card"

// Random is injected so tests can pass a fixed seed and get the same sequence every
// run. *math/rand/v2.Rand satisfies it.
type Random interface {
	IntN(n int) int
	Shuffle(n int, swap func(i, j int))
}

// Pick excludes lastID so a question never shows twice in a row, unless it is the
// only card.
func Pick(rnd Random, cards []card.Card, lastID int64) (card.Card, error) {
	if len(cards) == 0 {
		return card.Card{}, ErrNoCards
	}
	if len(cards) == 1 {
		return cards[0], nil
	}

	candidates := make([]card.Card, 0, len(cards))
	total := 0
	for _, c := range cards {
		if c.ID == lastID {
			continue
		}
		candidates = append(candidates, c)
		total += c.Weight
	}

	// Walk the cumulative weights: a card with weight 3 owns 3 slots of [0, total).
	r := rnd.IntN(total)
	for _, c := range candidates {
		r -= c.Weight
		if r < 0 {
			return c, nil
		}
	}
	return candidates[len(candidates)-1], nil // unreachable while weights are >= 1
}
