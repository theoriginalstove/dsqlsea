-- name: ListRecordsPage :dynamicmany
-- ListRecordsPage pages through a tenant's records, newest first. The page
-- size and offset are required arguments, bound after the optional filter.
-- @dynamic name
SELECT id, name, age, created_at FROM records
WHERE tenant_id = sqlc.arg(tenant_id)
  AND name = sqlc.arg(name)
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(page_size) OFFSET sqlc.arg(page_offset);

-- name: ListRecordsCapped :dynamicmany
-- ListRecordsCapped returns every match unless the caller sets MaxRows: the
-- LIMIT clause is left out when it is unset.
-- @dynamic name
-- @dynamic max_rows
SELECT id, name, age, created_at FROM records
WHERE tenant_id = sqlc.arg(tenant_id)
  AND name = sqlc.arg(name)
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(max_rows);

-- name: ListRecordsSortedCapped :dynamicmany
-- ListRecordsSortedCapped has no optional filter: only the sort and the
-- optional LIMIT are decided at run time. The LIMIT follows the caller's
-- ORDER BY.
-- @dynamic max_rows
-- @dynamic-sort name, age, created_at
SELECT id, name, age, created_at FROM records
WHERE tenant_id = sqlc.arg(tenant_id)
LIMIT sqlc.arg(max_rows);

-- name: ListNamedRecords :dynamicmany
-- ListNamedRecords has an entirely optional WHERE and one required argument,
-- the limit. An argument named n would collide with the generated placeholder
-- counter, so it is emitted as n_.
-- @dynamic name
SELECT id, name, age, created_at FROM records
WHERE name = sqlc.arg(name)
ORDER BY id
LIMIT sqlc.arg(n);

-- name: GetRecordAt :dynamicone
-- GetRecordAt returns the record at a position in a tenant's newest-first
-- list. The literal LIMIT stays static; the OFFSET after it is a required
-- argument.
-- @dynamic name
SELECT id, name, age, created_at FROM records
WHERE tenant_id = sqlc.arg(tenant_id)
  AND name = sqlc.arg(name)
ORDER BY created_at DESC, id DESC
LIMIT 1 OFFSET sqlc.arg(skip);
