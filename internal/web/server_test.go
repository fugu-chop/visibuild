package web_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"visibuild/internal/card"
	"visibuild/internal/csvimport"
	"visibuild/internal/game"
	"visibuild/internal/web"
)

// fakeGames returns canned values; each test sets only what it needs.
type fakeGames struct {
	game    game.Game
	result  game.Result
	turn    game.Turn
	score   game.Score
	err     error
	gotSeq  int
	gotAnsr int64
}

func (f *fakeGames) Start(context.Context, string) (game.Game, error) { return f.game, f.err }
func (f *fakeGames) Get(string) (game.Game, error)                    { return f.game, f.err }
func (f *fakeGames) Next(context.Context, string) (game.Turn, error)  { return f.turn, f.err }
func (f *fakeGames) Stop(string) (game.Score, error)                  { return f.score, f.err }
func (f *fakeGames) Score(string) (game.Score, error)                 { return f.score, f.err }
func (f *fakeGames) Answer(_ context.Context, _ string, seq int, ans int64) (game.Result, error) {
	f.gotSeq, f.gotAnsr = seq, ans
	return f.result, f.err
}

type fakeUploader struct{ err error }

func (f fakeUploader) Upload(context.Context, io.Reader) error { return f.err }

type fakeCats []string

func (f fakeCats) Categories(context.Context) ([]string, error) { return f, nil }

func newServer(g *fakeGames, u fakeUploader, cats fakeCats) http.Handler {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	return web.NewServer(g, u, cats, log).Routes()
}

func do(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func form(target string, vals url.Values, htmx bool) *http.Request {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(vals.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if htmx {
		req.Header.Set("HX-Request", "true")
	}
	return req
}

func assertContains(t *testing.T, rec *httptest.ResponseRecorder, wantCode int, wants ...string) {
	t.Helper()
	if rec.Code != wantCode {
		t.Errorf("status = %d, want %d", rec.Code, wantCode)
	}
	for _, w := range wants {
		if !strings.Contains(rec.Body.String(), w) {
			t.Errorf("body missing %q:\n%s", w, rec.Body.String())
		}
	}
}

func sampleTurn() game.Turn {
	c := card.Card{ID: 1, Question: "What is 2+2?", Category: "Maths", Reason: "Two plus two equals four."}
	c.Answers = [4]card.Answer{{ID: 11, Text: "3"}, {ID: 12, Text: "4", Correct: true}, {ID: 13, Text: "5"}, {ID: 14, Text: "22"}}
	return game.Turn{Seq: 7, Card: c, Answers: c.Answers[:]}
}

func TestHome_ListsCategoriesAndAll(t *testing.T) {
	rec := do(newServer(&fakeGames{}, fakeUploader{}, fakeCats{"Geo", "Maths"}),
		httptest.NewRequest(http.MethodGet, "/", nil))
	assertContains(t, rec, http.StatusOK, "All categories", ">Geo<", ">Maths<")
}

func TestHome_NothingUploaded(t *testing.T) {
	rec := do(newServer(&fakeGames{}, fakeUploader{}, nil), httptest.NewRequest(http.MethodGet, "/", nil))
	assertContains(t, rec, http.StatusOK, "No questions", "Upload a question file to start")
	assertSingleUploadLink(t, rec)
}

// The message already links to /upload, so the nav link is redundant and hidden.
func assertSingleUploadLink(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	body := rec.Body.String()
	if n := strings.Count(body, `href="/upload"`); n != 1 {
		t.Errorf(`links to /upload = %d, want 1`, n)
	}
	if strings.Contains(body, "Upload questions") {
		t.Error(`nav "Upload questions" shown alongside the message's upload link`)
	}
}

func TestNav_ShowsUploadLinkOnOtherPages(t *testing.T) {
	rec := do(newServer(&fakeGames{}, fakeUploader{}, fakeCats{"Maths"}), httptest.NewRequest(http.MethodGet, "/", nil))
	assertContains(t, rec, http.StatusOK, `<a href="/upload">Upload questions</a>`)
}

func TestNav_HasNoPlayLink(t *testing.T) {
	rec := do(newServer(&fakeGames{}, fakeUploader{}, fakeCats{"Maths"}), httptest.NewRequest(http.MethodGet, "/", nil))
	if strings.Contains(rec.Body.String(), ">Play</a>") {
		t.Error("nav still has a Play link")
	}
}

// With its only link hidden, the nav is left out rather than rendered empty.
func TestNav_OmittedWhenNothingUploaded(t *testing.T) {
	rec := do(newServer(&fakeGames{}, fakeUploader{}, nil), httptest.NewRequest(http.MethodGet, "/", nil))
	if strings.Contains(rec.Body.String(), "<nav") {
		t.Error("empty nav rendered on the no-questions page")
	}
}

// The nav's only link points at the upload page itself, so it's replaced by Back.
func TestUploadPage_BackLinkInsteadOfNav(t *testing.T) {
	rec := do(newServer(&fakeGames{}, fakeUploader{}, fakeCats{"Maths"}), httptest.NewRequest(http.MethodGet, "/upload", nil))
	assertContains(t, rec, http.StatusOK, `<a href="/">Back</a>`)
	if strings.Contains(rec.Body.String(), "<nav") {
		t.Error("nav shown on the upload page")
	}
}

// While a game is in progress the nav is hidden; Stop is the way out.
func TestNav_HiddenDuringGame(t *testing.T) {
	tests := []struct {
		name  string
		phase game.Phase
	}{
		{"awaiting answer", game.AwaitingAnswer},
		{"answered, waiting for Next", game.Answered},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := &fakeGames{game: game.Game{ID: "abc", Phase: tt.phase, Current: sampleTurn()}}
			rec := do(newServer(g, fakeUploader{}, nil), httptest.NewRequest(http.MethodGet, "/games/abc", nil))
			assertContains(t, rec, http.StatusOK, "<html", "Stop game")
			if strings.Contains(rec.Body.String(), "<nav") {
				t.Error("nav shown while game in progress")
			}
		})
	}
}

