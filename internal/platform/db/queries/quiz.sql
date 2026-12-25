-- Quiz (docs/api.md s.16).

-- name: InsertQuiz :one
INSERT INTO quizzes (pokemon_id, silhouette, enabled, created_at, updated_at) VALUES (?, ?, ?, ?, ?) RETURNING id;

-- name: InsertQuizOption :exec
INSERT INTO quiz_options (quiz_id, name, correct) VALUES (?, ?, ?);

-- name: GetQuiz :one
SELECT * FROM quizzes WHERE id = ?;

-- name: SetQuizEnabled :execrows
UPDATE quizzes SET enabled = ?, updated_at = ? WHERE id = ?;

-- name: ListQuizOptions :many
SELECT * FROM quiz_options WHERE quiz_id = ? ORDER BY id;

-- name: ListOpenQuizzes :many
-- Enabled quizzes this user answered wrong and may still try, oldest first.
SELECT q.id, q.silhouette, a.tried, a.attempts
FROM quiz_answers a JOIN quizzes q ON q.id = a.quiz_id
WHERE a.user_id = sqlc.arg(user_id) AND a.result = 'wrong_retry' AND q.enabled = 1
ORDER BY a.created_at, q.id LIMIT sqlc.arg(row_limit);

-- name: ListNewQuizzes :many
SELECT q.id, q.silhouette FROM quizzes q
WHERE q.enabled = 1
  AND NOT EXISTS (SELECT 1 FROM quiz_answers a WHERE a.user_id = sqlc.arg(user_id) AND a.quiz_id = q.id)
ORDER BY random() LIMIT sqlc.arg(row_limit);

-- name: CountQuizAnswersOnDay :one
SELECT COUNT(*) FROM quiz_answers WHERE user_id = ? AND day = ?;

-- name: GetQuizAnswer :one
SELECT * FROM quiz_answers WHERE user_id = ? AND quiz_id = ?;

-- name: InsertQuizAnswer :exec
INSERT INTO quiz_answers (user_id, quiz_id, tried, attempts, result, credit, day, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateQuizAnswer :exec
UPDATE quiz_answers SET tried = ?, result = ?, credit = ?, updated_at = ? WHERE user_id = ? AND quiz_id = ?;

-- name: ListQuizzesWithStats :many
SELECT q.id, q.pokemon_id, p.name AS pokemon_name, q.silhouette, q.enabled, q.created_at, q.updated_at,
  (SELECT COUNT(*) FROM quiz_answers a WHERE a.quiz_id = q.id) AS answered,
  (SELECT COUNT(*) FROM quiz_answers a WHERE a.quiz_id = q.id AND a.result = 'correct') AS correct
FROM quizzes q JOIN pokemon p ON p.id = q.pokemon_id
WHERE q.id < sqlc.arg(before_id)
  AND (CAST(sqlc.arg(state) AS TEXT) = '' OR CAST(sqlc.arg(state) AS TEXT) =
    CASE WHEN q.enabled = 1 THEN 'on' WHEN q.updated_at = q.created_at THEN 'new' ELSE 'off' END)
ORDER BY q.id DESC LIMIT sqlc.arg(row_limit);

-- name: ListQuizSilhouettes :many
SELECT q.id, q.pokemon_id, q.silhouette, p.image_status
FROM quizzes q JOIN pokemon p ON p.id = q.pokemon_id ORDER BY q.id;

-- name: GetPokemonByName :one
SELECT id, name, position, types, image_status FROM pokemon WHERE name = ?;

-- name: ListQuizCandidates :many
-- Every listed pokemon; taken = it has a quiz that is on or still waits for review (never switched).
SELECT id, name, types, image_status,
  CAST(id IN (SELECT pokemon_id FROM quizzes WHERE enabled = 1 OR updated_at = created_at) AS INTEGER) AS taken
FROM pokemon WHERE position >= 0 ORDER BY position;
