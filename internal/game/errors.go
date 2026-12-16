package game

import "errors"

var (
	ErrNoCards       = errors.New("no cards to play")
	ErrGameEnded     = errors.New("game has ended")
	ErrStaleTurn     = errors.New("answer is not for the question on screen")
	ErrInvalidAnswer = errors.New("answer does not belong to the current question")
)
