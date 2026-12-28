-- name: AddRecord :exec
-- @dynamic status
-- Dynamic annotations work on SELECT, UPDATE and DELETE, so generation must
-- fail on an INSERT.
INSERT INTO records (tenant_id, name, status)
VALUES (sqlc.arg(tenant_id), sqlc.arg(name), sqlc.arg(status));
