-- +goose Up

-- The form being filled in. Not a task: no number, no status (BR-034).
create table task_draft (
    id         bigint generated always as identity primary key,
    author_id  bigint      not null references employee (id),
    payload    jsonb       not null default '{}',
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now()
);
create index task_draft_author on task_draft (author_id);

create table task (
    id                bigint generated always as identity primary key,
    number            text        not null unique,
    doc_type_id       bigint      not null references reference_item (id),
    task_type_id      bigint      not null references reference_item (id),
    form_id           bigint      not null references reference_item (id),
    text              text,
    basis_doc_no      text,
    basis_doc_date    date,
    custom            jsonb       not null default '{}', -- custom field values by code
    giver_id          bigint      not null references employee (id),
    distribution      text        not null check (distribution in ('MAIN_WITH_CO', 'EQUAL')),
    recurrence        text        not null check (recurrence in ('ONCE', 'EVERY_N_DAYS', 'WEEKLY', 'MONTHLY', 'PERMANENT')),
    due_date          date,
    series_id         bigint,     -- FK added in 00004
    series_seq        integer,
    closed_by_main_at timestamptz, -- 1-tur: main executor sent the result (BR-025)
    completed_at      timestamptz,
    completed_late    boolean     not null default false,
    needs_reassign    boolean     not null default false,
    sent_at           timestamptz not null default now(),
    version           integer     not null default 0,
    -- only a permanent task has no deadline (BR-006, BR-048)
    check ((recurrence = 'PERMANENT') = (due_date is null))
);
create index task_open_due on task (due_date) where completed_at is null;
create index task_giver on task (giver_id);
create index task_series_id_idx on task (series_id) where series_id is not null;
create index task_custom on task using gin (custom);

-- One counter per number scope (the rendered template without the counter, e.g. "RT-2026").
create table task_number_counter (
    scope_key text primary key,
    last_no   bigint not null default 0
);

create table task_executor (
    id               bigint generated always as identity primary key,
    task_id          bigint      not null references task (id),
    employee_id      bigint      not null references employee (id),
    role             text        not null check (role in ('MAIN', 'CO', 'EQUAL')),
    -- a co-executor has no execution status (BR-024)
    status           text        check (status in ('IN_PROGRESS', 'RESULT_SUBMITTED', 'RETURNED', 'RELEASED', 'REMOVED')),
    unit_id_at_close bigint      references org_unit (id),
    assigned_at      timestamptz not null default now(),
    released_at      timestamptz,
    removed_at       timestamptz,
    replaced_by_id   bigint      references task_executor (id),
    check ((role = 'CO') = (status is null))
);
-- A person takes part in a task once, in one role (BR-011).
create unique index task_executor_one_active on task_executor (task_id, employee_id) where removed_at is null;
-- Exactly one active main executor (BR-008).
create unique index task_executor_one_main on task_executor (task_id) where role = 'MAIN' and removed_at is null;
create index task_executor_employee on task_executor (employee_id) where removed_at is null;

-- Everything people write on a task. Rows are never changed, only marked withdrawn.
create table task_entry (
    id                    bigint generated always as identity primary key,
    task_id               bigint      not null references task (id),
    executor_id           bigint      references task_executor (id),
    author_id             bigint      not null references employee (id),
    kind                  text        not null check (kind in ('RESULT', 'ADDITION', 'CO_COMMENT', 'RETURN', 'SERIES_DECISION')),
    text                  text,
    stop_series_requested boolean     not null default false,
    created_at            timestamptz not null default now(),
    withdrawn_at          timestamptz,
    withdrawn_by          bigint      references employee (id)
);
create index task_entry_task on task_entry (task_id, created_at);

-- Task with its derived status. Status is never stored, so it cannot go stale:
--   DONE         completed_at is set
--   OVERDUE      due date has passed
--   IN_PROGRESS  otherwise (a permanent task has no due date)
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
drop view task_v;
drop table task_entry;
drop table task_executor;
drop table task_number_counter;
drop table task;
drop table task_draft;
