-- name: CreateService :exec
INSERT INTO services (id, name, description, escalation_policy_id, urgency, status, created_at, updated_at)
VALUES (sqlc.arg(id), sqlc.arg(name), sqlc.arg(description), sqlc.arg(escalation_policy_id), sqlc.arg(urgency), sqlc.arg(status), sqlc.arg(created_at), sqlc.arg(updated_at));

-- name: GetService :one
SELECT id, name, description, escalation_policy_id, urgency, status, created_at, updated_at
FROM services
WHERE id = sqlc.arg(id);

-- name: ListServices :many
SELECT id, name, description, escalation_policy_id, urgency, status, created_at, updated_at
FROM services
WHERE id < sqlc.arg(before)
  AND (sqlc.arg(any_policy) OR escalation_policy_id IN (sqlc.slice(escalation_policy_ids)))
ORDER BY id DESC
LIMIT ?;

-- name: UpdateService :execrows
UPDATE services
SET name = sqlc.arg(name), description = sqlc.arg(description), escalation_policy_id = sqlc.arg(escalation_policy_id),
    urgency = sqlc.arg(urgency), status = sqlc.arg(status), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id);

-- name: DeleteService :execrows
DELETE FROM services
WHERE id = sqlc.arg(id);

-- name: CreateIntegration :exec
INSERT INTO integrations (id, service_id, name, type, key_version, previous_key_valid_until, status, created_at, updated_at)
VALUES (sqlc.arg(id), sqlc.arg(service_id), sqlc.arg(name), sqlc.arg(type), sqlc.arg(key_version), sqlc.narg(previous_key_valid_until), sqlc.arg(status), sqlc.arg(created_at), sqlc.arg(updated_at));

-- name: GetIntegration :one
SELECT id, service_id, name, type, key_version, previous_key_valid_until, status, created_at, updated_at
FROM integrations
WHERE id = sqlc.arg(id);

-- name: ListIntegrations :many
SELECT id, service_id, name, type, key_version, previous_key_valid_until, status, created_at, updated_at
FROM integrations
WHERE service_id = sqlc.arg(service_id) AND id < sqlc.arg(before)
ORDER BY id DESC
LIMIT ?;

-- name: UpdateIntegration :execrows
UPDATE integrations
SET name = sqlc.arg(name), status = sqlc.arg(status), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id);

-- name: DeleteIntegration :execrows
DELETE FROM integrations
WHERE id = sqlc.arg(id);

-- name: RotateIntegrationKey :execrows
UPDATE integrations
SET key_version = key_version + 1, previous_key_valid_until = sqlc.arg(previous_key_valid_until), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id);

-- name: PolicyInUse :one
SELECT EXISTS (
  SELECT 1 FROM services WHERE escalation_policy_id = sqlc.arg(escalation_policy_id)
) AS in_use;

-- name: GetIntegrationAndService :one
SELECT sqlc.embed(i), sqlc.embed(s)
FROM integrations AS i
JOIN services AS s ON s.id = i.service_id
WHERE i.id = sqlc.arg(id);

-- name: ServiceNames :many
SELECT id, name
FROM services
WHERE id IN (sqlc.slice(ids));
