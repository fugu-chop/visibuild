// Package csvimport checks the whole file and reports every problem, so the caller
// can save all-or-nothing.
package csvimport

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"visibuild/internal/card"
)

var expectedHeader = []string{
	"question", "category", "answer_1", "answer_2", "answer_3", "answer_4", "correct", "reason",
}

// RowError.Row uses spreadsheet numbering, to match what the user sees: the header is
// row 1, the first question row 2. Row 0 means the problem is with the file as a whole.
type RowError struct {
	Row int
	Msg string
}

// ValidationError carries every problem, so the UI can list them all at once.
type ValidationError struct {
	Errors []RowError
}

func (e *ValidationError) Error() string {
	return fmt.Sprintf("csv has %d invalid row(s)", len(e.Errors))
}

// utf8BOM is what Excel's "CSV UTF-8" export puts at the start of the file.
var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

func Parse(r io.Reader) ([]card.NewCard, error) {
	cr := csv.NewReader(skipBOM(r))
	// Let wrong field counts through so they become row errors instead of aborting the read.
	cr.FieldsPerRecord = -1

	head, err := cr.Read()
	if err != nil || !slices.Equal(trimAll(head), expectedHeader) {
		return nil, &ValidationError{Errors: []RowError{{
			Row: 1, Msg: "header must be: " + strings.Join(expectedHeader, ","),
		}}}
	}

	var (
		cards    []card.NewCard
		errs     []RowError
		firstRow = map[[2]string]int{}
	)
	for row := 2; ; row++ {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			// Malformed CSV (e.g. a stray quote): the reader can't resync, so stop here.
			errs = append(errs, RowError{Row: row, Msg: fmt.Sprintf("unreadable CSV: %v", err)})
			break
		}

		c, msg := parseRow(trimAll(rec))
		if msg != "" {
			errs = append(errs, RowError{Row: row, Msg: msg})
			continue
		}
		key := [2]string{c.Category, c.Question}
		if first, dup := firstRow[key]; dup {
			errs = append(errs, RowError{Row: row, Msg: fmt.Sprintf(
				"duplicate question %q in category %q (first on row %d)", c.Question, c.Category, first)})
			continue
		}
		firstRow[key] = row
		cards = append(cards, c)
	}

	if len(errs) > 0 {
		return nil, &ValidationError{Errors: errs}
	}
	if len(cards) == 0 {
		return nil, &ValidationError{Errors: []RowError{{Row: 0, Msg: "file has no questions"}}}
	}
	return cards, nil
}

// parseRow expects trimmed fields. It returns a message, not an error, because every
// failure here is user input, not a program fault.
func parseRow(rec []string) (card.NewCard, string) {
	if len(rec) != len(expectedHeader) {
		return card.NewCard{}, fmt.Sprintf("expected %d fields, got %d", len(expectedHeader), len(rec))
	}

	var blank []string
	for i, f := range rec {
		if f == "" {
			blank = append(blank, expectedHeader[i])
		}
	}
	if len(blank) > 0 {
		return card.NewCard{}, "empty field(s): " + strings.Join(blank, ", ")
	}

	correct, err := strconv.Atoi(rec[6])
	if err != nil || correct < 1 || correct > 4 {
		return card.NewCard{}, fmt.Sprintf("correct must be a number from 1 to 4, got %q", rec[6])
	}

	answers := [4]string(rec[2:6])
	for i := range answers {
		if slices.Contains(answers[i+1:], answers[i]) {
			return card.NewCard{}, fmt.Sprintf("the four answers must be different (%q repeats)", answers[i])
		}
	}

	return card.NewCard{
		Question:     rec[0],
		Category:     rec[1],
		Answers:      answers,
		CorrectIndex: correct - 1,
		Reason:       rec[7],
	}, ""
}

// skipBOM works on the raw bytes, before the CSV reader: a BOM followed by a quoted
// header ("question",...) would otherwise fail as a bare quote, not as a bad header.
func skipBOM(r io.Reader) io.Reader {
	br := bufio.NewReader(r)
	if b, _ := br.Peek(len(utf8BOM)); bytes.Equal(b, utf8BOM) {
		_, _ = br.Discard(len(utf8BOM))
	}
	return br
}

func trimAll(fields []string) []string {
	out := make([]string, len(fields))
	for i, f := range fields {
		out[i] = strings.TrimSpace(f)
	}
	return out
}
