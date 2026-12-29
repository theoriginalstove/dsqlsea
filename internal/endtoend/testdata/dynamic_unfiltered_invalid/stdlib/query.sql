-- name: ListRecords :many
SELECT id, name FROM records
WHERE tenant_id = sqlc.arg(tenant_id);
