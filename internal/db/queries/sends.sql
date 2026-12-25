-- name: CreateSend :execrows
-- Zero rows when a send with this id already exists (a retried request).
INSERT INTO sends (id, tenant_id, flow_id, status)
VALUES ($1, sqlc.narg('tenant_id'), $2, 'processing')
ON CONFLICT (id) DO NOTHING;

-- name: GetSend :one
SELECT id, tenant_id, flow_id, status, created_at FROM sends WHERE id = $1;

-- name: FinishSend :exec
UPDATE sends SET status = $2 WHERE id = $1;

-- name: DeleteSend :exec
DELETE FROM sends WHERE id = $1;

-- name: AddSendResult :exec
INSERT INTO send_results (send_id, position, receiver, channel, status, error_code, error,
                          provider, profile_id, provider_message_id)
VALUES ($1, $2, $3, $4, $5, sqlc.narg('error_code'), sqlc.narg('error'),
        sqlc.narg('provider'), sqlc.narg('profile_id'), sqlc.narg('provider_message_id'));

-- name: ListSendResults :many
SELECT id, send_id, position, receiver, channel, status, error_code, error, provider, profile_id,
       provider_message_id, updated_at, callback_due_at, callback_attempts
FROM send_results WHERE send_id = $1 ORDER BY position;

-- name: GetResultByProviderMessage :one
SELECT id, send_id, position, receiver, channel, status, error_code, error, provider, profile_id,
       provider_message_id, updated_at, callback_due_at, callback_attempts
FROM send_results WHERE provider = $1 AND provider_message_id = $2;

-- name: UpdateResultStatus :execrows
-- A final status (delivered, failed) never changes, and an unchanged status is
-- not reported again. A change queues a callback to nexxauth when wanted.
UPDATE send_results
SET status = $2, error_code = sqlc.narg('error_code'), error = sqlc.narg('error'), updated_at = now(),
    callback_due_at = CASE WHEN sqlc.arg('notify')::boolean THEN now() ELSE NULL END,
    callback_attempts = 0
WHERE id = $1 AND status NOT IN ('delivered', 'failed') AND status <> $2;

-- name: LeaseDueCallbacks :many
-- Takes up to sqlc.arg(batch) due callbacks and pushes their due time past the
-- lease, so another instance does not send them while this one is.
UPDATE send_results r
SET callback_due_at = now() + sqlc.arg('lease')::interval
FROM sends s
WHERE s.id = r.send_id
  AND r.id IN (SELECT id FROM send_results
               WHERE callback_due_at <= now()
               ORDER BY callback_due_at
               LIMIT sqlc.arg('batch')
               FOR UPDATE SKIP LOCKED)
RETURNING r.id, r.send_id, s.tenant_id, r.receiver, r.channel, r.status, r.error_code, r.updated_at,
          r.callback_attempts;

-- name: CompleteCallback :exec
UPDATE send_results SET callback_due_at = NULL WHERE id = $1;

-- name: RetryCallback :exec
UPDATE send_results
SET callback_attempts = callback_attempts + 1, callback_due_at = sqlc.arg('due_at')
WHERE id = $1;

-- name: PruneSends :execrows
DELETE FROM sends WHERE created_at < $1;
