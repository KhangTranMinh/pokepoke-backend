-- +goose Up
-- Quiz (docs/api.md §16, docs/plan.md §13.2): guess the Pokémon from its
-- silhouette. Older binaries ignore these tables.
CREATE TABLE quizzes (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  pokemon_id  INTEGER NOT NULL REFERENCES pokemon(id),          -- the answer; never sent before the quiz is answered
  silhouette  TEXT NOT NULL UNIQUE,                             -- random file name in IMAGE_DIR/quiz/
  enabled     INTEGER NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)),
  created_at  INTEGER NOT NULL,                                 -- epoch millis
  updated_at  INTEGER NOT NULL                                  -- epoch millis
);

CREATE TABLE quiz_options (
  id      INTEGER PRIMARY KEY AUTOINCREMENT,                    -- inserted in random order: the id says nothing
  quiz_id INTEGER NOT NULL REFERENCES quizzes(id) ON DELETE CASCADE,
  name    TEXT NOT NULL,                                        -- pokemon.name
  correct INTEGER NOT NULL CHECK (correct IN (0, 1)),
  UNIQUE (quiz_id, name)
);
CREATE UNIQUE INDEX quiz_options_one_correct ON quiz_options(quiz_id) WHERE correct = 1;

CREATE TABLE quiz_answers (                                     -- one row per (user, quiz)
  user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  quiz_id    INTEGER NOT NULL REFERENCES quizzes(id) ON DELETE CASCADE,
  tried      TEXT NOT NULL,                                     -- JSON array of option ids, in the order chosen
  attempts   INTEGER NOT NULL CHECK (attempts >= 1),            -- choices granted at the first answer
  result     TEXT NOT NULL CHECK (result IN ('correct', 'wrong_retry', 'wrong')),
  credit     INTEGER NOT NULL DEFAULT 0 CHECK (credit >= 0),    -- earned by this quiz
  day        TEXT NOT NULL,                                     -- Vietnam date (YYYY-MM-DD) of the first answer
  created_at INTEGER NOT NULL,                                  -- epoch millis
  updated_at INTEGER NOT NULL,                                  -- epoch millis
  PRIMARY KEY (user_id, quiz_id)
);
CREATE INDEX quiz_answers_day ON quiz_answers(user_id, day);
CREATE INDEX quiz_answers_quiz ON quiz_answers(quiz_id);

-- +goose Down
-- Forward-only (docs/plan.md §4): rollback is a binary rollback, never a schema one.
SELECT 1;
