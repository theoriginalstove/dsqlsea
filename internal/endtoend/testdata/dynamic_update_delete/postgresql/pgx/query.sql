-- name: ArchiveRecords :exec
-- ArchiveRecords sets a status on a tenant's records, optionally only those
-- with a given name or at least a given age.
-- @dynamic name
-- @dynamic age
UPDATE records SET status = sqlc.arg(status)
WHERE tenant_id = sqlc.arg(tenant_id)
  AND name = sqlc.arg(name)
  AND age >= sqlc.arg(age);

-- name: DeleteRecords :execrows
-- DeleteRecords deletes a tenant's records, optionally narrowed by name or by
-- a list of ids, and reports how many rows went.
-- @dynamic name
-- @dynamic ids
DELETE FROM records
WHERE tenant_id = sqlc.arg(tenant_id)
  AND name = sqlc.arg(name)
  AND id IN (sqlc.slice(ids));

-- name: PurgeRecords :execrows
-- PurgeRecords has an entirely optional WHERE: with no option set it deletes
-- every row.
-- @dynamic status
DELETE FROM records
WHERE status = sqlc.arg(status);

-- name: RenameRecords :many
-- RenameRecords keeps its RETURNING clause after the optional condition.
-- @dynamic age
UPDATE records SET name = sqlc.arg(new_name)
WHERE tenant_id = sqlc.arg(tenant_id)
  AND age >= sqlc.arg(age)
RETURNING id, name;

-- name: DeleteRecord :one
-- @dynamic name
DELETE FROM records
WHERE tenant_id = sqlc.arg(tenant_id)
  AND name = sqlc.arg(name)
RETURNING id;