func TestNav_ShownWhenNoGameInProgress(t *testing.T) {
	tests := []struct {
		name string
		g    *fakeGames
		req  *http.Request
	}{
		{"score page", &fakeGames{score: game.Score{Correct: 1, Answered: 1}}, httptest.NewRequest(http.MethodGet, "/games/abc/score", nil)},
		{"ended game", &fakeGames{err: game.ErrGameEnded}, httptest.NewRequest(http.MethodGet, "/games/old", nil)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(newServer(tt.g, fakeUploader{}, fakeCats{"Maths"}), tt.req)
			assertContains(t, rec, http.StatusOK, "<nav>")
		})
	}
}

func TestStart_RedirectsToGame(t *testing.T) {
	g := &fakeGames{game: game.Game{ID: "abc"}}
	rec := do(newServer(g, fakeUploader{}, nil), form("/games", url.Values{"category": {"Maths"}}, false))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/games/abc" {
		t.Errorf("got %d Location=%q, want 303 /games/abc", rec.Code, rec.Header().Get("Location"))
	}
}

func TestStart_NoCards(t *testing.T) {
	g := &fakeGames{err: game.ErrNoCards}
	rec := do(newServer(g, fakeUploader{}, nil), form("/games", url.Values{"category": {"Geo"}}, false))
	assertContains(t, rec, http.StatusOK, "No questions", "Upload a question file to start")
	assertSingleUploadLink(t, rec)
}

func TestShowGame_Question(t *testing.T) {
	g := &fakeGames{game: game.Game{ID: "abc", Current: sampleTurn()}}
	rec := do(newServer(g, fakeUploader{}, nil), httptest.NewRequest(http.MethodGet, "/games/abc", nil))
	assertContains(t, rec, http.StatusOK, "<html", "What is 2", `value="7"`, `value="12"`)
}

func TestShowGame_Ended(t *testing.T) {
	g := &fakeGames{err: game.ErrGameEnded}
	rec := do(newServer(g, fakeUploader{}, nil), httptest.NewRequest(http.MethodGet, "/games/old", nil))
	assertContains(t, rec, http.StatusOK, "ended", `href="/"`)
}

