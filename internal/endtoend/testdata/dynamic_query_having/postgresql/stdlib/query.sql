-- name: CountByStatus :dynamicmany
-- @dynamic name
-- @dynamic min_total
-- An optional HAVING condition next to an optional WHERE condition.
SELECT status, count(*) AS total FROM records
WHERE tenant_id = sqlc.arg(tenant_id)
  AND name = sqlc.arg(name)
GROUP BY status
HAVING count(*) > sqlc.arg(min_total)::bigint;

-- name: CountByStatusAtLeast :dynamicmany
-- @dynamic name
-- A required HAVING parameter is a function argument, bound after the
-- optional WHERE conditions.
SELECT status, count(*) AS total FROM records
WHERE tenant_id = sqlc.arg(tenant_id)
  AND name = sqlc.arg(name)
GROUP BY status
HAVING count(*) >= sqlc.arg(min_total)::bigint;

-- name: ListStatusTotals :dynamicmany
-- @dynamic min_total
-- @dynamic page_offset
-- A condition without a parameter stays in the HAVING clause. The LIMIT and
-- OFFSET parameters are numbered after the HAVING one.
SELECT status, count(*) AS total FROM records
WHERE tenant_id = sqlc.arg(tenant_id)
GROUP BY status
HAVING max(age) < 150
   AND count(*) > sqlc.arg(min_total)::bigint
ORDER BY total DESC, status
LIMIT sqlc.arg(page_size) OFFSET sqlc.arg(page_offset);

-- name: ListStatusRanges :dynamicmany
-- @dynamic min_total
-- @dynamic max_age
-- @dynamic-sort status
-- Two optional conditions; the run-time ORDER BY comes after HAVING.
SELECT status, count(*) AS total, max(age)::int AS oldest FROM records
WHERE tenant_id = sqlc.arg(tenant_id)
GROUP BY status
HAVING count(*) > sqlc.arg(min_total)::bigint
   AND max(age) <= sqlc.arg(max_age)::int;

-- name: CountAllIfOver :dynamicone
-- @dynamic min_total
-- No WHERE and no GROUP BY: HAVING is the only clause after FROM.
SELECT count(*) AS total FROM records
HAVING count(*) > sqlc.arg(min_total)::bigint;
