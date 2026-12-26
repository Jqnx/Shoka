-- name: CreateReadingList :one
insert into reading_list (id, user_id, name)
values (sqlc.arg('id'), sqlc.arg('user_id'), sqlc.arg('name'))
returning *;

-- name: ListReadingListsForUser :many
select rl.id, rl.name, rl.created_at, rl.updated_at,
       (select count(*)
        from reading_list_archive as rla
        join archive as a on a.id = rla.archive_id
        where rla.list_id = rl.id
          and (sqlc.arg('all_libraries') = 1
               or a.library_id in (select la.library_id from library_access as la where la.user_id = sqlc.arg('user_id')))
       ) as archive_count
from reading_list as rl
where rl.user_id = sqlc.arg('user_id')
order by datetime(rl.created_at) asc, rl.id asc;

-- name: ListReadingListPreviewArchives :many
select list_id, archive_id, cover_page
from (
    select rla.list_id as list_id,
           a.id as archive_id,
           a.cover_page as cover_page,
           row_number() over (
               partition by rla.list_id
               order by datetime(rla.added_at) desc, a.id asc
           ) as rn
    from reading_list_archive as rla
    join reading_list as rl on rl.id = rla.list_id
    join archive as a on a.id = rla.archive_id
    where rl.user_id = sqlc.arg('user_id')
      and (sqlc.arg('all_libraries') = 1
           or a.library_id in (select la.library_id from library_access as la where la.user_id = sqlc.arg('user_id')))
)
where rn <= 4
order by list_id asc, rn asc;

-- name: GetReadingListForUser :one
select rl.id, rl.name, rl.created_at, rl.updated_at,
       (select count(*)
        from reading_list_archive as rla
        join archive as a on a.id = rla.archive_id
        where rla.list_id = rl.id
          and (sqlc.arg('all_libraries') = 1
               or a.library_id in (select la.library_id from library_access as la where la.user_id = sqlc.arg('user_id')))
       ) as archive_count
from reading_list as rl
where rl.user_id = sqlc.arg('user_id')
  and rl.id = sqlc.arg('id');

-- name: ListArchiveReadingListsForUser :many
select rl.id, rl.name, rl.created_at, rl.updated_at,
       (select count(*)
        from reading_list_archive as rla
        join archive as a on a.id = rla.archive_id
        where rla.list_id = rl.id
          and (sqlc.arg('all_libraries') = 1
               or a.library_id in (select la.library_id from library_access as la where la.user_id = sqlc.arg('user_id')))
       ) as archive_count,
       exists (
           select 1 from reading_list_archive as rla
           where rla.list_id = rl.id and rla.archive_id = sqlc.arg('archive_id')
       ) = 1 as contains_archive
from reading_list as rl
where rl.user_id = sqlc.arg('user_id')
order by datetime(rl.created_at) asc, rl.id asc;

-- name: UpdateReadingListForUser :one
update reading_list
set name = sqlc.arg('name'),
    updated_at = datetime('now')
where id = sqlc.arg('id') and user_id = sqlc.arg('user_id')
returning *;

-- name: DeleteReadingListForUser :one
delete from reading_list
where id = sqlc.arg('id') and user_id = sqlc.arg('user_id')
returning id;

-- name: AddArchiveToReadingList :exec
insert into reading_list_archive (list_id, archive_id, added_at)
values (sqlc.arg('list_id'), sqlc.arg('archive_id'), datetime('now'))
on conflict (list_id, archive_id) do nothing;

-- name: AddArchivesToReadingList :exec
insert into reading_list_archive (list_id, archive_id, added_at)
select sqlc.arg('list_id'), id, datetime('now')
from archive
where id in (sqlc.slice('ids'))
on conflict (list_id, archive_id) do nothing;

-- name: RemoveArchiveFromReadingList :exec
delete from reading_list_archive
where list_id = sqlc.arg('list_id') and archive_id = sqlc.arg('archive_id');

-- name: GetReadingListArchives :many
select archive.*, reading_progress.page, reading_progress.last_read, reading_progress.completed
from reading_list_archive as rla
join reading_list as rl on rl.id = rla.list_id and rl.user_id = sqlc.arg('uid')
join archive on archive.id = rla.archive_id
left join reading_progress
    on reading_progress.archive_id = archive.id
    and reading_progress.user_id = sqlc.arg('uid')
where rla.list_id = sqlc.arg('list_id')
  and (sqlc.arg('all_libraries') = 1
       or archive.library_id in (select la.library_id from library_access as la where la.user_id = sqlc.arg('uid')))
order by datetime(rla.added_at) desc, archive.id asc
limit sqlc.arg('limit')
offset sqlc.arg('offset');

-- name: CountReadingListArchives :one
select count(*)
from reading_list_archive as rla
join reading_list as rl on rl.id = rla.list_id and rl.user_id = sqlc.arg('uid')
join archive on archive.id = rla.archive_id
where rla.list_id = sqlc.arg('list_id')
  and (sqlc.arg('all_libraries') = 1
       or archive.library_id in (select la.library_id from library_access as la where la.user_id = sqlc.arg('uid')));
