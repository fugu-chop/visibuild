# Session transcript: Flashcards app

Each user prompt is quoted exactly as typed. The responses are summarised. Commit hashes are taken from `git log` at the time of export.

---

## 1. Plan the implementation

> Look at `requirements.md`. Plan out the implementation for me to review. Highlight the types and their interactions.

**Response:** Read `requirements.md`, which describes an empty Go project on `feat/assignment`. Wrote a plan (in plan mode) covering:
- **Packages:** `card`, `csvimport`, `store`, `game`, `upload`, `web` and `cmd/flashcards`, with a diagram of which depends on which.
- **Types:** `Card`, `Answer`, `NewCard`, `RowError`/`ValidationError`, `store.SQLite`, `game.Turn`/`Game`/`Result`/`Score`, and `Service`.
- **Interfaces:** each declared by the package that uses it.
- **Behaviour:** the game's state machine, the answer request flow, and the SQLite schema.
- **Process:** a test-first build order and a verification plan.

## 2. Plan review questions

These were asked while reviewing the plan, before approving it.

> What is the in-memory Registry in `internal/game`?

**Response:** It was a naming slip in the plan. The "registry" was just the `games map[string]*Game` field inside `game.Service`. Fixed the plan's wording, and noted it could become its own type later if needed.

> Why do you need an ID generator?

**Response:** Game IDs go in URLs so that requests for an ended game can be recognised. A counter would restart at 1 after a server restart and collide with old URLs; random IDs don't. The generator was injected so tests would know the IDs in advance.

> Do you need a type for that, or will a `uuid` library serve the purpose?

**Response:** A plain `func() string` parameter is enough, so the named type was dropped. Recommended `crypto/rand.Text()` from the standard library over a uuid dependency, and updated the plan.

> Why do I need the observability in middleware? I think so long as the error is logged, that is sufficient for this use case.

**Response:** Agreed. Removed the middleware (trace ID, request logging, panic recovery) from the plan. Services wrap errors; handlers log unexpected errors once, using `slog`, which timestamps each line.

> Can you replace references to `Repository` with `Store`? I don't want to give the impression this is a DDD application.

**Response:** Renamed `CardRepository` to `CardStore` and the `repo` fields to `cards`, and reworded the prose in the plan.

> I'm still not clear why `newID func() string` is required as a dependency?

**Response:** Conceded it isn't needed. Tests can read the ID from what `Start` returns, and IDs don't affect gameplay. `Start` now calls `crypto/rand.Text()` directly, and only `Random` is injected.

*The plan was then approved.*

## 3. Implementation

**Response (after plan approval):** Built the app test-first, in eight steps.
- **Tests found a bug:** answers were shuffled through a shared slice, which also reordered `Card.Answers`. Fixed it with `slices.Clone`.
- **Checks:** fixed `errcheck` lint warnings, then ran the binary end to end with curl and confirmed `CGO_ENABLED=0` produces a static build.
- **Decisions not in the plan:**
  - `Service` returns copies of `Game` rather than pointers.
  - An ended game is removed from the map rather than given an "ended" state.
  - A stale submit shows the current screen again.

## 4. Commit the steps

> Create a series of commits. Each commit should reflect the steps you planned out. Ensure each commit has a terse message of what it does, especially highlighting changes to files from a previous step.

**Response:** Made one commit per plan step. `go.mod` and `game/errors.go` changed after the step that created them, so an earlier version of each was staged first (via the git index), and the later commits note the change. Checked that every commit builds and passes tests on its own.
- `cb4dc22` Add card types and weighting rule
- `810603f` Add weighted card picker with injected random source
- `e5aa9f3` Add CSV parser reporting every invalid row
- `6811906` Add SQLite card store with transactional replace (go.mod: SQLite driver)
- `51cf141` Add game service (game/errors.go: more sentinel errors)
- `9213f61` Add upload service
- `90c8b05` Add web handlers, templates and embedded htmx
- `b576bf6` Wire dependencies in main and ignore binary/db

## 5. README

> Add a README.md file that outlines how to run the app, it's structure, design decisions and tradeoffs you made.

**Response:**
- **Contents:** how to run, build, test and lint; the CSV format; the package layout and dependency diagram; the answer request flow; the game states; design decisions; a tradeoffs table; known limitations.
- **Correction:** the draft claimed the app works without JavaScript. It doesn't, because the Next button and the upload confirmation rely on htmx, so that claim was fixed.

> In `README.md`, Add request flows for uploading a CSV, and ending a game

