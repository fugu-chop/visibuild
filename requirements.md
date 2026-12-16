# Learning App

## Functional Requirements

Create a "flashcard" style application. 

### User Game Flow

A user can initiate a game. When initiating a game, the user may optionally select a _category_ of question. The start page lists every category from the current upload, plus an "All categories" option.

If there are no questions to play (nothing uploaded, or the chosen category has no cards), the UI shows a message with a link to the upload page instead of starting a game.

When initiated, the user interface will display a question. Initially, all questions have equal probability of being displayed. The same question is never shown twice in a row, unless it is the only question available.

The question will have four answers associated with it. One is correct, three are incorrect. The order of the answers is randomised each time the question is shown. Each answer has an ID and the user's choice is submitted as that ID. The user must input an answer to proceed game state. Only the question currently on screen can be answered, and only once.

If the user inputs a correct answer:
- The UI should congratulate them; and 
- Decrease the probability of that particular question being displayed (see Weighting); and
- Move onto the next question.

If the user inputs an incorrect answer:
- The UI should display the correct answer; and
- The UI should display the _reason_ the answer is correct; and
- Increase the probability of that particular question being displayed (see Weighting); and
- Move to the next question when the user selects "Next" (so they have time to read the reason).

The user can elect to stop the game at any point. The UI will display the number of questions answered correctly as a percentage of total questions answered. If no questions have been answered, the UI shows "No questions answered" instead of a percentage.

### Weighting

Each card has a weight that sets how likely it is to be picked, relative to the other candidate cards.

- Every card starts with weight `1`.
- An incorrect answer adds `1` to the weight.
- A correct answer subtracts `1` from the weight.
- The weight is always kept between `1` and `10`, inclusive.

The upper boundary stops one card from crowding out all the others if the user keeps getting it wrong. Lowering the weight on a correct answer stops every card from eventually reaching the cap, which makes all cards equally likely (again).

### Loading Questions

Before initiating a game, a user can upload a CSV file through the UI. The expected format is that first row is a header and each row after it represents a question:

```csv
question,category,answer_1,answer_2,answer_3,answer_4,correct,reason
What is 2+2?,Maths,3,4,5,22,2,Two plus two equals four.
```

- `correct` is the number (`1` to `4`) of the correct answer column.
- Every field is required and must not be empty after trimming whitespace.
- The four answers on a row must be different from each other.
- A question must not appear twice within the same category.

Categories are derived from the distinct category names in the upload.

Each upload is persisted to a database. For simplicity, each upload should wipe out any existing data persisted.

An upload is all-or-nothing:
1. The whole file is checked before anything is written.
2. If any row fails, nothing is saved, and the UI lists every error with its row number.
3. If every row passes, the old data is deleted and the new data is saved in a single database transaction.

Before uploading, the UI asks the user to confirm that existing questions will be replaced. A successful upload ends any game in progress. A request for an ended game shows a message with a link to start a new game.

### Out of Scope

Authentication and authorisation on the application should be considered out of scope.

Assume only one user will exist in the context of this application.

No historical state data is required - e.g. previous answers, streaks, etc. The exception is card weights. These should persist across games so that difficult questions keep appearing more often, and are reset only when a new file is uploaded.

Single Page Applications are excessive for these UI requirements.

## Non-Functional Requirements

Use dependency injection where possible so that dependencies can easily be mocked. Aim for decoupling - accept interfaces, return structs.

All randomness (picking a card, shuffling answers) must come from a random source injected into the code that uses it. Tests can then pass a fixed seed and get the same result on every run.

## App Structure

Organise the code in a typical Golang codebase fashion, where each package represents some functionality. You do not need to use domain driven design as that is too heavy for this application.

## Technology

This is a simple app. Persistence should handled in SQLite, using the `modernc.org/sqlite` driver. SQLite is simpler and can run inside the app. 

Use `html/template`, `htmx` and `embed` for the frontend. 

These choice should enable the entire app to compile as a single static binary (no need to run multiple services via `docker-compose`).
