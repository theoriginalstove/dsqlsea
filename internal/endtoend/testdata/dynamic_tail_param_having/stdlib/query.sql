-- name: CountBad :dynamicmany
-- @dynamic name
-- After WHERE, a parameter is only supported in LIMIT and OFFSET. One in
-- HAVING would have to be bound between the dynamic predicates and the rest of
-- the tail, so generation must fail rather than drop or misnumber it.
SELECT status, count(*) AS total FROM records
WHERE tenant_id = sqlc.arg(tenant_id)
  AND name = sqlc.arg(name)
GROUP BY status
HAVING count(*) > sqlc.arg(min_total);
