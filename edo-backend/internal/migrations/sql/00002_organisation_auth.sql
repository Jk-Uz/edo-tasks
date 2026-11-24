-- +goose Up

create table organization (
    id              bigint generated always as identity primary key,
    code            text        not null unique check (code <> ''),
    name            jsonb       not null check (name ? 'uz'),
    short_name      jsonb,
    type_id         bigint      not null references reference_item (id),
    parent_id       bigint      references organization (id),
    curator_unit_id bigint,     -- FK added below, after org_unit exists
    in_staff        boolean     not null default true,
    active          boolean     not null default true,
    external_id     text,
    created_at      timestamptz not null default now(),
    updated_at      timestamptz not null default now()
);
-- Exactly one root organisation (BR-076).
create unique index organization_single_root on organization ((true)) where parent_id is null;

create table job_position (
    id           bigint generated always as identity primary key,
    code         text        not null unique check (code <> ''),
    name         jsonb       not null check (name ? 'uz'),
    category     text        not null check (category in ('HEAD', 'SPECIALIST', 'ASSISTANT')),
    rank         integer     not null default 0,
    default_role text        check (default_role in ('GIVER', 'EXECUTOR', 'HEAD', 'ADMIN')),
    active       boolean     not null default true,
    created_at   timestamptz not null default now(),
    updated_at   timestamptz not null default now()
);

create table org_unit (
    id               bigint generated always as identity primary key,
    organization_id  bigint      not null references organization (id),
    parent_id        bigint      references org_unit (id),
    name             jsonb       not null check (name ? 'uz'),
    type_id          bigint      not null references reference_item (id),
    head_position_id bigint      references job_position (id),
    staff_count      integer     check (staff_count >= 0),
    sort_order       integer     not null default 0,
    valid_from       date,
    valid_to         date,
    active           boolean     not null default true,
    external_id      text,
    created_at       timestamptz not null default now(),
    updated_at       timestamptz not null default now(),
    check (parent_id is null or parent_id <> id)
);
create index org_unit_parent on org_unit (parent_id);
create index org_unit_organization on org_unit (organization_id);

alter table organization
    add constraint organization_curator_unit_fk foreign key (curator_unit_id) references org_unit (id);

-- Every (ancestor, descendant) pair, including the unit with itself at depth 0.
-- Maintained by the service whenever a unit is created or moved.
create table org_unit_closure (
    ancestor_id   bigint  not null references org_unit (id),
    descendant_id bigint  not null references org_unit (id),
    depth         integer not null check (depth >= 0),
    primary key (ancestor_id, descendant_id)
);
create index org_unit_closure_descendant on org_unit_closure (descendant_id);

create table employee (
    id            bigint generated always as identity primary key,
    full_name     text        not null check (full_name <> ''),
    login         text        not null check (login <> ''),
    email         text,
    phone         text,
    pinfl         text        check (pinfl ~ '^[0-9]{14}$'),
    locale        text        not null default 'uz' check (locale in ('uz', 'uz-Cyrl', 'ru')),
    status        text        not null default 'ACTIVE' check (status in ('ACTIVE', 'LEFT')),
    password_hash text,       -- null when the person signs in only through SSO
    failed_logins integer     not null default 0,
    locked_until  timestamptz,
    external_id   text,
    created_at    timestamptz not null default now(),
    updated_at    timestamptz not null default now()
);
create unique index employee_login_uq on employee (lower(login));
create unique index employee_email_uq on employee (lower(email)) where email is not null;
create unique index employee_pinfl_uq on employee (pinfl) where pinfl is not null;

alter table system_setting
    add constraint system_setting_updated_by_fk foreign key (updated_by) references employee (id);

-- Ish joyi: employee + unit + position over a period.
create table employment (
    id          bigint generated always as identity primary key,
    employee_id bigint      not null references employee (id),
    unit_id     bigint      not null references org_unit (id),
    position_id bigint      not null references job_position (id),
    start_date  date        not null,
    end_date    date,
    is_primary  boolean     not null default true,
    created_at  timestamptz not null default now(),
    check (end_date is null or end_date >= start_date)
);
-- One open primary workplace per employee (BR-083).
create unique index employment_one_open_primary on employment (employee_id) where is_primary and end_date is null;
create index employment_unit on employment (unit_id) where end_date is null;

create table role_assignment (
    id            bigint generated always as identity primary key,
    employee_id   bigint      not null references employee (id),
    role          text        not null check (role in ('GIVER', 'EXECUTOR', 'HEAD', 'ADMIN')),
    scope_unit_id bigint      references org_unit (id), -- null = whole organisation
    valid_from    date,
    valid_to      date,
    created_at    timestamptz not null default now(),
    created_by    bigint      references employee (id),
    check (valid_to is null or valid_from is null or valid_to >= valid_from)
);
create index role_assignment_employee on role_assignment (employee_id);

create table auth_provider (
    id           bigint generated always as identity primary key,
    code         text        not null unique check (code ~ '^[a-z][a-z0-9-]*$'),
    type         text        not null check (type in ('LOCAL', 'OIDC', 'SAML2', 'CUSTOM')),
    display_name jsonb       not null check (display_name ? 'uz'),
    config       jsonb       not null default '{}', -- secrets inside are stored encrypted
    enabled      boolean     not null default true,
    sort_order   integer     not null default 0,
    created_at   timestamptz not null default now(),
    updated_at   timestamptz not null default now()
);

-- Links an account at an outside provider to our employee.
create table employee_identity (
    id               bigint generated always as identity primary key,
    employee_id      bigint      not null references employee (id),
    provider_id      bigint      not null references auth_provider (id),
    external_subject text        not null,
    linked_at        timestamptz not null default now(),
    unique (provider_id, external_subject)
);
create index employee_identity_employee on employee_identity (employee_id);

create table auth_session (
    id             bigint generated always as identity primary key,
    employee_id    bigint      not null references employee (id),
    provider_id    bigint      not null references auth_provider (id),
    token_hash     bytea       not null unique, -- sha-256 of the cookie value
    provider_token text,       -- encrypted; kept only to log out at the provider
    created_at     timestamptz not null default now(),
    last_seen_at   timestamptz not null default now(),
    expires_at     timestamptz not null,
    revoked_at     timestamptz,
    ip             text,
    user_agent     text
);
create index auth_session_employee on auth_session (employee_id) where revoked_at is null;

-- +goose Down
drop table auth_session;
drop table employee_identity;
drop table auth_provider;
drop table role_assignment;
drop table employment;
alter table system_setting drop constraint system_setting_updated_by_fk;
drop table employee;
drop table org_unit_closure;
alter table organization drop constraint organization_curator_unit_fk;
drop table org_unit;
drop table job_position;
drop table organization;
