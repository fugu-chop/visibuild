package csvimport_test

import (
	"errors"
	"strings"
	"testing"

	"visibuild/internal/card"
	"visibuild/internal/csvimport"
)

const header = "question,category,answer_1,answer_2,answer_3,answer_4,correct,reason\n"

func TestParse_Valid(t *testing.T) {
	in := header + "What is 2+2?,Maths,3,4,5,22,2,Two plus two equals four.\n" +
		"  Capital of France? , Geo ,Paris,Lyon,Nice,Lille,1,It is.\n"

	got, err := csvimport.Parse(strings.NewReader(in))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []card.NewCard{
		{Question: "What is 2+2?", Category: "Maths", Reason: "Two plus two equals four.",
			Answers: [4]string{"3", "4", "5", "22"}, CorrectIndex: 1},
		{Question: "Capital of France?", Category: "Geo", Reason: "It is.",
			Answers: [4]string{"Paris", "Lyon", "Nice", "Lille"}, CorrectIndex: 0},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d cards, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("card %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestParse_Errors(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		wantRow int
		wantMsg string
	}{
		{"empty file", "", 1, "header"},
		{"wrong header", "q,c,a,b,c,d,e,f\n", 1, "header"},
		{"header only", header, 0, "no questions"},
		{"too few fields", header + "Q,C,1,2,3,4,1\n", 2, "8 fields"},
		{"blank field", header + "Q,C,1,  ,3,4,1,R\n", 2, "answer_2"},
		{"correct not a number", header + "Q,C,1,2,3,4,x,R\n", 2, "correct"},
		{"correct out of range", header + "Q,C,1,2,3,4,5,R\n", 2, "correct"},
		{"duplicate answers", header + "Q,C,1,2,2 ,4,1,R\n", 2, "different"},
		{"duplicate question in category", header + "Q,C,1,2,3,4,1,R\nQ,C,5,6,7,8,1,R\n", 3, "duplicate"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := csvimport.Parse(strings.NewReader(tt.in))
			var ve *csvimport.ValidationError
			if !errors.As(err, &ve) {
				t.Fatalf("err = %v, want *ValidationError", err)
			}
			if len(ve.Errors) != 1 {
				t.Fatalf("got %d errors %+v, want 1", len(ve.Errors), ve.Errors)
			}
			e := ve.Errors[0]
			if e.Row != tt.wantRow || !strings.Contains(e.Msg, tt.wantMsg) {
				t.Errorf("error = %+v, want row %d containing %q", e, tt.wantRow, tt.wantMsg)
			}
		})
	}
}

func TestParse_SameQuestionDifferentCategoryAllowed(t *testing.T) {
	in := header + "Q,A,1,2,3,4,1,R\nQ,B,1,2,3,4,1,R\n"
	if _, err := csvimport.Parse(strings.NewReader(in)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// Excel's "CSV UTF-8" export starts the file with a byte order mark.
func TestParse_LeadingBOMIgnored(t *testing.T) {
	tests := map[string]string{
		"plain header":  header,
		"quoted header": `"question",category,answer_1,answer_2,answer_3,answer_4,correct,reason` + "\n",
	}
	for name, h := range tests {
		t.Run(name, func(t *testing.T) {
			in := "\uFEFF" + h + "Q,C,1,2,3,4,1,R\n"
			got, err := csvimport.Parse(strings.NewReader(in))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(got) != 1 || got[0].Question != "Q" {
				t.Errorf("got %+v, want one card with question %q", got, "Q")
			}
		})
	}
}

// Every failing row is reported, not just the first.
func TestParse_CollectsAllErrors(t *testing.T) {
	in := header +
		"Q1,C,1,2,3,4,1,R\n" + // row 2 ok
		"Q2,C,1,2,3,4,9,R\n" + // row 3 bad correct
		"Q3,C,1,1,3,4,1,R\n" + // row 4 duplicate answers
		",C,1,2,3,4,1,R\n" // row 5 blank question

	_, err := csvimport.Parse(strings.NewReader(in))
	var ve *csvimport.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("err = %v, want *ValidationError", err)
	}
	var rows []int
	for _, e := range ve.Errors {
		rows = append(rows, e.Row)
	}
	if want := []int{3, 4, 5}; !equal(rows, want) {
		t.Errorf("error rows = %v, want %v", rows, want)
	}
}

func equal(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
