-- name: ListRecords :dynamicmany
-- @dynamic name
-- A condition after the first @dynamic one would be cut from the query text,
-- so generation must fail.
SELECT id, name FROM records
WHERE tenant_id = sqlc.arg(tenant_id)
  AND name = sqlc.arg(name)
  AND status <> 'archived';
