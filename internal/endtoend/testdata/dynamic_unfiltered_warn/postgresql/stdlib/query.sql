-- name: PurgeRecords :execrows
-- PurgeRecords has an entirely optional WHERE. With the option set to warn,
-- generation prints a warning and the code is the same as without it.
-- @dynamic status
DELETE FROM records
WHERE status = sqlc.arg(status);

-- name: DeleteRecords :execrows
-- DeleteRecords always filters by tenant.
-- @dynamic name
DELETE FROM records
WHERE tenant_id = sqlc.arg(tenant_id)
  AND name = sqlc.arg(name);
