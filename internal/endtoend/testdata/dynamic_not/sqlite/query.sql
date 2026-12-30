-- name: ListOtherRecords :many
-- @dynamic name
SELECT id, name  FROM records
WHERE tenant_id = sqlc.arg(tenant_id)
    AND NOT name = sqlc.arg(name);
