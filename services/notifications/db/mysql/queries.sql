-- name: MarkHandled :execrows
INSERT IGNORE INTO handled_messages (id, created_at)
VALUES (sqlc.arg(id), sqlc.arg(created_at));

-- name: PurgeHandledMessages :execrows
DELETE FROM handled_messages
WHERE created_at < sqlc.arg(before);

-- name: CreatePage :exec
INSERT INTO pages (id, incident_id, escalation_level, escalation_round, created_at)
VALUES (sqlc.arg(id), sqlc.arg(incident_id), sqlc.arg(escalation_level), sqlc.arg(escalation_round), sqlc.arg(created_at));

-- name: UpdateNotificationOutcome :exec
UPDATE notifications
SET status = sqlc.arg(status), failure = sqlc.narg(failure), sent_at = sqlc.narg(sent_at), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id);

-- name: RecipientsOf :many
SELECT DISTINCT user_id
FROM page_recipients
WHERE incident_id = sqlc.arg(incident_id)
ORDER BY user_id;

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

-- name: CancelWaitingNotifications :exec
UPDATE notifications n
JOIN scheduled_messages m ON m.waiting_notification_id = n.id
SET n.status = 'cancelled', n.updated_at = sqlc.arg(at)
WHERE m.waiting_incident_id = sqlc.arg(incident_id) AND (m.claimed_until IS NULL OR m.claimed_until <= sqlc.arg(claims_expire_by));

-- name: DeleteWaitingMessages :exec
DELETE FROM scheduled_messages
WHERE waiting_incident_id = sqlc.arg(incident_id) AND (claimed_until IS NULL OR claimed_until <= sqlc.arg(claims_expire_by));

-- name: DeleteMessages :exec
DELETE FROM scheduled_messages
WHERE id IN (sqlc.slice(ids));

-- name: ListTestNotifications :many
SELECT id, contact_method_id, channel, status, failure, created_at
FROM notifications
WHERE subject = 'test' AND subject_id = sqlc.arg(test_id) AND user_id = sqlc.arg(user_id)
ORDER BY id;

-- name: StartShiftCheck :exec
INSERT IGNORE INTO shift_check (checked_until, updated_at)
VALUES (sqlc.arg(at), sqlc.arg(at));

-- name: GetShiftCheck :one
SELECT checked_until
FROM shift_check;

-- name: AdvanceShiftCheck :execrows
UPDATE shift_check
SET checked_until = sqlc.arg(checked_until), updated_at = sqlc.arg(checked_until)
WHERE checked_until = sqlc.arg(previously);
