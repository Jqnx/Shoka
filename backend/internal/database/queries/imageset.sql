-- name: CreateImageset :one
insert into imageset (
    id, library_id, title, file_path, file_size, mod_time, page_count
)
values (?, ?, ?, ?, ?, ?, ?)
returning *;

-- name: GetImagesetByID :one
select *
from imageset
where id = ?;

-- name: GetImagesetByFilePath :one
select *
from imageset
where file_path = ?;

-- name: HasImageset :one
select exists (select 1 from imageset where id = ?) = 1;

-- name: GetImagesetFilePathsByLibrary :many
select id, file_path, file_size, mod_time, cover_page
from imageset
where library_id = ?;

-- name: UpdateImagesetMeta :exec
update imageset
set file_size = ?,
    mod_time = ?,
    page_count = ?,
    updated_at = datetime('now')
where id = ?;

-- name: UpdateImagesetCoverPage :exec
update imageset
set cover_page = ?
where id = ?;

-- name: DeleteImageset :exec
delete from imageset
where id = ?;

-- name: ListImagesetIDsByLibrary :many
select id
from imageset
where library_id = ?;

-- name: GetImagesetsByIDs :many
select *
from imageset
where id in (sqlc.slice('ids'));

-- name: GetImagesetProgress :one
select *
from imageset_progress
where imageset_id = ? and user_id = ?;

-- name: UpsertImagesetProgress :one
insert into imageset_progress (imageset_id, user_id, page, completed, last_read)
values (?, ?, ?, ?, datetime('now'))
on conflict (user_id, imageset_id) do update set
    page = excluded.page,
    completed = excluded.completed,
    last_read = excluded.last_read
returning *;

-- name: DeleteImagesetProgress :exec
delete from imageset_progress
where imageset_id = ? and user_id = ?;

-- name: AddImagesetFavorite :exec
insert into imageset_favorite (imageset_id, user_id, favorited_at)
values (?, ?, datetime('now'))
on conflict (imageset_id, user_id) do nothing;

-- name: RemoveImagesetFavorite :exec
delete from imageset_favorite
where imageset_id = ? and user_id = ?;

-- name: ImagesetIsFavorited :one
select exists (
    select 1 from imageset_favorite where imageset_id = ? and user_id = ?
) = 1;

-- name: GetImagesetFavoritedIDs :many
select imageset_id
from imageset_favorite
where user_id = sqlc.arg('uid') and imageset_id in (sqlc.slice('ids'));

-- name: GetUserFavoriteImagesetList :many
select imageset.*, imageset_progress.page, imageset_progress.last_read, imageset_progress.completed
from imageset
join imageset_favorite as f on imageset.id = f.imageset_id
left join imageset_progress
    on imageset.id = imageset_progress.imageset_id
    and imageset_progress.user_id = sqlc.arg('uid')
where f.user_id = sqlc.arg('uid')
  and (sqlc.arg('all_libraries') = 1
       or imageset.library_id in (select library_id from library_access where user_id = sqlc.arg('uid')))
order by f.favorited_at desc
limit sqlc.arg('limit')
offset sqlc.arg('offset');

-- name: CountUserFavoriteImageset :one
select count(*)
from imageset_favorite as f
join imageset on imageset.id = f.imageset_id
where f.user_id = sqlc.arg('uid')
  and (sqlc.arg('all_libraries') = 1
       or imageset.library_id in (select library_id from library_access where user_id = sqlc.arg('uid')));

-- name: UpsertImagesetRating :one
insert into imageset_rating (imageset_id, user_id, rating, rated_at)
values (?, ?, ?, datetime('now'))
on conflict (imageset_id, user_id) do update set
    rating = excluded.rating,
    rated_at = excluded.rated_at
returning *;

-- name: RemoveImagesetRating :exec
delete from imageset_rating
where imageset_id = ? and user_id = ?;

-- name: GetImagesetRating :one
select rating
from imageset_rating
where imageset_id = ? and user_id = ?;

-- name: GetImagesetRatingsForIDs :many
select imageset_id, rating
from imageset_rating
where user_id = sqlc.arg('uid') and imageset_id in (sqlc.slice('ids'));

-- name: AddImagesetFavoritePage :exec
insert into imageset_favorite_page (imageset_id, user_id, page_index, favorited_at)
values (sqlc.arg('imageset_id'), sqlc.arg('uid'), sqlc.arg('page_index'), datetime('now'))
on conflict (imageset_id, user_id, page_index) do nothing;

-- name: RemoveImagesetFavoritePage :exec
delete from imageset_favorite_page
where imageset_id = sqlc.arg('imageset_id')
  and user_id = sqlc.arg('uid')
  and page_index = sqlc.arg('page_index');

-- name: GetImagesetFavoritePageIndices :many
select page_index
from imageset_favorite_page
where imageset_id = sqlc.arg('imageset_id') and user_id = sqlc.arg('uid')
order by page_index asc;

-- name: ApplyImagesetMetadata :exec
-- Metadata refresh for image sets. Scalars and JSON relation arrays use
-- COALESCE so a nil argument leaves the stored value untouched; the scanner
-- owns page_count and file metadata, so this query never updates them.
update imageset
set title = coalesce(sqlc.narg('title'), title),
    summary = coalesce(sqlc.narg('summary'), summary),
    language = coalesce(sqlc.narg('language'), language),
    category = coalesce(sqlc.narg('category'), category),
    release_date = coalesce(sqlc.narg('release_date'), release_date),
    artists = coalesce(sqlc.narg('artists'), artists),
    tags = coalesce(sqlc.narg('tags'), tags),
    parodies = coalesce(sqlc.narg('parodies'), parodies),
    circles = coalesce(sqlc.narg('circles'), circles),
    characters = coalesce(sqlc.narg('characters'), characters),
    urls = coalesce(sqlc.narg('urls'), urls),
    updated_at = datetime('now')
where id = sqlc.arg('id');
