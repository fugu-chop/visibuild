package upload_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"visibuild/internal/card"
	"visibuild/internal/csvimport"
	"visibuild/internal/upload"
)

type fakeReplacer struct {
	got []card.NewCard
	err error
}

func (f *fakeReplacer) ReplaceAll(_ context.Context, cs []card.NewCard) error {
	f.got = cs
	return f.err
}

type fakeEnder struct{ called bool }

func (f *fakeEnder) EndCurrent() { f.called = true }

const valid = "question,category,answer_1,answer_2,answer_3,answer_4,correct,reason\n" +
	"What is 2+2?,Maths,3,4,5,22,2,Two plus two equals four.\n"

func TestUpload_Success(t *testing.T) {
	st, games := &fakeReplacer{}, &fakeEnder{}
	if err := upload.NewService(st, games).Upload(context.Background(), strings.NewReader(valid)); err != nil {
		t.Fatal(err)
	}
	if len(st.got) != 1 || !games.called {
		t.Errorf("saved %d cards, ended games = %v; want 1, true", len(st.got), games.called)
	}
}

func TestUpload_InvalidFileSavesNothing(t *testing.T) {
	st, games := &fakeReplacer{}, &fakeEnder{}
	err := upload.NewService(st, games).Upload(context.Background(), strings.NewReader("bad"))

	var ve *csvimport.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("err = %v, want *ValidationError", err)
	}
	if st.got != nil || games.called {
		t.Error("invalid file must not save or end games")
	}
}

func TestUpload_StoreFailureKeepsGames(t *testing.T) {
	st, games := &fakeReplacer{err: errors.New("disk full")}, &fakeEnder{}
	if err := upload.NewService(st, games).Upload(context.Background(), strings.NewReader(valid)); err == nil {
		t.Fatal("want error")
	}
	// Old data is still there, so the game in progress can carry on.
	if games.called {
		t.Error("failed save must not end games")
	}
}
