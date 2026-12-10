-- name: MarkHandled :execrows
INSERT INTO handled_messages (id, created_at)
VALUES (@id, @created_at)
ON CONFLICT (id) DO NOTHING;

-- name: PurgeHandledMessages :execrows
DELETE FROM handled_messages
WHERE created_at < @before;

-- name: FindOpenIncident :one
SELECT id, number, service_id, dedup_key, title, status, urgency, version, created_at, updated_at, resolved_at, escalation_policy_id, escalation_policy_version, escalation_level, escalation_round, escalation_exhausted, acknowledged_at
FROM incidents
WHERE service_id = @service_id AND dedup_key = @dedup_key AND status <> 'resolved';

-- name: CreateIncident :one
INSERT INTO incidents (id, service_id, dedup_key, title, status, urgency, version, created_at, updated_at, resolved_at, escalation_policy_id, escalation_policy_version, escalation_level, escalation_round, escalation_exhausted, acknowledged_at)
VALUES (@id, @service_id, @dedup_key, @title, @status, @urgency, @version, @created_at, @updated_at, @resolved_at, @escalation_policy_id, @escalation_policy_version, @escalation_level, @escalation_round, @escalation_exhausted, @acknowledged_at)
RETURNING number;

-- name: UpdateIncident :execrows
UPDATE incidents
SET status = @status, resolved_at = @resolved_at, acknowledged_at = @acknowledged_at, escalation_level = @escalation_level, escalation_round = @escalation_round, escalation_exhausted = @escalation_exhausted, updated_at = @updated_at, version = @version
WHERE id = @id AND version = @previous_version;

-- name: GetIncident :one
SELECT id, number, service_id, dedup_key, title, status, urgency, version, created_at, updated_at, resolved_at, escalation_policy_id, escalation_policy_version, escalation_level, escalation_round, escalation_exhausted, acknowledged_at
FROM incidents
WHERE id = @id;

-- name: ListIncidents :many
SELECT id, number, service_id, dedup_key, title, status, urgency, version, created_at, updated_at, resolved_at, escalation_policy_id, escalation_policy_version, escalation_level, escalation_round, escalation_exhausted, acknowledged_at
FROM incidents
WHERE incidents.id < @before
  AND (cardinality(@statuses::text[]) = 0 OR status = ANY(@statuses::text[]))
  AND (coalesce(cardinality(@service_ids::uuid[]), 0) = 0 OR service_id = ANY(@service_ids::uuid[]))
  AND (coalesce(cardinality(@escalation_policy_ids::uuid[]), 0) = 0 OR escalation_policy_id = ANY(@escalation_policy_ids::uuid[]))
  AND (cardinality(@urgencies::text[]) = 0 OR urgency = ANY(@urgencies::text[]))
  AND (coalesce(cardinality(@paged_user_ids::uuid[]), 0) = 0 OR incidents.id IN (SELECT p.incident_id FROM incident_pages AS p WHERE p.user_id = ANY(@paged_user_ids::uuid[])))
  AND (coalesce(cardinality(@assignee_ids::uuid[]), 0) = 0 OR incidents.id IN (SELECT a.incident_id FROM incident_assignees AS a WHERE a.user_id = ANY(@assignee_ids::uuid[])))
  AND (sqlc.narg(created_after)::timestamptz IS NULL OR incidents.created_at > sqlc.narg(created_after)::timestamptz)
  AND (sqlc.narg(created_before)::timestamptz IS NULL OR incidents.created_at < sqlc.narg(created_before)::timestamptz)
ORDER BY id DESC
LIMIT @max_rows;

-- name: CreateAlert :exec
INSERT INTO alerts (id, incident_id, integration_id, service_id, dedup_key, status, summary, labels, received_at, created_at, source, instance, annotations)
VALUES (@id, @incident_id, @integration_id, @service_id, @dedup_key, @status, @summary, @labels, @received_at, @created_at, @source, @instance, @annotations);

-- name: CreateTimelineEntries :exec
INSERT INTO timeline_entries (id, incident_id, type, summary, details, created_at)
SELECT unnest(@ids::uuid[]), unnest(@incident_ids::uuid[]), unnest(@types::text[]), unnest(@summaries::text[]), unnest(@details::bytea[]), unnest(@created_ats::timestamptz[]);

-- name: ListTimeline :many
SELECT id, details
FROM timeline_entries
WHERE incident_id = @incident_id
ORDER BY id;

-- name: LatestFiringAt :one
SELECT COALESCE(max(received_at), 'epoch'::timestamptz)::timestamptz AS received_at
FROM alerts
WHERE incident_id = @incident_id AND status = 'firing';

-- name: OpenInstances :many
SELECT DISTINCT fired.instance::text AS instance
FROM alerts AS fired
WHERE fired.incident_id = @incident_id AND fired.status = 'firing' AND fired.instance IS NOT NULL
  AND fired.instance NOT IN (
    SELECT resolved.instance FROM alerts AS resolved
    WHERE resolved.incident_id = fired.incident_id AND resolved.status = 'resolved' AND resolved.instance IS NOT NULL
  );




-- name: DeleteTimers :exec
DELETE FROM scheduled_messages
WHERE incident_id = @incident_id AND kind = 'timer';

