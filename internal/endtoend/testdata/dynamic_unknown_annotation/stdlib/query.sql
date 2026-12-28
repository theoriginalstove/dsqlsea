-- name: ListRecords :many
-- @dynamic name
-- @dynamic-sorted name, created_at
-- An annotation that starts with @dynamic but is not one of the known ones is
-- a typo, so generation must fail instead of ignoring it.
SELECT id, name FROM records
WHERE tenant_id = sqlc.arg(tenant_id)
  AND name = sqlc.arg(name);