**Response:**
- **Upload flow:** confirm dialog, 10 MB cap, parse the whole file, save in one transaction, end the game only after the save.
- **Ending flow:** Stop, the score display, and later requests for that game showing "ended".
- **Checked:** the details against the code.

> Commit the README.md

**Response:** Committed as `7e1fd12`.

## 6. Duplicate "Upload questions"

> `Upload Questions` appears twice in the UI when first booting the app. Ensure there's only one `Upload QUestions`.

**Response:**
- **Test first:** wrote a test that counts the occurrences.
- **Change:** reworded the no-questions message's link to "Upload a question file to start".

> That hasn't fixed the problem. Only the wording is different now. If nothing has been uploaded, then the `Upload questions` in the nav should not show since `Upload a question file to start` already serves the appropriate purpose

**Response:**
- **Fix:** added a `layoutView{ShowUploadNav, Content}` wrapper. The nav's upload link is hidden when the page is a message that already links to `/upload`.
- **Tests:** written first, checking there's exactly one link to `/upload`.
- **Verified:** in the real binary.
- **Spotted:** the upload page has a similar repeat, in its heading.

## 7. Wait for Next after a correct answer

> Change the interactions so that when a correct answer is provided, the user has to click "Next" before the next question shows.

**Response:**
- **Game:** renamed `Reviewing` to `Answered`, added `Game.LastCorrect`, and removed `Result.Next`. Now only `Next` picks a card.
- **Web:** the answer handler shows the outcome through `renderCurrent`, the same code path as a page reload. The template shows "Correct!" with a Next button.
- **Tests:** rewritten first.
- **README:** updated, with a note that this departs from `requirements.md`.

> Make two separate commits

**Response:** The two changes overlapped in `server.go` and `server_test.go`, so nav-only versions of those files were built and staged first. Checked that snapshot builds and passes on its own.
- `4f7a3d0` Hide nav upload link when the page already links to upload
- `ca67da5` Wait for Next after a correct answer

## 8. Nav changes

> Hide the `nav` when the game is in progress

**Response:**
- **Fix:** added `layoutView.ShowNav`, which is false for game pages. Stop is the way out.
- **Tests:** written first, covering both in-game screens and the pages that keep the nav.
- **Verified:** in the real binary.
- **Noted:** when the game ends during an htmx request, the nav stays hidden until the page reloads.

> Add a commit.

**Response:** Committed as `613d9c4`.

> Remove the `Play` link from the `nav`. It serves no purpose

**Response:**
- **Change:** merged the two flags into one `ShowNav`, so an empty `<nav>` is never rendered. Tests written first.
- **Flagged:** without Play, the upload page had no way back to the start page.

> Hide the nav on the upload page and add a Back link

**Response:**
- **Change:** the upload page (`uploadView`) now hides the nav and shows a Back link to `/`. Tests written first.
- **Verified:** in the binary.

> Commit both as one commit

**Response:** Committed as `951fa25` "Remove Play link from nav; add Back link on upload page".

## 9. Frontend audit

> Run an audit of the frontend components. Find UI/UX bugs.

**Response:** Found 10 bugs: 1 high, 4 medium and 5 low. Most were confirmed against the htmx source or the running binary.
1. htmx silently ignores 4xx/5xx responses, so failed clicks do nothing.
2. Refreshing the score page re-POSTs Stop and loses the score.
3. `%.0f` rounding shows 199 of 200 as 100% and 1 of 201 as 0%.
4. Keyboard focus is lost after Next.
5. Outcomes aren't announced to screen readers.

The low-severity ones (6–10): the outcome screen drops the category, there's no loading feedback, the nav stays hidden after a game ends mid-swap, game screens have no `<h1>`, and some upload page rough edges.

> Fix bugs 1-5

**Response:** Fixed each one test-first, with one commit per fix. Fixes 1, 4 and 5 were not checked in a real browser.
- `8d3325d` **Errors:** errors to htmx requests are sent to a new `#error` area using `HX-Retarget`/`HX-Reswap`, and htmx is configured to swap 4xx/5xx. A script reports when the server can't be reached.
- `bf25098` **Score refresh:** Stop redirects to `GET /games/{id}/score`, and `game.Service` keeps the last stopped game's score.
- `82e7cf7` **Rounding:** `Score.Percent()` returns a whole number, rounded normally but kept within 1–99% when partly correct.
- `9e17559` **Focus:** the first answer button gets `autofocus`.
- `600367b` **Screen readers:** `role="alert"` on outcome and upload messages. Chosen over `role="status"`, because a status region that is itself newly inserted often isn't announced.

## 10. Comment cleanup

> Clean up comments. Comments that explain "What" rather than "why" should be removed.

