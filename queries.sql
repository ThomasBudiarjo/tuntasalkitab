-- name: CreateUser :one
INSERT INTO users (google_id, email, name)
VALUES (?, ?, ?)
RETURNING *;

-- name: CreateAnonymousUser :one
INSERT INTO users (google_id, email, name)
VALUES (NULL, NULL, NULL)
RETURNING *;

-- name: GetUserByID :one
SELECT * FROM users WHERE id = ?;

-- name: GetUserByGoogleID :one
SELECT * FROM users WHERE google_id = ?;

-- name: UpdateUserGoogleID :exec
UPDATE users SET google_id = ?, email = ?, name = ? WHERE id = ?;

-- name: GetProgress :many
SELECT * FROM reading_progress WHERE user_id = ?;

-- name: GetProgressByDayRange :many
SELECT * FROM reading_progress 
WHERE user_id = ? AND day_of_year >= ? AND day_of_year <= ?;

-- name: GetProgressByDay :one
SELECT * FROM reading_progress WHERE user_id = ? AND day_of_year = ?;

-- name: UpsertProgress :exec
INSERT INTO reading_progress (user_id, day_of_year, completed, completed_at)
VALUES (?, ?, ?, ?)
ON CONFLICT(user_id, day_of_year) DO UPDATE SET
    completed = excluded.completed,
    completed_at = excluded.completed_at;

-- name: CountCompletedDays :one
SELECT COUNT(*) FROM reading_progress WHERE user_id = ? AND completed = TRUE;

-- name: MergeUserProgress :exec
INSERT INTO reading_progress(user_id,day_of_year,completed,completed_at)
SELECT sqlc.arg(target),p.day_of_year,1,p.completed_at FROM reading_progress p WHERE p.user_id=sqlc.arg(guest) AND p.completed=1
ON CONFLICT(user_id,day_of_year) DO UPDATE SET completed=1,completed_at=excluded.completed_at WHERE NOT reading_progress.completed;

-- name: DeleteUser :exec
DELETE FROM users WHERE id = ?;

-- name: DeleteUserProgress :exec
DELETE FROM reading_progress WHERE user_id = ?;

-- name: CreateAPIToken :one
INSERT INTO api_tokens (user_id, name, token_prefix, token_hash)
VALUES (?, ?, ?, ?)
RETURNING *;

-- name: ListAPITokensByUser :many
SELECT * FROM api_tokens
WHERE user_id = ?
ORDER BY created_at DESC, id DESC;

-- name: CountAPITokensByUser :one
SELECT COUNT(*) FROM api_tokens WHERE user_id = ?;

-- name: DeleteAPIToken :execrows
DELETE FROM api_tokens WHERE id = ? AND user_id = ?;

-- name: DeleteUserAPITokens :exec
DELETE FROM api_tokens WHERE user_id = ?;
