-- +goose Up

-- Every action on a task (BR-067). Append-only.
create table task_history (
    id          bigint generated always as identity primary key,
    task_id     bigint      not null references task (id),
    at          timestamptz not null default now(),
    actor_id    bigint      references employee (id), -- null = system
    action      text        not null,
    executor_id bigint      references task_executor (id),
    old_value   jsonb,
    new_value   jsonb,
    comment     text
);
create index task_history_task on task_history (task_id, at);
create trigger task_history_append_only
    before update or delete on task_history
    for each row execute function edo_append_only();

create table notification (
    id           bigint generated always as identity primary key,
    recipient_id bigint      not null references employee (id),
    type         text        not null, -- NTF-01 ... NTF-17
    task_id      bigint      references task (id),
    payload      jsonb       not null default '{}',
    created_at   timestamptz not null default now(),
    read_at      timestamptz
);
create index notification_recipient on notification (recipient_id, created_at desc);
create index notification_unread on notification (recipient_id) where read_at is null;

-- Outbox for channels outside the system (Telegram, later e-mail).
create table notification_delivery (
    id              bigint generated always as identity primary key,
    notification_id bigint      not null references notification (id),
    channel         text        not null check (channel in ('TELEGRAM', 'EMAIL')),
    status          text        not null default 'PENDING' check (status in ('PENDING', 'SENT', 'FAILED')),
    attempts        integer     not null default 0,
    next_try_at     timestamptz not null default now(),
    sent_at         timestamptz,
    error           text
);
create index notification_delivery_pending on notification_delivery (next_try_at) where status = 'PENDING';

create table employee_channel (
    id          bigint generated always as identity primary key,
    employee_id bigint      not null references employee (id),
    channel     text        not null check (channel in ('TELEGRAM', 'EMAIL')),
    address     text        not null, -- Telegram chat id
    linked_at   timestamptz not null default now(),
    enabled     boolean     not null default true,
    unique (employee_id, channel)
);

-- One-time code for linking a Telegram chat to an employee.
create table channel_link_code (
    id          bigint generated always as identity primary key,
    employee_id bigint      not null references employee (id),
    code_hash   bytea       not null unique,
    expires_at  timestamptz not null,
    used_at     timestamptz
);

-- Guarantees a reminder is sent once per task, executor, type and day.
create table reminder_log (
    task_id     bigint not null references task (id),
    executor_id bigint not null references task_executor (id),
    type        text   not null,
    on_date     date   not null,
    primary key (task_id, executor_id, type, on_date)
);

-- Logins, file downloads, reference/role/setting changes, denied access attempts. Append-only, kept forever.
create table audit_log (
    id          bigint generated always as identity primary key,
    at          timestamptz not null default now(),
    actor_id    bigint      references employee (id),
    action      text        not null,
    object_type text,
    object_id   text,
    details     jsonb       not null default '{}',
    ip          text
);
create index audit_log_at on audit_log (at desc);
create index audit_log_actor on audit_log (actor_id, at desc);
create trigger audit_log_append_only
    before update or delete on audit_log
    for each row execute function edo_append_only();

-- +goose Down
drop table audit_log;
drop table reminder_log;
drop table channel_link_code;
drop table employee_channel;
drop table notification_delivery;
drop table notification;
drop table task_history;
