-- +goose Up

-- Encryption of the task content (docs/data-encryption.md). This migration only prepares
-- the schema; the backend seals the existing values at its first start, with the master
-- key, and then adds CHECK constraints that refuse plaintext (package convert, D47).

-- The data keys, each wrapped (AES-256-GCM) under the master key, which is never stored
-- here (D22). DATA seals column values and file keys; INDEX keys the search tokens.
create table data_key (
    id         bigint generated always as identity primary key,
    purpose    text        not null check (purpose in ('DATA', 'INDEX')),
    wrapped    bytea       not null,
    created_at timestamptz not null default now(),
    retired_at timestamptz
);
-- Left out of the data_change log, if it exists already; migration 23, which makes the log,
-- lists data_key itself (it was numbered 20 but came after 21 was deployed).
-- +goose StatementBegin
do $$
begin
    if to_regclass('data_change_skip') is not null then
        insert into data_change_skip (table_name, reason)
        values ('data_key', 'wrapped keys, useless without the master key; not undone from a log');
    end if;
end
$$;
-- +goose StatementEnd

-- Search: keyed hashes of the word beginnings of the text and the basis document number
-- (D18), and of the values of filterable custom fields (D20).
alter table task
    add column search_words bigint[] not null default '{}',
    add column custom_index bigint[] not null default '{}';
create index task_search_words on task using gin (search_words);
create index task_custom_index on task using gin (custom_index);
drop index task_custom;

-- Each file's own key, sealed with the DATA key (D32).
alter table attachment add column file_key text;

-- Columns sealed whole change from jsonb to text (D13). task_v lists task.*, so it is
-- made again.
drop view task_v;
alter table task alter column custom drop default,
                 alter column custom drop not null,
                 alter column custom type text using custom::text;
alter table task_series alter column custom drop default,
                        alter column custom drop not null,
                        alter column custom type text using custom::text;
alter table task_draft alter column payload drop default,
                       alter column payload type text using payload::text;
create view task_v as
select t.*,
       case
           when t.completed_at is not null then 'DONE'
           when t.due_date < d.today then 'OVERDUE'
           else 'IN_PROGRESS'
           end                as status,
       t.due_date - d.today   as days_left,
       case
           when t.completed_at is not null or t.due_date is null then null
           when t.due_date < d.today then 'OVERDUE'
           when t.due_date = d.today then 'TODAY'
           when t.due_date - d.today <= 3 then 'NEAR'
           end                as deadline_group
from task t
         cross join (select edo_today() as today) d;

-- +goose Down
-- Only before the conversion: once values are sealed, the way back is the backup taken
-- before the deploy (D44).
drop view task_v;
alter table task drop constraint if exists task_text_sealed,
                 drop constraint if exists task_basis_doc_no_sealed,
                 drop constraint if exists task_custom_sealed;
alter table task_series drop constraint if exists task_series_text_sealed,
                        drop constraint if exists task_series_custom_sealed;
alter table task_draft drop constraint if exists task_draft_payload_sealed;
alter table task_entry drop constraint if exists task_entry_text_sealed;
alter table task_history drop constraint if exists task_history_comment_sealed;
alter table attachment drop constraint if exists attachment_file_name_sealed,
                       drop constraint if exists attachment_file_key_sealed;
alter table task alter column custom type jsonb using coalesce(nullif(custom, ''), '{}')::jsonb,
                 alter column custom set default '{}',
                 alter column custom set not null;
alter table task_series alter column custom type jsonb using coalesce(nullif(custom, ''), '{}')::jsonb,
                        alter column custom set default '{}',
                        alter column custom set not null;
alter table task_draft alter column payload type jsonb using payload::jsonb,
                       alter column payload set default '{}';
alter table attachment drop column file_key;
create index task_custom on task using gin (custom);
drop index task_custom_index;
drop index task_search_words;
alter table task drop column search_words, drop column custom_index;
create view task_v as
select t.*,
       case
           when t.completed_at is not null then 'DONE'
           when t.due_date < d.today then 'OVERDUE'
           else 'IN_PROGRESS'
           end                as status,
       t.due_date - d.today   as days_left,
       case
           when t.completed_at is not null or t.due_date is null then null
           when t.due_date < d.today then 'OVERDUE'
           when t.due_date = d.today then 'TODAY'
           when t.due_date - d.today <= 3 then 'NEAR'
           end                as deadline_group
from task t
         cross join (select edo_today() as today) d;
-- +goose StatementBegin
do $$
begin
    if to_regclass('data_change_skip') is not null then
        delete from data_change_skip where table_name = 'data_key';
    end if;
end
$$;
-- +goose StatementEnd
drop table data_key;
