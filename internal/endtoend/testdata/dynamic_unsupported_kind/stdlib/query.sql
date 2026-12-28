-- name: DeleteRecords :batchexec
-- @dynamic name
-- Dynamic annotations only work on the query kinds that have a dynamic code
-- path, so generation must fail instead of producing a static query.
DELETE FROM records
WHERE tenant_id = sqlc.arg(tenant_id)
  AND name = sqlc.arg(name);
