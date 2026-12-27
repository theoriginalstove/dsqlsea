-- name: ListRecords :dynamicmany
-- @dynamic name
-- @dynamic age
-- @dynamic-sort name, age, created_at
SELECT id, name, age, created_at FROM records
WHERE tenant_id = sqlc.arg(tenant_id)
  AND name = sqlc.arg(name)
  AND age > sqlc.arg(age);

-- name: SearchRecords :dynamicmany
-- @dynamic pattern
SELECT id, name, age, created_at FROM records
WHERE tenant_id = sqlc.arg(tenant_id)
  AND name LIKE sqlc.arg(pattern);

-- name: FilterRecords :dynamicmany
-- @dynamic ids
SELECT id, name, age, created_at FROM records
WHERE tenant_id = sqlc.arg(tenant_id)
  AND id IN (sqlc.slice(ids));

-- name: ListActiveRecords :dynamicmany
-- ListActiveRecords returns a tenant's records for a given status, optionally
-- narrowed by an exact name and a minimum age, and optionally ordered.
-- @dynamic name
-- @dynamic age
-- @dynamic-sort name, age, created_at
SELECT id, name, age, status, created_at FROM records
WHERE tenant_id = sqlc.arg(tenant_id)
  AND status = sqlc.arg(status)
  AND name = sqlc.arg(name)
  AND age >= sqlc.arg(age);

-- name: GetRecord :dynamicone
-- GetRecord returns a single tenant record, optionally narrowed by an exact
-- name and a minimum age. QueryRow yields the first matching row.
-- @dynamic name
-- @dynamic age
SELECT id, name, age, created_at FROM records
WHERE tenant_id = sqlc.arg(tenant_id)
  AND name = sqlc.arg(name)
  AND age >= sqlc.arg(age);

-- name: SearchContacts :dynamicmany
-- @dynamic name
-- @dynamic status
SELECT id, name, age, status, created_at FROM records
WHERE tenant_id = sqlc.arg(tenant_id)
  AND (name = sqlc.arg(name) OR status = sqlc.arg(status));

-- name: ExcludeContacts :dynamicmany
-- @dynamic name
-- @dynamic status
SELECT id, name, age, status, created_at FROM records
WHERE tenant_id = sqlc.arg(tenant_id)
  AND NOT (name = sqlc.arg(name) OR status = sqlc.arg(status));

-- name: ListRecentRecords :dynamicmany
-- ListRecentRecords returns a tenant's newest records, optionally narrowed by
-- an exact name, one page at a time.
-- @dynamic name
SELECT id, name, age, created_at FROM records
WHERE tenant_id = sqlc.arg(tenant_id)
  AND name = sqlc.arg(name)
ORDER BY created_at DESC, id DESC
LIMIT 50;

-- name: ListSortedRecords :dynamicmany
-- ListSortedRecords keeps its static LIMIT after the caller's ORDER BY.
-- @dynamic name
-- @dynamic-sort name, age, created_at
SELECT id, name, age, created_at FROM records
WHERE tenant_id = sqlc.arg(tenant_id)
  AND name = sqlc.arg(name)
LIMIT 50;

-- name: GetNewestRecord :dynamicone
-- GetNewestRecord returns a tenant's newest record, optionally narrowed by an
-- exact name.
-- @dynamic name
SELECT id, name, age, created_at FROM records
WHERE tenant_id = sqlc.arg(tenant_id)
  AND name = sqlc.arg(name)
ORDER BY created_at DESC, id DESC
LIMIT 1;

-- name: CountRecordsByStatus :dynamicmany
-- CountRecordsByStatus counts a tenant's records per status, optionally only
-- those at or above a minimum age. The GROUP BY and HAVING go before the
-- caller's ORDER BY, the LIMIT after it.
-- @dynamic age
-- @dynamic-sort status
SELECT status, count(*) AS total FROM records
WHERE tenant_id = sqlc.arg(tenant_id)
  AND age >= sqlc.arg(age)
GROUP BY status
HAVING count(*) > 1
LIMIT 10;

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