func TestAnswer_CorrectShowsCongratsAndWaitsForNext(t *testing.T) {
	g := &fakeGames{
		game:   game.Game{ID: "abc", Phase: game.Answered, LastCorrect: true, Current: sampleTurn()},
		result: game.Result{Correct: true},
	}
	rec := do(newServer(g, fakeUploader{}, nil),
		form("/games/abc/answers", url.Values{"seq": {"7"}, "answer_id": {"12"}}, true))

	assertContains(t, rec, http.StatusOK, "Correct!", "/games/abc/next")
	assertNoQuestionForm(t, rec)
	body := rec.Body.String()
	if strings.Contains(body, "<html") {
		t.Error("htmx request got a full page, want partial")
	}
	if strings.Contains(body, "Not quite") {
		t.Error("correct answer shown as wrong")
	}
	if g.gotSeq != 7 || g.gotAnsr != 12 {
		t.Errorf("Answer got seq=%d answer=%d, want 7, 12", g.gotSeq, g.gotAnsr)
	}
}

func TestAnswer_WrongShowsAnswerReasonAndNext(t *testing.T) {
	turn := sampleTurn()
	g := &fakeGames{
		game:   game.Game{ID: "abc", Phase: game.Answered, LastCorrect: false, Current: turn},
		result: game.Result{Correct: false, CorrectAnswer: turn.Card.Answers[1], Reason: turn.Card.Reason},
	}
	rec := do(newServer(g, fakeUploader{}, nil),
		form("/games/abc/answers", url.Values{"seq": {"7"}, "answer_id": {"11"}}, true))
	assertContains(t, rec, http.StatusOK, "Not quite", "<strong>4</strong>", "Two plus two equals four.", "/games/abc/next")
	assertNoQuestionForm(t, rec)
}

// Reloading after a correct answer keeps the user on the outcome screen.
func TestShowGame_AfterCorrectAnswerReload(t *testing.T) {
	g := &fakeGames{game: game.Game{ID: "abc", Phase: game.Answered, LastCorrect: true, Current: sampleTurn()}}
	rec := do(newServer(g, fakeUploader{}, nil), httptest.NewRequest(http.MethodGet, "/games/abc", nil))
	assertContains(t, rec, http.StatusOK, "<html", "Correct!", "/games/abc/next")
	assertNoQuestionForm(t, rec)
}

// htmx only moves focus to [autofocus] after a swap. Without it, focus falls back to
// the top of the page after Next and keyboard users must tab back to the answers.
func TestQuestion_FirstAnswerHasFocus(t *testing.T) {
	g := &fakeGames{turn: sampleTurn()}
	rec := do(newServer(g, fakeUploader{}, nil), form("/games/abc/next", nil, true))
	body := rec.Body.String()
	assertContains(t, rec, http.StatusOK, `name="answer_id" value="11" autofocus>`)
	if n := strings.Count(body, "autofocus"); n != 1 {
		t.Errorf("autofocus count = %d, want 1 (first answer only)", n)
	}
}

// The outcome is swapped in as new content; role="alert" makes screen readers
// announce it on insertion (a freshly inserted role="status" often isn't).
func TestOutcomes_AnnouncedToScreenReaders(t *testing.T) {
	tests := []struct {
		name string
		req  func(t *testing.T) *http.Request
		g    *fakeGames
		u    fakeUploader
		want string
	}{
		{"correct", func(*testing.T) *http.Request { return httptest.NewRequest(http.MethodGet, "/games/abc", nil) },
			&fakeGames{game: game.Game{ID: "abc", Phase: game.Answered, LastCorrect: true, Current: sampleTurn()}},
			fakeUploader{}, `<p class="flash ok" role="alert">Correct!</p>`},
		{"wrong", func(*testing.T) *http.Request { return httptest.NewRequest(http.MethodGet, "/games/abc", nil) },
			&fakeGames{game: game.Game{ID: "abc", Phase: game.Answered, Current: sampleTurn()}},
			fakeUploader{}, `<p class="flash bad" role="alert">Not quite.</p>`},
		{"upload saved", func(t *testing.T) *http.Request { return uploadReq(t, "x") },
			&fakeGames{}, fakeUploader{}, `<p class="flash ok" role="alert">Questions uploaded.</p>`},
		{"upload rejected", func(t *testing.T) *http.Request { return uploadReq(t, "x") },
			&fakeGames{}, fakeUploader{err: &csvimport.ValidationError{Errors: []csvimport.RowError{{Row: 2, Msg: "bad"}}}},
			`<p class="flash bad" role="alert">Nothing was saved.`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertContains(t, do(newServer(tt.g, tt.u, nil), tt.req(t)), http.StatusOK, tt.want)
		})
	}
}

