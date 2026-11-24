-- +goose Up

-- Translated names are jsonb: {"uz": "...", "uz-Cyrl": "...", "ru": "..."}; "uz" is required.

create table reference_item (
    id              bigint generated always as identity primary key,
    kind            text        not null check (kind in ('DOC_TYPE', 'TASK_TYPE', 'TASK_FORM', 'ORG_TYPE', 'UNIT_TYPE')),
    code            text        not null check (code <> ''),
    name            jsonb       not null check (name ? 'uz'),
    active          boolean     not null default true,
    sort_order      integer     not null default 0,
    -- DOC_TYPE only: overrides the global task number template
    number_template text        check (number_template is null or kind = 'DOC_TYPE'),
    created_at      timestamptz not null default now(),
    updated_at      timestamptz not null default now(),
    unique (kind, code)
);

create table system_setting (
    key        text primary key,
    value      jsonb       not null,
    updated_by bigint,
    updated_at timestamptz not null default now()
);

-- Extra task fields defined by each installation's administrator.
create table custom_field (
    id             bigint generated always as identity primary key,
    code           text        not null unique check (code ~ '^[a-z][a-z0-9_]*$'),
    label          jsonb       not null check (label ? 'uz'),
    hint           jsonb,
    type           text        not null check (type in ('TEXT', 'LONG_TEXT', 'NUMBER', 'DATE', 'BOOLEAN', 'SELECT', 'MULTI_SELECT')),
    -- SELECT / MULTI_SELECT: [{"code": "...", "label": {"uz": "..."}, "active": true}]
    options        jsonb       not null default '[]',
    required       boolean     not null default false,
    sort_order     integer     not null default 0,
    active         boolean     not null default true,
    show_in_list   boolean     not null default false,
    show_in_export boolean     not null default true,
    filterable     boolean     not null default false,
    created_at     timestamptz not null default now(),
    updated_at     timestamptz not null default now()
);

-- Today's date in the installation's time zone (setting app.timezone).
-- +goose StatementBegin
create function edo_today() returns date
    language sql stable as
$$
select (now() at time zone coalesce(
        (select value #>> '{}' from system_setting where key = 'app.timezone'),
        'Asia/Tashkent'))::date
$$;
-- +goose StatementEnd

-- Rejects UPDATE and DELETE on append-only tables.
-- +goose StatementBegin
create function edo_append_only() returns trigger
    language plpgsql as
$$
begin
    raise exception '% is append-only', tg_table_name using errcode = 'restrict_violation';
end
$$;
-- +goose StatementEnd

-- +goose Down
drop function edo_append_only();
drop function edo_today();
drop table custom_field;
drop table system_setting;
drop table reference_item;
