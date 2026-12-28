-- name: RenameRecords :many
-- @dynamic name
-- @dynamic-sort name, created_at
-- A run-time ORDER BY only makes sense on a SELECT, so generation must fail.
UPDATE records SET status = sqlc.arg(status)
WHERE tenant_id = sqlc.arg(tenant_id)
  AND name = sqlc.arg(name)
RETURNING id, name;
