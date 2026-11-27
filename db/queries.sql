-- name: CreateURL :one
INSERT INTO urls (
    short_code, original_url, is_custom, expires_at, title, description,
    redirect_status, password_hash, owner_id
)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING *;

-- name: GetByCode :one
SELECT * FROM urls WHERE short_code = ?;

-- name: DeleteByCode :execrows
DELETE FROM urls WHERE short_code = ?;

-- name: ListURLs :many
SELECT * FROM urls ORDER BY id DESC LIMIT ? OFFSET ?;

-- name: ListURLsByOwner :many
SELECT * FROM urls WHERE owner_id = ? ORDER BY id DESC LIMIT ? OFFSET ?;

-- name: CountURLs :one
SELECT COUNT(*) FROM urls;

-- name: CountURLsByOwner :one
SELECT COUNT(*) FROM urls WHERE owner_id = ?;

-- name: TotalClicks :one
SELECT CAST(COALESCE(SUM(click_count), 0) AS INTEGER) FROM urls;

-- name: IncrementClicks :exec
UPDATE urls SET click_count = click_count + 1 WHERE short_code = ?;

-- name: UpdateURL :one
UPDATE urls
SET expires_at = ?, redirect_status = ?, password_hash = ?
WHERE short_code = ?
RETURNING *;

-- name: UpdateExpiry :one
UPDATE urls SET expires_at = ? WHERE short_code = ? RETURNING *;

-- name: DeleteExpired :execrows
DELETE FROM urls WHERE id IN (
    SELECT id FROM urls
    WHERE expires_at IS NOT NULL AND expires_at < datetime('now')
    LIMIT ?
);

-- name: GetCounter :one
SELECT value FROM counter WHERE id = 1;

-- name: IncrementCounter :one
UPDATE counter SET value = value + 1 WHERE id = 1 RETURNING value;

-- name: CreateUser :one
INSERT INTO users (email, password_hash, role)
VALUES (?, ?, ?)
RETURNING *;

-- name: GetUserByEmail :one
SELECT * FROM users WHERE email = ?;

-- name: GetUserByID :one
SELECT * FROM users WHERE id = ?;

-- name: ListUsers :many
SELECT * FROM users ORDER BY id DESC LIMIT ? OFFSET ?;

-- name: CountUsers :one
SELECT COUNT(*) FROM users;

-- name: CountAdmins :one
SELECT COUNT(*) FROM users WHERE role = 'admin' AND is_active = 1;

-- name: UpdateUserPassword :exec
UPDATE users SET password_hash = ?, updated_at = datetime('now') WHERE id = ?;

-- name: UpdateUserRole :exec
UPDATE users SET role = ?, updated_at = datetime('now') WHERE id = ?;

-- name: SetUserActive :exec
UPDATE users SET is_active = ?, updated_at = datetime('now') WHERE id = ?;

-- name: DeleteUser :execrows
DELETE FROM users WHERE id = ?;

-- name: CreateSession :exec
INSERT INTO sessions (token_hash, user_id, csrf_token, expires_at)
VALUES (?, ?, ?, ?);

-- name: GetSession :one
SELECT * FROM sessions WHERE token_hash = ?;

-- name: DeleteSession :exec
DELETE FROM sessions WHERE token_hash = ?;

-- name: DeleteUserSessions :exec
DELETE FROM sessions WHERE user_id = ?;

-- name: DeleteExpiredSessions :execrows
DELETE FROM sessions WHERE expires_at < datetime('now');

-- name: CountSessions :one
SELECT COUNT(*) FROM sessions WHERE expires_at >= datetime('now');

-- name: GetSetting :one
SELECT value FROM settings WHERE key = ?;

-- name: ListSettings :many
SELECT key, value FROM settings;

-- name: UpsertSetting :exec
INSERT INTO settings (key, value) VALUES (?, ?)
ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = datetime('now');
