-- name: PurgeRecords :execrows
-- PurgeRecords has an entirely optional WHERE, so it is guarded: with no
-- option set it returns ErrNoConditions instead of deleting every row.
-- @dynamic status
DELETE FROM records
WHERE status = sqlc.arg(status);

-- name: ArchiveAll :exec
-- @dynamic name
UPDATE records SET status = 'archived'
WHERE name = sqlc.arg(name);

-- name: RenameAll :many
-- @dynamic age
UPDATE records SET name = sqlc.arg(new_name)
WHERE age >= sqlc.arg(age)
RETURNING id, name;

-- name: DeleteOne :one
-- @dynamic name
DELETE FROM records
WHERE name = sqlc.arg(name)
RETURNING id;

-- name: DeleteRecords :execrows
-- DeleteRecords always filters by tenant, so it is not guarded.
-- @dynamic name
DELETE FROM records
WHERE tenant_id = sqlc.arg(tenant_id)
  AND name = sqlc.arg(name);

-- name: ListRecords :many
-- ListRecords is a SELECT, so an entirely optional WHERE is not guarded.
-- @dynamic name
SELECT id, name FROM records
WHERE name = sqlc.arg(name);
