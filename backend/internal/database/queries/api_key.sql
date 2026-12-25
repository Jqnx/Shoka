-- name: CreateAPIKey :one
insert into api_key (id, user_id, name, prefix, key_hash, scopes, expires_at)
values (sqlc.arg('id'), sqlc.arg('user_id'), sqlc.arg('name'), sqlc.arg('prefix'), sqlc.arg('key_hash'), sqlc.arg('scopes'), sqlc.narg('expires_at'))
returning *;

-- name: ListAPIKeysForUser :many
select * from api_key
where user_id = sqlc.arg('user_id')
order by datetime(created_at) desc, id desc;

-- name: DeleteAPIKeyForUser :one
delete from api_key
where id = sqlc.arg('id') and user_id = sqlc.arg('user_id')
returning name;
