-- name: GetBackupSettings :one
select * from backup_settings where id = 1;

-- name: UpdateBackupSettings :exec
update backup_settings
set enabled = sqlc.arg('enabled'),
    schedule_hour = sqlc.arg('schedule_hour'),
    interval_days = sqlc.arg('interval_days'),
    retention_count = sqlc.arg('retention_count'),
    next_run_at = sqlc.narg('next_run_at')
where id = 1;

-- name: SetNextBackupRun :exec
update backup_settings
set next_run_at = sqlc.arg('next_run_at')
where id = 1;

-- name: MarkBackupRun :exec
update backup_settings
set last_run_at = datetime('now')
where id = 1;
