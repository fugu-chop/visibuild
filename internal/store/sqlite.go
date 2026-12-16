// Package store persists cards in SQLite.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	_ "modernc.org/sqlite" // registers the pure-Go "sqlite" driver, so the binary needs no cgo

	"visibuild/internal/card"
)

const schema = `
CREATE TABLE IF NOT EXISTS cards (
	id       INTEGER PRIMARY KEY,
	question TEXT NOT NULL,
	category TEXT NOT NULL,
	reason   TEXT NOT NULL,
	weight   INTEGER NOT NULL DEFAULT 1 CHECK (weight BETWEEN 1 AND 10),
	UNIQUE (category, question)
);
CREATE TABLE IF NOT EXISTS answers (
	id       INTEGER PRIMARY KEY,
	card_id  INTEGER NOT NULL REFERENCES cards(id) ON DELETE CASCADE,
	position INTEGER NOT NULL,
	text     TEXT NOT NULL,
	correct  INTEGER NOT NULL
);`

// SQLite is the card store.
type SQLite struct {
	db *sql.DB
}

// Open connects to the database file at path and creates the schema if needed.
func Open(ctx context.Context, path string) (*SQLite, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, fmt.Errorf("store.Open path=%s: %w", path, err)
	}
	// One connection: SQLite allows a single writer, and this app has a single user.
	// It also stops "database is locked" errors between concurrent requests.
	db.SetMaxOpenConns(1)

	if _, err := db.ExecContext(ctx, schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("store.Open create schema: %w", err)
	}
	return &SQLite{db: db}, nil
}

func (s *SQLite) Close() error { return s.db.Close() }

// ReplaceAll deletes every card and inserts cards in one transaction. If anything
// fails the transaction rolls back and the existing cards stay as they were.
func (s *SQLite) ReplaceAll(ctx context.Context, cards []card.NewCard) (err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store.ReplaceAll begin: %w", err)
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, rollback(tx))
		}
	}()

	// answers go with their cards via ON DELETE CASCADE.
	if _, err = tx.ExecContext(ctx, `DELETE FROM cards`); err != nil {
		return fmt.Errorf("store.ReplaceAll delete: %w", err)
	}

	cardStmt, err := tx.PrepareContext(ctx,
		`INSERT INTO cards (question, category, reason) VALUES (?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("store.ReplaceAll prepare card insert: %w", err)
	}
	defer func() { _ = cardStmt.Close() }()
	ansStmt, err := tx.PrepareContext(ctx,
		`INSERT INTO answers (card_id, position, text, correct) VALUES (?, ?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("store.ReplaceAll prepare answer insert: %w", err)
	}
	defer func() { _ = ansStmt.Close() }()

	for i, c := range cards {
		res, err := cardStmt.ExecContext(ctx, c.Question, c.Category, c.Reason)
		if err != nil {
			return fmt.Errorf("store.ReplaceAll insert card index=%d question=%q: %w", i, c.Question, err)
		}
		cardID, err := res.LastInsertId()
		if err != nil {
			return fmt.Errorf("store.ReplaceAll card id index=%d: %w", i, err)
		}
		for pos, text := range c.Answers {
			if _, err := ansStmt.ExecContext(ctx, cardID, pos, text, pos == c.CorrectIndex); err != nil {
				return fmt.Errorf("store.ReplaceAll insert answer card=%d pos=%d: %w", cardID, pos, err)
			}
		}
	}

	if err = tx.Commit(); err != nil {
		return fmt.Errorf("store.ReplaceAll commit: %w", err)
	}
	return nil
}

func rollback(tx *sql.Tx) error {
	if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
		return fmt.Errorf("store rollback: %w", err)
	}
	return nil
}

// Categories returns the distinct category names, sorted.
func (s *SQLite) Categories(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT category FROM cards ORDER BY category`)
	if err != nil {
		return nil, fmt.Errorf("store.Categories: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var cats []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, fmt.Errorf("store.Categories scan: %w", err)
		}
		cats = append(cats, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store.Categories rows: %w", err)
	}
	return cats, nil
}

// Cards returns the cards in category with their answers. An empty category means all.
func (s *SQLite) Cards(ctx context.Context, category string) ([]card.Card, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT c.id, c.question, c.category, c.reason, c.weight, a.id, a.position, a.text, a.correct
		FROM cards c JOIN answers a ON a.card_id = c.id
		WHERE ? = '' OR c.category = ?
		ORDER BY c.id, a.position`, category, category)
	if err != nil {
		return nil, fmt.Errorf("store.Cards category=%q: %w", category, err)
	}
	defer func() { _ = rows.Close() }()

	// One row per answer: start a new card whenever the card id changes.
	var cards []card.Card
	for rows.Next() {
		var (
			c   card.Card
			a   card.Answer
			pos int
		)
		if err := rows.Scan(&c.ID, &c.Question, &c.Category, &c.Reason, &c.Weight,
			&a.ID, &pos, &a.Text, &a.Correct); err != nil {
			return nil, fmt.Errorf("store.Cards scan: %w", err)
		}
		if pos < 0 || pos >= len(c.Answers) {
			return nil, fmt.Errorf("store.Cards card=%d: answer position %d out of range", c.ID, pos)
		}
		if n := len(cards); n == 0 || cards[n-1].ID != c.ID {
			cards = append(cards, c)
		}
		cards[len(cards)-1].Answers[pos] = a
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store.Cards rows: %w", err)
	}
	return cards, nil
}

// SetWeight stores a card's weight. The game computes the value with card.NextWeight;
// the CHECK constraint is a backstop.
func (s *SQLite) SetWeight(ctx context.Context, cardID int64, weight int) error {
	res, err := s.db.ExecContext(ctx, `UPDATE cards SET weight = ? WHERE id = ?`, weight, cardID)
	if err != nil {
		return fmt.Errorf("store.SetWeight card=%d weight=%d: %w", cardID, weight, err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("store.SetWeight card=%d rows affected: %w", cardID, err)
	} else if n == 0 {
		return fmt.Errorf("store.SetWeight card=%d: no such card", cardID)
	}
	return nil
}
