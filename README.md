# Flashcards

A flashcard quiz app. Upload questions as a CSV file, then play: cards you get wrong come up more often.

It's a single Go binary. SQLite runs inside it, and the HTML, CSS and htmx are compiled in with `embed`.

## Running

Requires Go 1.27+.

```sh
go run ./cmd/flashcards                # http://localhost:8080, database ./flashcards.db
go run ./cmd/flashcards -addr :9000 -db /tmp/cards.db
```

| Flag    | Default          | Meaning                     |
|---------|------------------|-----------------------------|
| `-addr` | `localhost:8080` | Listen address              |
| `-db`   | `flashcards.db`  | SQLite file (created if missing) |

Build a static binary (no cgo, no runtime dependencies):

```sh
CGO_ENABLED=0 go build -o flashcards ./cmd/flashcards
```

Test and lint:

```sh
go test -race ./...
golangci-lint run
```

### CSV format

```csv
question,category,answer_1,answer_2,answer_3,answer_4,correct,reason
What is 2+2?,Maths,3,4,5,22,2,Two plus two equals four.
```

- `correct` is the number (1–4) of the correct answer column.
- Every field is required. The four answers must differ. A question can't appear twice in one category.
- Uploading replaces all existing questions and resets every card's weight.

## Structure

```
cmd/flashcards/      main: builds dependencies and injects them; no logic
internal/
  card/              Card, Answer, NewCard types + NextWeight rule. No I/O.
  csvimport/         Parse(io.Reader) → []card.NewCard or *ValidationError
  store/             SQLite: ReplaceAll (one transaction), Cards, Categories, SetWeight
  game/              Pick (weighted random) + Service (the one game in progress)
  upload/            Upload: parse → replace → end games
  web/               HTTP handlers, templates/, static/htmx.min.js
```

Dependencies point one way, toward `card`:

```
                 cmd/flashcards  (wires everything)
                        │
                       web ───────────── defines GameService, Uploader, CategoryLister
                     ╱      ╲
                 game        upload ──► csvimport
                   │     ╲    │              │
   defines CardStore      ╲   defines Replacer, GameEnder
                   │       ╲  │              │
                   ▼        ▼ ▼              ▼
                 store ───► card ◄───────────┘
```

Each package declares the small interface it needs (`game.CardStore`, `upload.Replacer`, `web.GameService` …). `main` passes in the concrete types. `store.SQLite` satisfies `game.CardStore`, `upload.Replacer` and `web.CategoryLister`, but it imports none of those packages.

### Request flow: answering a question

```
browser ──POST /games/{id}/answers (seq, answer_id)──► web
  web ──► game.Service.Answer(id, seq, answerID)
            ├─ reject if game ended, seq is stale, or answer isn't on this card
            ├─ w := card.NextWeight(weight, correct)     +1 wrong / -1 right, clamped 1..10
            ├─ store.SetWeight(cardID, w)
            └─ score++, phase = Answered, LastCorrect = correct
  web ──► renderCurrent(id)       same code path as a page reload
            ├─ correct → "Correct!" + Next button
            └─ wrong   → correct answer + reason + Next button
  web ◄── #game panel (htmx swaps it in place)

browser ──POST /games/{id}/next──► web
  web ──► game.Service.Next(id)   rejected unless phase = Answered
            └─ Pick next card (not the one just shown), shuffle answers → new turn
  web ◄── #game panel with the new question
```

Both outcomes wait for **Next**, so the user decides when to move on. This differs from `requirements.md`, which says a correct answer moves straight on; it was changed on request.

### Request flow: uploading a CSV

```
browser ── hx-confirm "replaces all existing questions" ── cancel → nothing sent
   │ OK
   └─POST /upload (multipart, field "file")──► web
  web: body capped at 10 MB; no file → "Choose a CSV file" (nothing saved)
  web ──► upload.Service.Upload(file)
            ├─ csvimport.Parse(file)             reads the WHOLE file first
            │    └─ any bad rows → *ValidationError{every row + message}
            │         web renders the list; nothing written, games keep running
            ├─ store.ReplaceAll(cards)           one transaction:
            │    DELETE cards (answers cascade) → INSERT cards + answers → COMMIT
            │    └─ any failure → ROLLBACK; old data and weights untouched;
            │         web logs it, returns 500; games keep running
            └─ game.Service.EndCurrent()          only after COMMIT: the game's cards are gone
  web ◄── nil ── renders "Questions uploaded" + link to start a game
```

The order matters. Games end only after the new data is saved, so a rejected or failed upload never interrupts a game. New rows take the column default `weight = 1`, which is how an upload resets weights.

### Request flow: ending a game

A game ends when the user stops it, starts another game, or when a successful upload calls `EndCurrent`.

