-- name: CreateSchedule :exec
INSERT INTO schedules (id, name, time_zone, created_at, updated_at)
VALUES (sqlc.arg(id), sqlc.arg(name), sqlc.arg(time_zone), sqlc.arg(created_at), sqlc.arg(updated_at));

-- name: GetSchedule :one
SELECT id, name, time_zone, created_at, updated_at
FROM schedules
WHERE id = sqlc.arg(id);

-- name: ListSchedules :many
SELECT s.id, s.name, s.time_zone, s.created_at, s.updated_at
FROM schedules AS s
WHERE s.id < sqlc.arg(before) AND (sqlc.narg(team_id) IS NULL OR EXISTS (SELECT 1 FROM schedule_teams AS st WHERE st.schedule_id = s.id AND st.team_id = sqlc.narg(team_id)))
ORDER BY s.id DESC
LIMIT ?;

-- name: UpdateSchedule :execrows
UPDATE schedules
SET name = sqlc.arg(name), time_zone = sqlc.arg(time_zone), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id);

-- name: DeleteSchedule :execrows
DELETE FROM schedules
WHERE id = sqlc.arg(id);

-- name: DeleteScheduleTeams :exec
DELETE FROM schedule_teams
WHERE schedule_id = sqlc.arg(schedule_id);

-- name: ListScheduleTeams :many
SELECT schedule_id, team_id
FROM schedule_teams
WHERE schedule_id IN (sqlc.slice(schedule_ids))
ORDER BY schedule_id, team_id;

-- name: DeleteLayers :exec
DELETE FROM layers
WHERE schedule_id = sqlc.arg(schedule_id);

-- name: ListLayers :many
SELECT id, schedule_id, position, name, turn_length_seconds, starts_at
FROM layers
WHERE schedule_id IN (sqlc.slice(schedule_ids))
ORDER BY schedule_id, position;

-- name: ListLayerParticipants :many
SELECT lp.layer_id, lp.user_id
FROM layer_participants AS lp
JOIN layers AS l ON l.id = lp.layer_id
WHERE l.schedule_id IN (sqlc.slice(schedule_ids))
ORDER BY lp.layer_id, lp.position;

-- name: CreateOverride :exec
INSERT INTO overrides (id, schedule_id, user_id, starts_at, ends_at, created_at, updated_at)
VALUES (sqlc.arg(id), sqlc.arg(schedule_id), sqlc.arg(user_id), sqlc.arg(starts_at), sqlc.arg(ends_at), sqlc.arg(created_at), sqlc.arg(updated_at));

-- name: ListOverrides :many
SELECT id, schedule_id, user_id, starts_at, ends_at, created_at, updated_at
FROM overrides
WHERE schedule_id = sqlc.arg(schedule_id) AND ends_at > sqlc.arg(ends_after)
ORDER BY starts_at, id;

-- name: DeleteOverride :execrows
DELETE FROM overrides
WHERE id = sqlc.arg(id);

-- name: ScheduleNames :many
SELECT id, name
FROM schedules
WHERE id IN (sqlc.slice(ids));

-- name: GetSchedules :many
SELECT id, name, time_zone, created_at, updated_at
FROM schedules
WHERE id IN (sqlc.slice(ids));

-- name: ListOverridesDuring :many
SELECT id, schedule_id, user_id, starts_at, ends_at, created_at, updated_at
FROM overrides
WHERE schedule_id IN (sqlc.slice(schedule_ids)) AND starts_at <= sqlc.arg(starts_by) AND ends_at > sqlc.arg(ends_after)
ORDER BY schedule_id, starts_at, id;

-- name: GetOverride :one
SELECT id, schedule_id, user_id, starts_at, ends_at, created_at, updated_at
FROM overrides
WHERE id = sqlc.arg(id);

-- name: TeamsOfSchedule :many
SELECT s.id, st.team_id
FROM schedules AS s
LEFT JOIN schedule_teams AS st ON st.schedule_id = s.id
WHERE s.id = sqlc.arg(id);

-- name: SchedulesOfUsers :many
SELECT l.schedule_id
FROM layer_participants AS p
JOIN layers AS l ON l.id = p.layer_id
WHERE p.user_id IN (sqlc.slice(participants)) AND l.schedule_id < sqlc.arg(before)
UNION
SELECT o.schedule_id
FROM overrides AS o
WHERE o.user_id IN (sqlc.slice(covering)) AND o.starts_at <= sqlc.arg(starts_by) AND o.ends_at > sqlc.arg(ends_after) AND o.schedule_id < sqlc.arg(before)
ORDER BY schedule_id DESC
LIMIT ?;

-- name: ListAllSchedules :many
SELECT id, name, time_zone, created_at, updated_at
FROM schedules
ORDER BY id;

-- name: CreateScheduledMessage :exec
INSERT INTO scheduled_messages (id, due_at, envelope, created_at)
VALUES (sqlc.arg(id), sqlc.arg(due_at), sqlc.arg(envelope), sqlc.arg(created_at));

-- name: LockDueMessages :many
SELECT id, due_at, envelope
FROM scheduled_messages
WHERE due_at <= sqlc.arg(now) AND (claimed_until IS NULL OR claimed_until <= sqlc.arg(claims_expire_by))
ORDER BY due_at, id
LIMIT ?
FOR UPDATE SKIP LOCKED;

-- name: ClaimMessages :exec
UPDATE scheduled_messages
SET claimed_until = sqlc.arg(claimed_until)
WHERE id IN (sqlc.slice(ids));

-- name: DeleteMessages :exec
DELETE FROM scheduled_messages
WHERE id IN (sqlc.slice(ids));

-- name: SearchSchedules :many
SELECT s.id, s.name, s.time_zone, s.created_at, s.updated_at
FROM schedules AS s
WHERE s.id < sqlc.arg(before) AND s.name COLLATE utf8mb4_0900_ai_ci LIKE sqlc.arg(pattern) AND (sqlc.narg(team_id) IS NULL OR EXISTS (SELECT 1 FROM schedule_teams AS st WHERE st.schedule_id = s.id AND st.team_id = sqlc.narg(team_id)))
ORDER BY s.id DESC
LIMIT ?;
