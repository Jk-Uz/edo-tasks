-- +goose Up

-- File metadata; the bytes live in file storage under storage_key. Files are never deleted (BR-066).
create table attachment (
    id           bigint generated always as identity primary key,
    -- at most one owner; a freshly uploaded file has none until it is attached
    task_id      bigint      references task (id),
    entry_id     bigint      references task_entry (id),
    draft_id     bigint      references task_draft (id) on delete set null,
    file_name    text        not null,
    content_type text        not null,
    size         bigint      not null check (size >= 0),
    sha256       bytea       not null,
    storage_key  text        not null unique,
    scan_status  text        not null default 'PENDING' check (scan_status in ('PENDING', 'CLEAN', 'INFECTED', 'SKIPPED')),
    uploaded_by  bigint      not null references employee (id),
    uploaded_at  timestamptz not null default now(),
    withdrawn_at timestamptz,
    withdrawn_by bigint      references employee (id),
    check (num_nonnulls(task_id, entry_id, draft_id) <= 1)
);
create index attachment_task on attachment (task_id) where task_id is not null;
create index attachment_entry on attachment (entry_id) where entry_id is not null;
create index attachment_draft on attachment (draft_id) where draft_id is not null;

-- +goose Down
drop table attachment;
