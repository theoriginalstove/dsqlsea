-- name: CountBad :dynamicmany
-- @dynamic name
-- After WHERE, a parameter is only supported in HAVING, LIMIT and OFFSET. One
-- in GROUP BY has no clause-level text to bind it with, so generation must
-- fail rather than drop or misnumber it.
SELECT count(*) AS total FROM records
WHERE tenant_id = sqlc.arg(tenant_id)
  AND name = sqlc.arg(name)
GROUP BY date_trunc(sqlc.arg(unit)::text, created_at);
