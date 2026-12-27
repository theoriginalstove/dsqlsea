-- name: ListBad :dynamicmany
-- @dynamic name
-- @dynamic-sort name, created_at
-- A static ORDER BY and @dynamic-sort would both write the ORDER BY clause, so
-- generation must fail rather than pick one or emit two.
SELECT id, name, created_at FROM records
WHERE tenant_id = sqlc.arg(tenant_id)
  AND name = sqlc.arg(name)
ORDER BY created_at DESC
LIMIT 50;