```
browser ──POST /games/{id}/stop (plain form)──► web
  web ──► game.Service.Stop(id)
            └─ current = nil; keep its Score as the last stopped score
  web ──► 303 redirect to /games/{id}/score   (also when already stopped, e.g. old tab)

browser ──GET /games/{id}/score──► web       refresh-safe: a GET, not a re-POST
  web ──► game.Service.Score(id)
            ├─ not the last stopped game → ErrGameEnded → "This game has ended" + link to /
            └─ Score{Correct, Answered}
  web: Score.Percent()
            ├─ ok=false (Answered == 0) → "No questions answered"
            └─ ok=true                  → "67% (2 of 3)"

later, any other request for that id (GET page, answer, Next):
  game.Service → id isn't the current game → ErrGameEnded
  web ──► "This game has ended" + link to start a new game
```

Stopping, starting another game, an upload and a server restart all leave the ID not matching the current game, so one check handles all four. Weights were saved to SQLite as each question was answered, so nothing else needs saving when a game ends.

### Game states

```
Start ─► AwaitingAnswer ──answer (right or wrong)──► Answered ──Next──► AwaitingAnswer (next card)
Stop / new game / new upload ─► no longer current (any request for it shows "game has ended")
```

## Design decisions

**Interfaces live with the code that uses them.** For example, `game` declares `CardStore` with only the two methods it calls. Tests pass small in-memory fakes, so only `store` tests need a real database.

**All randomness is injected.** `game.Service` takes a `Random` interface, which `*math/rand/v2.Rand` satisfies. Tests use `rand.NewPCG(1, 2)`, so card picks and answer shuffles come out the same on every run. Game IDs are the one exception (see below).

**Weighting is a pure function.** `card.NextWeight` is the only place the +1/−1/clamp rule exists. A database `CHECK (weight BETWEEN 1 AND 10)` backs it up.

**Weighted pick.** `game.Pick` sums the weights of every card except the last one shown, draws `IntN(total)`, and walks the running total. A weight-3 card gets three times the chance of a weight-1 card. The last card is excluded unless it's the only card.

**A turn sequence number guards answers.** Each question shown gets an increasing `Seq`, and an answer must quote the current one. Checking the card ID wouldn't be enough: with a one-card deck, the same card is legitimately shown again, so a double-submit would count twice. A stale submit re-renders the current screen rather than an error, which suits double-clicks and old tabs.

**Answers are submitted by ID.** Each answer has a database ID. The shuffled order exists only on screen, so a submit can't be misread because of its position.

**Uploads are all-or-nothing.**
1. `csvimport.Parse` checks the whole file and collects *every* row error before anything is written.
2. `store.ReplaceAll` deletes and inserts inside one transaction. If it fails, it rolls back and the old data stays.
3. Only after a successful save does `upload` end the game in progress. A failed upload leaves your game running.

**Errors are wrapped where they happen and logged once, in the handler.** Services return `fmt.Errorf("game.Answer id=%s seq=%d: %w", …)`. Handlers match the sentinel errors (`ErrNoCards`, `ErrGameEnded`, `ErrStaleTurn`, `ErrInvalidAnswer`) with `errors.Is` and map them to pages. Unexpected errors are logged with `slog`, which timestamps each line, along with the handler name and IDs. The browser gets a generic 500 with no internal details.

**Server-rendered HTML with htmx.** A page is plain `html/template`. For htmx requests (`HX-Request: true`) the server returns only the `#game` panel, which htmx swaps in place. Other requests, such as reloading the page or opening a link, get the full page. htmx is vendored and embedded, not loaded from a CDN. The app needs JavaScript: the "Next" button and the upload confirmation both rely on htmx.

## Tradeoffs

| Decision | Benefit | Cost |
|---|---|---|
| One game at a time, kept in memory (`game.Service.current`) | No schema or cleanup for short-lived state; the spec needs no history and has one user | A restart ends the game in progress (card weights are in SQLite, so they survive). Starting a game in a second tab ends the first; the old tab shows "This game has ended". |
| One `sync.Mutex` around the game | Simple and correct, and it also guards `rand.Rand`, which isn't goroutine-safe | Every request queues on the lock. Fine for one user. |
| `SetMaxOpenConns(1)` on SQLite | No "database is locked" errors; SQLite allows one writer anyway | No parallel reads. Irrelevant at this scale. |
| Cards reloaded from the database before each pick | Always uses current weights | One query per question. Trivial for small decks. |
| Game IDs from `crypto/rand.Text()`, not the injected `Random` | An old URL can't match a new game after a restart | IDs aren't reproducible in tests. Tests read the ID that `Start` returns, so this doesn't matter. |
| Weight saved before the game state changes | If the save fails, nothing is counted and the user can resubmit | Two writes for one answer aren't atomic across memory and the database. Acceptable for one user. |
| No middleware (request IDs, access logs) | Less code; errors are still logged with context | Successful requests aren't logged. Add middleware if that's needed. |

## Known limitations

- Error row numbers count CSV *records*. A quoted field that spans lines shifts later rows away from the line numbers an editor shows.
- Answer comparison for "must be different" is case-sensitive after trimming: `Paris` and `paris` count as different.
- A file with only a header row is rejected as "no questions".
- There's no authentication. The app assumes a single user, as the spec says.
