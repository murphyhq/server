-- name: CreateSchedule :exec
INSERT INTO schedules (id, name, time_zone, created_at, updated_at)
VALUES (@id, @name, @time_zone, @created_at, @updated_at);

-- name: GetSchedule :one
SELECT id, name, time_zone, created_at, updated_at
FROM schedules
WHERE id = @id;

-- name: ListSchedules :many
SELECT s.id, s.name, s.time_zone, s.created_at, s.updated_at
FROM schedules AS s
WHERE s.id < @before AND (sqlc.narg(team_id)::uuid IS NULL OR EXISTS (SELECT 1 FROM schedule_teams AS st WHERE st.schedule_id = s.id AND st.team_id = sqlc.narg(team_id)))
ORDER BY s.id DESC
LIMIT @max_rows;

-- name: UpdateSchedule :execrows
UPDATE schedules
SET name = @name, time_zone = @time_zone, updated_at = @updated_at
WHERE id = @id;

-- name: DeleteSchedule :execrows
DELETE FROM schedules
WHERE id = @id;

-- name: DeleteScheduleTeams :exec
DELETE FROM schedule_teams
WHERE schedule_id = @schedule_id;

-- name: CreateScheduleTeams :exec
INSERT INTO schedule_teams (id, schedule_id, team_id, created_at)
SELECT unnest(@ids::uuid[]), @schedule_id::uuid, unnest(@team_ids::uuid[]), @created_at::timestamptz;

-- name: ListScheduleTeams :many
SELECT schedule_id, team_id
FROM schedule_teams
WHERE schedule_id = ANY(@schedule_ids::uuid[])
ORDER BY schedule_id, team_id;

-- name: DeleteLayers :exec
DELETE FROM layers
WHERE schedule_id = @schedule_id;

-- name: CreateLayers :exec
INSERT INTO layers (id, schedule_id, position, name, turn_length_seconds, starts_at, created_at)
SELECT unnest(@ids::uuid[]), @schedule_id::uuid, unnest(@positions::integer[]), unnest(@names::text[]), unnest(@turn_length_seconds::bigint[]), unnest(@starts_at::timestamptz[]), @created_at::timestamptz;

-- name: CreateLayerParticipants :exec
INSERT INTO layer_participants (id, layer_id, position, user_id, created_at)
SELECT unnest(@ids::uuid[]), unnest(@layer_ids::uuid[]), unnest(@positions::integer[]), unnest(@user_ids::uuid[]), @created_at::timestamptz;

-- name: ListLayers :many
SELECT id, schedule_id, position, name, turn_length_seconds, starts_at
FROM layers
WHERE schedule_id = ANY(@schedule_ids::uuid[])
ORDER BY schedule_id, position;

-- name: ListLayerParticipants :many
SELECT lp.layer_id, lp.user_id
FROM layer_participants AS lp
JOIN layers AS l ON l.id = lp.layer_id
WHERE l.schedule_id = ANY(@schedule_ids::uuid[])
ORDER BY lp.layer_id, lp.position;

-- name: CreateOverride :exec
INSERT INTO overrides (id, schedule_id, user_id, starts_at, ends_at, created_at, updated_at)
VALUES (@id, @schedule_id, @user_id, @starts_at, @ends_at, @created_at, @updated_at);

-- name: ListOverrides :many
SELECT id, schedule_id, user_id, starts_at, ends_at, created_at, updated_at
FROM overrides
WHERE schedule_id = @schedule_id AND ends_at > @ends_after
ORDER BY starts_at, id;

-- name: DeleteOverride :execrows
DELETE FROM overrides
WHERE id = @id;

-- name: ScheduleNames :many
SELECT id, name
FROM schedules
WHERE id = ANY(@ids::uuid[]);

-- name: GetSchedules :many
SELECT id, name, time_zone, created_at, updated_at
FROM schedules
WHERE id = ANY(@ids::uuid[]);

-- name: ListOverridesDuring :many
SELECT id, schedule_id, user_id, starts_at, ends_at, created_at, updated_at
FROM overrides
WHERE schedule_id = ANY(@schedule_ids::uuid[]) AND starts_at <= @starts_by AND ends_at > @ends_after
ORDER BY schedule_id, starts_at, id;

-- name: GetOverride :one
SELECT id, schedule_id, user_id, starts_at, ends_at, created_at, updated_at
FROM overrides
WHERE id = @id;

-- name: TeamsOfSchedule :many
SELECT s.id, st.team_id
FROM schedules AS s
LEFT JOIN schedule_teams AS st ON st.schedule_id = s.id
WHERE s.id = @id;

-- name: SchedulesOfUsers :many
SELECT l.schedule_id
FROM layer_participants AS p
JOIN layers AS l ON l.id = p.layer_id
WHERE p.user_id = ANY(@user_ids::uuid[]) AND l.schedule_id < @before
UNION
SELECT o.schedule_id
FROM overrides AS o
WHERE o.user_id = ANY(@user_ids::uuid[]) AND o.starts_at <= @starts_by AND o.ends_at > @ends_after AND o.schedule_id < @before
ORDER BY schedule_id DESC
LIMIT @max_rows;

-- name: ListAllSchedules :many
SELECT id, name, time_zone, created_at, updated_at
FROM schedules
ORDER BY id;

-- name: CreateScheduledMessage :exec
INSERT INTO scheduled_messages (id, due_at, envelope, created_at)
VALUES (@id, @due_at, @envelope, @created_at);

-- name: LockDueMessages :many
SELECT id, due_at, envelope
FROM scheduled_messages
WHERE due_at <= @now AND (claimed_until IS NULL OR claimed_until <= @claims_expire_by)
ORDER BY due_at, id
LIMIT @max_rows
FOR UPDATE SKIP LOCKED;

-- name: ClaimMessages :exec
UPDATE scheduled_messages
SET claimed_until = @claimed_until
WHERE id = ANY(@ids::uuid[]);

-- name: DeleteMessages :exec
DELETE FROM scheduled_messages
WHERE id = ANY(@ids::uuid[]);

-- name: SearchSchedules :many
SELECT s.id, s.name, s.time_zone, s.created_at, s.updated_at
FROM schedules AS s
WHERE s.id < @before AND s.name ILIKE @pattern AND (sqlc.narg(team_id)::uuid IS NULL OR EXISTS (SELECT 1 FROM schedule_teams AS st WHERE st.schedule_id = s.id AND st.team_id = sqlc.narg(team_id)))
ORDER BY s.id DESC
LIMIT @max_rows;
