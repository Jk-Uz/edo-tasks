-- +goose Up

-- A recurring task's basis files belong to its series too, so every new instance gets them.
-- The instances' rows point at the same stored bytes, so one storage key may now be shared
-- by several rows; the bytes are removed only when no row refers to them.
alter table attachment add column series_id bigint references task_series (id);
alter table attachment drop constraint attachment_check;
alter table attachment add constraint attachment_one_owner check (num_nonnulls(task_id, entry_id, draft_id, series_id) <= 1);
alter table attachment drop constraint attachment_storage_key_key;
create index attachment_storage_key on attachment (storage_key);
create index attachment_series on attachment (series_id) where series_id is not null;
-- Files uploaded but not yet attached to anything; the cleanup job looks for old ones.
create index attachment_unowned on attachment (uploaded_at)
    where task_id is null and entry_id is null and draft_id is null and series_id is null;

-- +goose Down
drop index attachment_unowned;
drop index attachment_series;
drop index attachment_storage_key;
alter table attachment add constraint attachment_storage_key_key unique (storage_key);
alter table attachment drop constraint attachment_one_owner;
alter table attachment add constraint attachment_check check (num_nonnulls(task_id, entry_id, draft_id) <= 1);
alter table attachment drop column series_id;
