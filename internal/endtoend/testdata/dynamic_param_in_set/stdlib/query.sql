-- name: UpdateStatus :exec
-- @dynamic status
-- Only WHERE conditions can be optional on an UPDATE. An optional SET column
-- is a separate feature, so generation must fail.
UPDATE records SET status = sqlc.arg(status)
WHERE tenant_id = sqlc.arg(tenant_id);