func TestNext_ShowsNextQuestion(t *testing.T) {
	next := sampleTurn()
	next.Seq = 8
	g := &fakeGames{turn: next}
	rec := do(newServer(g, fakeUploader{}, nil), form("/games/abc/next", nil, true))
	assertContains(t, rec, http.StatusOK, "What is 2", `name="seq" value="8"`)
}

// The answer buttons must be gone once answered, so the outcome can't be answered again.
func assertNoQuestionForm(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if strings.Contains(rec.Body.String(), `name="answer_id"`) {
		t.Error("answer buttons still shown after answering")
	}
}

func TestAnswer_StaleRerendersCurrentState(t *testing.T) {
	// A double-click or old tab: show what is on screen now instead of an error.
	g := &staleOnce{fakeGames: &fakeGames{game: game.Game{ID: "abc", Current: sampleTurn()}}}
	h := web.NewServer(g, fakeUploader{}, nil, slog.New(slog.NewTextHandler(io.Discard, nil))).Routes()

	rec := do(h, form("/games/abc/answers", url.Values{"seq": {"3"}, "answer_id": {"12"}}, true))
	assertContains(t, rec, http.StatusOK, "What is 2", `value="7"`)
}

// staleOnce fails Answer with ErrStaleTurn but lets Get succeed.
type staleOnce struct{ *fakeGames }

func (s *staleOnce) Answer(context.Context, string, int, int64) (game.Result, error) {
	return game.Result{}, game.ErrStaleTurn
}

func TestAnswer_BadInput(t *testing.T) {
	rec := do(newServer(&fakeGames{}, fakeUploader{}, nil),
		form("/games/abc/answers", url.Values{"seq": {"x"}, "answer_id": {"12"}}, true))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
}

func TestAnswer_UnexpectedErrorIs500(t *testing.T) {
	g := &fakeGames{err: errors.New("disk full")}
	rec := do(newServer(g, fakeUploader{}, nil),
		form("/games/abc/answers", url.Values{"seq": {"7"}, "answer_id": {"12"}}, true))
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "disk full") {
		t.Errorf("status = %d body = %q; want 500 without internal detail", rec.Code, rec.Body.String())
	}
}

// htmx discards 4xx/5xx by default, so a failed click looked like nothing happened.
// Errors to htmx requests are retargeted into the layout's #error region instead.
func TestErrors_HtmxShowsMessageInErrorRegion(t *testing.T) {
	tests := []struct {
		name     string
		g        *fakeGames
		u        fakeUploader
		req      func(t *testing.T) *http.Request
		wantCode int
		wantMsg  string
	}{
		{"answer 500", &fakeGames{err: errors.New("disk full")}, fakeUploader{},
			func(*testing.T) *http.Request {
				return form("/games/abc/answers", url.Values{"seq": {"7"}, "answer_id": {"12"}}, true)
			},
			http.StatusInternalServerError, "Something went wrong"},
		{"answer 400", &fakeGames{}, fakeUploader{},
			func(*testing.T) *http.Request {
				return form("/games/abc/answers", url.Values{"seq": {"x"}, "answer_id": {"12"}}, true)
			},
			http.StatusBadRequest, "must be numbers"},
		{"invalid answer 400", &fakeGames{err: game.ErrInvalidAnswer}, fakeUploader{},
			func(*testing.T) *http.Request {
				return form("/games/abc/answers", url.Values{"seq": {"7"}, "answer_id": {"99"}}, true)
			},
			http.StatusBadRequest, "not part of this question"},
		{"next 500", &fakeGames{err: errors.New("disk full")}, fakeUploader{},
			func(*testing.T) *http.Request { return form("/games/abc/next", nil, true) },
			http.StatusInternalServerError, "Something went wrong"},
		{"upload 500", &fakeGames{}, fakeUploader{err: errors.New("disk full")},
			func(t *testing.T) *http.Request { return uploadReq(t, "anything") },
			http.StatusInternalServerError, "Something went wrong"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(newServer(tt.g, tt.u, nil), tt.req(t))
			assertContains(t, rec, tt.wantCode, `class="flash bad"`, tt.wantMsg)
			if got := rec.Header().Get("HX-Retarget"); got != "#error" {
				t.Errorf("HX-Retarget = %q, want #error", got)
			}
			if got := rec.Header().Get("HX-Reswap"); got != "innerHTML" {
				t.Errorf("HX-Reswap = %q, want innerHTML", got)
			}
			if strings.Contains(rec.Body.String(), "disk full") {
				t.Error("internal error detail leaked to the browser")
			}
		})
	}
}

