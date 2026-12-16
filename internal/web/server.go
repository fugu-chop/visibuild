// Package web serves the HTML UI. Pages are server-rendered; htmx swaps the game
// panel in place, so the server returns only the panel for htmx requests.
package web

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"html/template"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"strconv"

	"visibuild/internal/csvimport"
	"visibuild/internal/game"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

// maxUploadBytes caps an upload's size so a huge file can't exhaust memory.
const maxUploadBytes = 10 << 20

// GameService is the part of *game.Service the handlers use.
type GameService interface {
	Start(ctx context.Context, category string) (game.Game, error)
	Get(id string) (game.Game, error)
	Answer(ctx context.Context, id string, seq int, answerID int64) (game.Result, error)
	Next(ctx context.Context, id string) (game.Turn, error)
	Stop(id string) (game.Score, error)
	Score(id string) (game.Score, error)
}

type Uploader interface {
	Upload(ctx context.Context, r io.Reader) error
}

type CategoryLister interface {
	Categories(ctx context.Context) ([]string, error)
}

type Server struct {
	games   GameService
	uploads Uploader
	cats    CategoryLister
	log     *slog.Logger
	pages   map[string]*template.Template
}

func NewServer(games GameService, uploads Uploader, cats CategoryLister, log *slog.Logger) *Server {
	return &Server{games: games, uploads: uploads, cats: cats, log: log, pages: parsePages()}
}

// parsePages builds one template set per page. Every page defines "content", so each
// needs its own set; the layout and partials are shared.
func parsePages() map[string]*template.Template {
	pages := map[string]*template.Template{}
	for _, p := range []string{"home", "game", "message", "score", "upload"} {
		pages[p] = template.Must(template.ParseFS(templateFS,
			"templates/layout.html", "templates/partials.html", "templates/"+p+".html"))
	}
	return pages
}

func (s *Server) Routes() http.Handler {
	static, err := fs.Sub(staticFS, "static")
	if err != nil {
		panic(err) // the embedded folder is fixed at build time, so this can't fail
	}
	mux := http.NewServeMux()
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /{$}", s.home)
	mux.HandleFunc("POST /games", s.startGame)
	mux.HandleFunc("GET /games/{id}", s.showGame)
	mux.HandleFunc("POST /games/{id}/answers", s.answer)
	mux.HandleFunc("POST /games/{id}/next", s.next)
	mux.HandleFunc("POST /games/{id}/stop", s.stop)
	mux.HandleFunc("GET /games/{id}/score", s.score)
	mux.HandleFunc("GET /upload", s.uploadForm)
	mux.HandleFunc("POST /upload", s.upload)
	return mux
}

// View models.

type gameView struct {
	GameID string
	Turn   *game.Turn  // set while waiting for an answer
	Review *reviewView // set once answered, until Next
}

type reviewView struct {
	Correct       bool
	Question      string
	CorrectAnswer string
	Reason        string
}

// layoutView wraps a page's own view model with what the shared layout needs.
type layoutView struct {
	ShowNav bool // the nav holds only the upload link
	Content any
}

// newLayoutView hides the nav when its upload link isn't wanted:
//   - a game in progress (gameView), so Stop is the only way out and the score is
//     always shown;
//   - the upload page itself (uploadView), which has a Back link instead;
//   - a message that already links to /upload, so there's only one way to it on screen.
func newLayoutView(content any) layoutView {
	show := true
	switch v := content.(type) {
	case gameView, uploadView:
		show = false
	case messageView:
		show = v.LinkURL != "/upload"
	}
	return layoutView{ShowNav: show, Content: content}
}

type messageView struct {
	Text     string
	LinkURL  string
	LinkText string
}

type scoreView struct {
	HasPercent bool
	Percent    float64
	Correct    int
	Answered   int
}

type uploadView struct {
	Errors []csvimport.RowError
	Saved  bool
}

var (
	msgEnded = messageView{"This game has ended.", "/", "Start a new game"}
	// Link text differs from the nav's "Upload questions" so the page doesn't repeat itself.
	msgNoCards = messageView{"No questions to play yet.", "/upload", "Upload a question file to start"}
)

// Handlers.

func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	cats, err := s.cats.Categories(r.Context())
	if err != nil {
		s.fail(w, r, "home", err)
		return
	}
	if len(cats) == 0 {
		s.render(w, r, "message", "message_body", msgNoCards)
		return
	}
	s.render(w, r, "home", "", struct{ Categories []string }{cats})
}

func (s *Server) startGame(w http.ResponseWriter, r *http.Request) {
	category := r.PostFormValue("category")
	g, err := s.games.Start(r.Context(), category)
	switch {
	case errors.Is(err, game.ErrNoCards):
		s.render(w, r, "message", "message_body", msgNoCards)
	case err != nil:
		s.fail(w, r, "startGame", err, "category", category)
	default:
		http.Redirect(w, r, "/games/"+g.ID, http.StatusSeeOther)
	}
}

func (s *Server) showGame(w http.ResponseWriter, r *http.Request) {
	s.renderCurrent(w, r, r.PathValue("id"))
}

