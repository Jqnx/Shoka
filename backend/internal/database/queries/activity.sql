-- name: InsertActivityLog :exec
insert into activity_log (
  severity,
  category,
  event_type,
  message,
  user_id,
  actor_name
)
values (
  sqlc.arg('severity'),
  sqlc.arg('category'),
  sqlc.arg('event_type'),
  sqlc.arg('message'),
  sqlc.narg('user_id'),
  sqlc.arg('actor_name')
);

-- name: ListActivityLog :many
select
  id,
  created_at,
  severity,
  category,
  event_type,
  message,
  user_id,
  actor_name
from activity_log
where (cast(sqlc.arg('category') as text) = '' or category = cast(sqlc.arg('category') as text))
  and (cast(sqlc.arg('severity') as text) = '' or severity = cast(sqlc.arg('severity') as text))
  and (cast(sqlc.arg('since') as text) = '' or datetime(created_at) >= datetime(cast(sqlc.arg('since') as text)))
  and (cast(sqlc.arg('until') as text) = '' or datetime(created_at) < datetime(cast(sqlc.arg('until') as text)))
order by datetime(created_at) desc, id desc
limit sqlc.arg('limit') offset sqlc.arg('offset');

-- name: CountActivityLog :one
select count(*)
from activity_log
where (cast(sqlc.arg('category') as text) = '' or category = cast(sqlc.arg('category') as text))
  and (cast(sqlc.arg('severity') as text) = '' or severity = cast(sqlc.arg('severity') as text))
  and (cast(sqlc.arg('since') as text) = '' or datetime(created_at) >= datetime(cast(sqlc.arg('since') as text)))
  and (cast(sqlc.arg('until') as text) = '' or datetime(created_at) < datetime(cast(sqlc.arg('until') as text)));

-- name: HasRecentActivity :one
select exists (
    select 1 from activity_log
    where user_id = sqlc.arg('user_id')
      and event_type = sqlc.arg('event_type')
      and message = sqlc.arg('message')
      and datetime(created_at) >= datetime('now', cast(sqlc.arg('modifier') as text))
) = 1;

-- name: DeleteActivityLogOlderThan :exec
delete from activity_log
where datetime(created_at) < datetime('now', '-' || cast(sqlc.arg('days') as text) || ' days');