// Without htmx (full page request) a plain-text error is fine: the browser shows it.
func TestErrors_NonHtmxIsPlainText(t *testing.T) {
	rec := do(newServer(&fakeGames{err: errors.New("disk full")}, fakeUploader{}, nil),
		form("/games/abc/answers", url.Values{"seq": {"7"}, "answer_id": {"12"}}, false))
	if rec.Code != http.StatusInternalServerError || rec.Header().Get("HX-Retarget") != "" {
		t.Errorf("status = %d HX-Retarget = %q; want 500 with no htmx headers", rec.Code, rec.Header().Get("HX-Retarget"))
	}
}

// The layout must provide the #error region and tell htmx to swap error responses.
func TestLayout_HasErrorRegionAndHtmxConfig(t *testing.T) {
	rec := do(newServer(&fakeGames{}, fakeUploader{}, fakeCats{"Maths"}), httptest.NewRequest(http.MethodGet, "/", nil))
	assertContains(t, rec, http.StatusOK,
		`<div id="error" role="alert"></div>`,
		`name="htmx-config"`,
		`{"code":"[45]..","swap":true,"error":true}`,
		"htmx:sendError")
}

// Stop redirects (POST/redirect/GET) so refreshing the score page doesn't re-POST.
func TestStop_RedirectsToScorePage(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  error
	}{
		{"running game", nil},
		// Double-click or an old tab: let the score page decide what to show.
		{"already stopped", game.ErrGameEnded},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(newServer(&fakeGames{err: tt.err}, fakeUploader{}, nil), form("/games/abc/stop", nil, false))
			if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/games/abc/score" {
				t.Errorf("got %d Location=%q, want 303 /games/abc/score", rec.Code, rec.Header().Get("Location"))
			}
		})
	}
}

func TestScorePage(t *testing.T) {
	tests := []struct {
		name  string
		score game.Score
		want  string
	}{
		{"percentage", game.Score{Correct: 2, Answered: 3}, "67%"},
		{"nothing answered", game.Score{}, "No questions answered"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(newServer(&fakeGames{score: tt.score}, fakeUploader{}, nil),
				httptest.NewRequest(http.MethodGet, "/games/abc/score", nil))
			assertContains(t, rec, http.StatusOK, "Game over", tt.want)
		})
	}
}

func TestScorePage_NoScore(t *testing.T) {
	rec := do(newServer(&fakeGames{err: game.ErrGameEnded}, fakeUploader{}, nil),
		httptest.NewRequest(http.MethodGet, "/games/abc/score", nil))
	assertContains(t, rec, http.StatusOK, "This game has ended.", `href="/"`)
}

func uploadReq(t *testing.T, body string) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", "q.csv")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write([]byte(body))
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, "/upload", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("HX-Request", "true")
	return req
}

func TestUpload_ListsEveryError(t *testing.T) {
	u := fakeUploader{err: &csvimport.ValidationError{Errors: []csvimport.RowError{
		{Row: 3, Msg: "correct must be 1 to 4"}, {Row: 5, Msg: "empty field(s): question"},
	}}}
	rec := do(newServer(&fakeGames{}, u, nil), uploadReq(t, "anything"))
	assertContains(t, rec, http.StatusOK, "Nothing was saved", "Row 3: correct must be 1 to 4", "Row 5: empty field(s): question")
}

func TestUpload_Success(t *testing.T) {
	rec := do(newServer(&fakeGames{}, fakeUploader{}, nil), uploadReq(t, "anything"))
	assertContains(t, rec, http.StatusOK, "Questions uploaded", `href="/"`)
}

func TestUpload_MissingFile(t *testing.T) {
	rec := do(newServer(&fakeGames{}, fakeUploader{}, nil), form("/upload", nil, true))
	assertContains(t, rec, http.StatusOK, "Choose a CSV file")
}

func TestStaticHtmx(t *testing.T) {
	rec := do(newServer(&fakeGames{}, fakeUploader{}, nil), httptest.NewRequest(http.MethodGet, "/static/htmx.min.js", nil))
	assertContains(t, rec, http.StatusOK, "htmx")
}
