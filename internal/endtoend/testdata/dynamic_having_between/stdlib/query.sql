-- name: CountBetween :dynamicmany
-- @dynamic lo
-- @dynamic hi
-- A HAVING condition takes one parameter, and the clause is split at its
-- top-level ANDs. BETWEEN has an AND of its own, so the split disagrees with
-- the parser and generation must fail.
SELECT status, count(*) AS total FROM records
WHERE tenant_id = sqlc.arg(tenant_id)
GROUP BY status
HAVING count(*) BETWEEN sqlc.arg(lo)::bigint AND sqlc.arg(hi)::bigint;