func (s *Server) answer(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	seq, err1 := strconv.Atoi(r.PostFormValue("seq"))
	answerID, err2 := strconv.ParseInt(r.PostFormValue("answer_id"), 10, 64)
	if err := errors.Join(err1, err2); err != nil {
		s.httpError(w, r, http.StatusBadRequest, "seq and answer_id must be numbers")
		return
	}

	_, err := s.games.Answer(r.Context(), id, seq, answerID)
	switch {
	case errors.Is(err, game.ErrGameEnded):
		s.render(w, r, "message", "message_body", msgEnded)
	case errors.Is(err, game.ErrStaleTurn):
		// Double-click or an old tab: nothing changed, so show what is current.
		s.renderCurrent(w, r, id)
	case errors.Is(err, game.ErrInvalidAnswer):
		s.httpError(w, r, http.StatusBadRequest, "That answer is not part of this question.")
	case err != nil:
		s.fail(w, r, "answer", err, "game_id", id, "seq", seq, "answer_id", answerID)
	default:
		// Show the outcome from the game's state, the same way a page reload does,
		// so both always render the same screen.
		s.renderCurrent(w, r, id)
	}
}

func (s *Server) next(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	turn, err := s.games.Next(r.Context(), id)
	switch {
	case errors.Is(err, game.ErrGameEnded):
		s.render(w, r, "message", "message_body", msgEnded)
	case errors.Is(err, game.ErrStaleTurn):
		s.renderCurrent(w, r, id)
	case err != nil:
		s.fail(w, r, "next", err, "game_id", id)
	default:
		s.render(w, r, "game", "game_body", gameView{GameID: id, Turn: &turn})
	}
}

// stop ends the game, then redirects (POST/redirect/GET) so refreshing the score
// page doesn't resubmit the stop and lose the score.
func (s *Server) stop(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	_, err := s.games.Stop(id)
	// ErrGameEnded (double-click, old tab) still redirects: the score page shows the
	// score if this was the last game stopped, or "game has ended" otherwise.
	if err != nil && !errors.Is(err, game.ErrGameEnded) {
		s.fail(w, r, "stop", err, "game_id", id)
		return
	}
	http.Redirect(w, r, "/games/"+id+"/score", http.StatusSeeOther)
}

func (s *Server) score(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	score, err := s.games.Score(id)
	switch {
	case errors.Is(err, game.ErrGameEnded):
		s.render(w, r, "message", "message_body", msgEnded)
	case err != nil:
		s.fail(w, r, "score", err, "game_id", id)
	default:
		pct, ok := score.Percent()
		s.render(w, r, "score", "", scoreView{HasPercent: ok, Percent: pct, Correct: score.Correct, Answered: score.Answered})
	}
}

func (s *Server) uploadForm(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, "upload", "upload_result", uploadView{})
}

func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	file, _, err := r.FormFile("file")
	if err != nil {
		s.render(w, r, "upload", "upload_result", uploadView{Errors: []csvimport.RowError{{Msg: "Choose a CSV file (max 10 MB)."}}})
		return
	}
	defer func() { _ = file.Close() }()

	var ve *csvimport.ValidationError
	switch err := s.uploads.Upload(r.Context(), file); {
	case errors.As(err, &ve):
		s.render(w, r, "upload", "upload_result", uploadView{Errors: ve.Errors})
	case err != nil:
		s.fail(w, r, "upload", err)
	default:
		s.render(w, r, "upload", "upload_result", uploadView{Saved: true})
	}
}

// Helpers.

// renderCurrent shows a game as it stands: the question, or the outcome of answering it.
func (s *Server) renderCurrent(w http.ResponseWriter, r *http.Request, id string) {
	g, err := s.games.Get(id)
	switch {
	case errors.Is(err, game.ErrGameEnded):
		s.render(w, r, "message", "message_body", msgEnded)
	case err != nil:
		s.fail(w, r, "renderCurrent", err, "game_id", id)
	case g.Phase == game.Answered:
		c := g.Current.Card
		s.render(w, r, "game", "game_body", gameView{GameID: id, Review: &reviewView{
			Correct: g.LastCorrect, Question: c.Question, CorrectAnswer: c.CorrectAnswer().Text, Reason: c.Reason,
		}})
	default:
		s.render(w, r, "game", "game_body", gameView{GameID: id, Turn: &g.Current})
	}
}

// render writes the partial alone for htmx requests (it swaps in place), otherwise
// the full page. Output is buffered so a template error can't send half a page.
func (s *Server) render(w http.ResponseWriter, r *http.Request, page, partial string, data any) {
	name := "layout"
	if partial != "" && r.Header.Get("HX-Request") == "true" {
		name = partial
	}
	if name == "layout" {
		data = newLayoutView(data)
	}
	var buf bytes.Buffer
	if err := s.pages[page].ExecuteTemplate(&buf, name, data); err != nil {
		s.fail(w, r, "render", err, "page", page, "template", name)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = buf.WriteTo(w)
}

// fail logs an unexpected error with context and sends a generic 500; internal
// details stay in the log, not the browser.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, handler string, err error, attrs ...any) {
	s.log.Error("request failed", append([]any{"handler", handler, "err", err}, attrs...)...)
	s.httpError(w, r, http.StatusInternalServerError, "Something went wrong. Please try again.")
}

// httpError sends an error the user can see. htmx ignores 4xx/5xx bodies unless told
// otherwise, and swapping one into the request's own target (e.g. #game) would
// destroy that panel. So for htmx requests the response is redirected into the
// layout's #error region; the layout configures htmx to swap error responses.
func (s *Server) httpError(w http.ResponseWriter, r *http.Request, status int, msg string) {
	if r.Header.Get("HX-Request") != "true" {
		http.Error(w, msg, status)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("HX-Retarget", "#error")
	w.Header().Set("HX-Reswap", "innerHTML")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, `<p class="flash bad">`+template.HTMLEscapeString(msg)+`</p>`)
}
