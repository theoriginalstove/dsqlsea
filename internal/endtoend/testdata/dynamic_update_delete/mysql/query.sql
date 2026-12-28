-- name: ArchiveRecords :exec
-- ArchiveRecords keeps its ORDER BY and LIMIT after the optional condition.
-- @dynamic name
UPDATE records SET status = sqlc.arg(status)
WHERE tenant_id = sqlc.arg(tenant_id)
  AND name = sqlc.arg(name)
ORDER BY id
LIMIT 10;

-- name: DeleteRecords :execrows
-- DeleteRecords takes a required row limit after the optional condition.
-- @dynamic name
DELETE FROM records
WHERE tenant_id = ?
  AND name = ?
LIMIT ?;
