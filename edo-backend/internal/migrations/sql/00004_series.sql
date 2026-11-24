-- +goose Up

-- Template of a recurring task; each instance is an ordinary task (BR-049).
create table task_series (
    id            bigint generated always as identity primary key,
    giver_id      bigint      not null references employee (id),
    doc_type_id   bigint      not null references reference_item (id),
    task_type_id  bigint      not null references reference_item (id),
    form_id       bigint      not null references reference_item (id),
    text          text,
    custom        jsonb       not null default '{}',
    distribution  text        not null check (distribution in ('MAIN_WITH_CO', 'EQUAL')),
    recurrence    text        not null check (recurrence in ('EVERY_N_DAYS', 'WEEKLY', 'MONTHLY')),
    interval_days integer     check (interval_days >= 1),
    weekday       integer     check (weekday between 1 and 7), -- 1 = Monday
    month_day     integer     check (month_day between 1 and 31),
    start_date    date        not null,
    end_date      date,
    status        text        not null default 'ACTIVE' check (status in ('ACTIVE', 'STOPPED')),
    stopped_at    timestamptz,
    stopped_by    bigint      references employee (id),
    created_at    timestamptz not null default now(),
    check ((recurrence = 'EVERY_N_DAYS') = (interval_days is not null)),
    check ((recurrence = 'WEEKLY') = (weekday is not null)),
    check ((recurrence = 'MONTHLY') = (month_day is not null))
);

create table task_series_executor (
    series_id   bigint not null references task_series (id),
    employee_id bigint not null references employee (id),
    role        text   not null check (role in ('MAIN', 'CO', 'EQUAL')),
    primary key (series_id, employee_id)
);

alter table task
    add constraint task_series_fk foreign key (series_id) references task_series (id);

-- +goose Down
alter table task drop constraint task_series_fk;
drop table task_series_executor;
drop table task_series;
