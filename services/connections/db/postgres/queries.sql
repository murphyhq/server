-- name: CreateConnection :exec
INSERT INTO connections (id, name, type, settings, secret, status, problem, created_at, updated_at)
VALUES (@id, @name, @type, @settings, @secret, @status, '', @created_at, @updated_at);

-- name: GetConnection :one
SELECT id, name, type, settings, secret, status, problem, checked_at, created_at, updated_at
FROM connections
WHERE id = @id;

-- name: ListConnections :many
SELECT id, name, type, settings, secret, status, problem, checked_at, created_at, updated_at
FROM connections
WHERE id < @before
ORDER BY id DESC
LIMIT @max_rows;

-- name: AllConnections :many
SELECT id, name, type, settings, secret, status, problem, checked_at, created_at, updated_at
FROM connections;

-- name: UpdateConnection :execrows
UPDATE connections
SET name = @name, type = @type, settings = @settings, secret = @secret,
  status = @status, problem = '', checked_at = NULL, updated_at = @updated_at
WHERE id = @id;

-- name: DeleteConnection :execrows
DELETE FROM connections
WHERE id = @id;

-- name: RecordCheck :exec
UPDATE connections
SET status = @status, problem = @problem, checked_at = @checked_at
WHERE id = @id AND updated_at = @updated_at;