-- name: LockDueMessages :many
SELECT id, incident_id, kind, due_at, envelope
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




-- name: CreateScheduledMessages :exec
INSERT INTO scheduled_messages (id, incident_id, kind, due_at, envelope, created_at)
SELECT unnest(@ids::uuid[]), unnest(@incident_ids::uuid[]), unnest(@kinds::text[]), unnest(@due_ats::timestamptz[]), unnest(@envelopes::bytea[]), @created_at::timestamptz;

-- name: CreatePages :exec
INSERT INTO incident_pages (id, incident_id, user_id, created_at)
SELECT unnest(@ids::uuid[]), unnest(@incident_ids::uuid[]), unnest(@user_ids::uuid[]), @created_at::timestamptz;

-- name: PolicyOfIncident :one
SELECT i.escalation_policy_id, EXISTS (SELECT 1 FROM incident_pages AS p WHERE p.incident_id = i.id AND p.user_id = @user_id) AS paged
FROM incidents AS i
WHERE i.id = @id;

-- name: CountOpenIncidents :many
SELECT service_id, status, count(*)::bigint AS total
FROM incidents
WHERE status IN ('triggered', 'acknowledged')
  AND (coalesce(cardinality(@service_ids::uuid[]), 0) = 0 OR service_id = ANY(@service_ids::uuid[]))
  AND (coalesce(cardinality(@escalation_policy_ids::uuid[]), 0) = 0 OR escalation_policy_id = ANY(@escalation_policy_ids::uuid[]))
  AND (coalesce(cardinality(@urgencies::text[]), 0) = 0 OR urgency = ANY(@urgencies::text[]))
  AND (coalesce(cardinality(@paged_user_ids::uuid[]), 0) = 0 OR incidents.id IN (SELECT p.incident_id FROM incident_pages AS p WHERE p.user_id = ANY(@paged_user_ids::uuid[])))
  AND (coalesce(cardinality(@assignee_ids::uuid[]), 0) = 0 OR incidents.id IN (SELECT a.incident_id FROM incident_assignees AS a WHERE a.user_id = ANY(@assignee_ids::uuid[])))
  AND (sqlc.narg(created_after)::timestamptz IS NULL OR incidents.created_at > sqlc.narg(created_after)::timestamptz)
  AND (sqlc.narg(created_before)::timestamptz IS NULL OR incidents.created_at < sqlc.narg(created_before)::timestamptz)
GROUP BY service_id, status;

-- name: DeleteAssignees :exec
DELETE FROM incident_assignees
WHERE incident_id = @incident_id;

-- name: DeleteAssigneesAmong :exec
DELETE FROM incident_assignees
WHERE incident_id = @incident_id AND user_id = ANY(@user_ids::uuid[]);

-- name: CreateAssignees :exec
INSERT INTO incident_assignees (id, incident_id, user_id, created_at)
SELECT unnest(@ids::uuid[]), @incident_id::uuid, unnest(@user_ids::uuid[]), @created_at::timestamptz;

-- name: AssigneesOf :many
SELECT incident_id, user_id
FROM incident_assignees
WHERE incident_id = ANY(@incident_ids::uuid[])
ORDER BY incident_id, id;

-- name: CreateIncidentRole :exec
INSERT INTO incident_roles (id, name, description, created_at, updated_at)
VALUES (@id, @name, @description, @created_at, @updated_at);

-- name: GetIncidentRole :one
SELECT id, name, description, created_at, updated_at
FROM incident_roles
WHERE id = @id;

-- name: ListIncidentRoles :many
SELECT id, name, description, created_at, updated_at
FROM incident_roles
WHERE id < @before
ORDER BY id DESC
LIMIT @max_rows;

-- name: UpdateIncidentRole :execrows
UPDATE incident_roles
SET name = @name, description = @description, updated_at = @updated_at
WHERE id = @id;

-- name: DeleteIncidentRole :execrows
DELETE FROM incident_roles
WHERE id = @id;

-- name: DeleteRoleHolder :exec
DELETE FROM incident_role_holders
WHERE incident_id = @incident_id AND role_id = @role_id;

-- name: CreateRoleHolder :exec
INSERT INTO incident_role_holders (id, incident_id, role_id, user_id, created_at)
VALUES (@id, @incident_id, @role_id, @user_id, @created_at);

-- name: RoleHoldersOf :many
SELECT h.role_id, r.name AS role_name, h.user_id
FROM incident_role_holders AS h
JOIN incident_roles AS r ON r.id = h.role_id
WHERE h.incident_id = @incident_id
ORDER BY r.id;

-- name: RoleOnIncident :one
SELECT r.id, r.name, r.description, r.created_at, r.updated_at,
  coalesce(h.user_id::text, '')::text AS holder_id,
  EXISTS (SELECT 1 FROM incident_pages AS p WHERE p.incident_id = @incident_id AND p.user_id = sqlc.narg(user_id)::uuid) AS paged
FROM incident_roles AS r
LEFT JOIN incident_role_holders AS h ON h.role_id = r.id AND h.incident_id = @incident_id
WHERE r.id = @role_id;
