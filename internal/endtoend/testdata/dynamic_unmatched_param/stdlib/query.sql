-- name: ListRecords :many
-- @dynamic nmae
-- An annotation that names no parameter of the query is a mistake, so
-- generation must fail instead of ignoring it.
SELECT id, name FROM records
WHERE tenant_id = sqlc.arg(tenant_id)
  AND name = sqlc.arg(name);