**Response:** Went through about 140 comments.
- **Removed:** "what" comments, kept the reasons, and trimmed mixed comments down to their reason.
- **Code instead of comments:** renamed `seen` to `firstRow`, and swapped the integer rounding formula for `math.Round`.
- **Left for the user to decide:** three borderline cases.

> commit

**Response:** Committed as `ef8598e`.

## 11. Single game

> There's no need for a map of `*Game`. I don't want to handle multiple concurrent games in different tabs. Change so that `Service` only stores a single `*Game`.

**Response:**
- **Change:** `Service` holds `current *Game` and finds it through a `lookup` helper. Starting a game ends the previous one; IDs remain so old tabs see "ended". Renamed `EndAll` to `EndCurrent`.
- **Test:** written first.
- **README:** updated, and the concurrent-games tradeoff removed.
- **Verified:** two tabs in the binary.

> commit

**Response:** Committed as `80a9aa1`. Noted a new untracked `thoughts.md`, which wasn't created in this session and was left alone.

## 12. Transcript

> Export a transcript of this session to `.md`. Record my exact prompts, with summaries of your responses.

**Response:** This file.

## 13. Outcome type

> `LastCorrect` on `Service` seems to only be valid in certain scenarios and could create conflicting interpretation. Fold it into an `Outcome` type and highlight how the rendering code needs to change.

**Response:** Planned in plan mode. Pointed out that `LastCorrect` was on `game.Game`, not `Service`, and was only meaningful together with `Phase`. Asked which shape `Outcome` should take; the user chose an enum that also replaces `Phase`.
- **Domain:** `Outcome` (`Unanswered` as the zero value, `Correct`, `Wrong`) with `Answered()` and `String()` methods replaced `Phase` and `LastCorrect`. That cut the four possible combinations, one of them meaningless, down to three valid states. `Result.Correct` stayed a bool, because an answer is always right or wrong.
- **Rendering:** two lines in `renderCurrent` changed: `case g.Outcome.Answered()` and `Correct: g.Outcome == game.Correct`. `reviewView` and `game.html` were unchanged.
- **Tests:** written first and seen failing. Added a check that `Next` resets the outcome to `Unanswered`, plus `TestOutcome_Answered`. One screen-reader test had relied on `LastCorrect` defaulting to false; it now sets `game.Wrong` explicitly.
- **Docs:** updated the README's answer flow and state diagram.
- **Verified:** `go test ./...` passed and `golangci-lint` reported 0 issues. Not checked in the running app. Not committed.

## 14. Transcript update

> Update `docs/transcript.md` with my exact prompt and a summary of your response

**Response:** Added sections 13 and 14.

## 15. Invalid CSV fixtures

> create a series of .csv files that will fail upload validation so I can test manually

**Response:** Read `csvimport.Parse` and the upload handler, then wrote 21 files to `testdata/invalid_uploads/`. Left untracked.
- **Files:** a valid control file, plus one file per failure: empty file, wrong, reordered or missing header, UTF-8 BOM, semicolon delimiter, header only, blank lines only, too few or too many fields, empty or whitespace-only fields, `correct` not a number or out of range, duplicate answers, duplicate question in a category, stray or unclosed quote, every row error at once, and an 11 MB file over the upload limit.
- **Verified:** ran each file through `Parse` in a temporary test, deleted afterwards, and listed the exact error each one gives. The 11 MB file was not run, because the size limit is in the HTTP handler.
- **Flagged:** the BOM file fails with a confusing header error, though Excel's "CSV UTF-8" export produces one. The 11 MB file shouldn't be committed.

## 16. BOM fix

> Fix the BOM case by stripping the marker.

**Response:**
- **Test first:** `TestParse_LeadingBOMIgnored`, seen failing.
- **Fix:** `skipBOM` peeks at the first three bytes and discards a BOM before `csv.Reader` sees the input. Trimming the first header field instead would miss a BOM followed by a quoted header, which the reader rejects as a bare quote.
- **Tests:** added a quoted-header case, and checked that both cases fail without the fix.
- **Fixture:** renamed `05_utf8_bom_header.csv` to `00_valid_utf8_bom.csv`.
- **Verified:** `go test ./...` passed and `golangci-lint` reported 0 issues.

## 17. Commit

> Add a commit that fixes the BOM issue. Leave out the `testdata/` folder.

**Response:** Committed `parse.go` and `parse_test.go` only, as `bfe7049`.

## 18. Push

> push

**Response:** Pushed `feat/assignment` to origin. The BOM fix was the only new commit.

## 19. Transcript update

> Update `transcript.md` again with the new exact prompts and your summarised responses

**Response:** Added sections 15–19.
