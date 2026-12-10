-- name: CreateConnection :exec
INSERT INTO connections (id, name, type, settings, secret, status, problem, created_at, updated_at)
VALUES (sqlc.arg(id), sqlc.arg(name), sqlc.arg(type), sqlc.arg(settings), sqlc.arg(secret), sqlc.arg(status), '', sqlc.arg(created_at), sqlc.arg(updated_at));

-- name: GetConnection :one
SELECT id, name, type, settings, secret, status, problem, checked_at, created_at, updated_at
FROM connections
WHERE id = sqlc.arg(id);

-- name: ListConnections :many
SELECT id, name, type, settings, secret, status, problem, checked_at, created_at, updated_at
FROM connections
WHERE id < sqlc.arg(before)
ORDER BY id DESC
LIMIT ?;

-- name: AllConnections :many
SELECT id, name, type, settings, secret, status, problem, checked_at, created_at, updated_at
FROM connections;

-- name: UpdateConnection :execrows
UPDATE connections
SET name = sqlc.arg(name), type = sqlc.arg(type), settings = sqlc.arg(settings), secret = sqlc.arg(secret),
  status = sqlc.arg(status), problem = '', checked_at = NULL, updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id);

-- name: DeleteConnection :execrows
DELETE FROM connections
WHERE id = sqlc.arg(id);

-- name: RecordCheck :exec
UPDATE connections
SET status = sqlc.arg(status), problem = sqlc.arg(problem), checked_at = sqlc.arg(checked_at)
WHERE id = sqlc.arg(id) AND updated_at = sqlc.arg(updated_at);
