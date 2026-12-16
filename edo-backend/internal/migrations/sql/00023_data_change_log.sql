-- +goose Up

-- Every change to the data, written by the database itself, so a change made outside the
-- application (psql, DataGrip, a script) is caught too. One line per changed row: the whole
-- row before and after, who, when, and through what. Append-only, kept forever; a deleted
-- or spoilt row is brought back from it with edo_data_change_undo(id).
--
-- Who: the application sets these on its database connection (package db) before each use:
--   edo.source    APP (a request through the site/API) or SYSTEM (jobs, bot, migrations)
--   edo.actor_id  the signed-in employee
--   edo.ip        the caller's address
--   edo.request   "POST /api/tasks/15", "job reminders", "migration"
-- A session that sets none of them is a direct one: source DB, and db_user / app_name /
-- client_addr say whose it was.
create table data_change (
    id          bigint generated always as identity primary key,
    at          timestamptz not null default clock_timestamp(),
    tx_id       bigint      not null default txid_current(), -- changes made together share it
    table_name  text        not null,
    op          text        not null check (op in ('INSERT', 'UPDATE', 'DELETE', 'TRUNCATE')),
    row_id      text,       -- primary key value(s), comma-separated
    old_row     jsonb,      -- null for INSERT
    new_row     jsonb,      -- null for DELETE and TRUNCATE
    actor_id    bigint,     -- employee; no foreign key, so a log line never blocks a write
    source      text        not null check (source in ('APP', 'SYSTEM', 'DB')),
    request     text,
    ip          text,
    db_user     text        not null default session_user,
    app_name    text        default nullif(current_setting('application_name', true), ''),
    client_addr inet        default inet_client_addr()
);
create index data_change_row on data_change (table_name, row_id, id);
create index data_change_at on data_change (at desc);
create index data_change_actor on data_change (actor_id, at desc) where actor_id is not null;
create index data_change_tx on data_change (tx_id);
create trigger data_change_append_only
    before update or delete on data_change
    for each row execute function edo_append_only();
create trigger data_change_no_truncate
    before truncate on data_change
    for each statement execute function edo_append_only();

-- Tables left out of data_change: logs of their own, and technical rows that change on
-- their own (sessions, counters, delivery attempts) and say nothing about the data.
create table data_change_skip (
    table_name text primary key,
    reason     text not null
);
insert into data_change_skip (table_name, reason) values
    ('goose_db_version',      'migration history'),
    ('data_change',           'this log'),
    ('data_change_skip',      'this list'),
    ('data_key',              'wrapped keys, useless without the master key; not undone from a log'),
    ('audit_log',             'append-only log of its own'),
    ('task_history',          'append-only log of its own'),
    ('auth_session',          'sign-ins are in audit_log; last_seen_at changes on every request'),
    ('channel_link_code',     'one-time codes'),
    ('notification',          'derived from task changes, which are logged'),
    ('notification_delivery', 'delivery attempts of the outbox'),
    ('reminder_log',          'which reminders were sent today'),
    ('task_number_counter',   'number counter, moves with every new task'),
    ('org_unit_closure',      'derived from org_unit, which is logged');

-- Secret columns: the log keeps only a short fingerprint, enough to see that it changed.
-- +goose StatementBegin
create function edo_data_change_mask(r jsonb) returns jsonb
    language sql immutable as
$$
select case
    when r ?| array['password_hash', 'token_hash', 'code_hash', 'provider_token'] then
        (select jsonb_object_agg(k, case
                    when k in ('password_hash', 'token_hash', 'code_hash', 'provider_token') and v <> 'null'
                        then to_jsonb('***' || substr(md5(v::text), 1, 8))
                    else v end)
           from jsonb_each(r) e (k, v))
    else r end
$$;
-- +goose StatementEnd

-- The row trigger; its arguments are the table's primary key columns.
-- +goose StatementBegin
create function edo_data_change() returns trigger
    language plpgsql security definer as
$$
declare
    v_source  text   := coalesce(nullif(current_setting('edo.source', true), ''), 'DB');
    v_actor   bigint := nullif(current_setting('edo.actor_id', true), '')::bigint;
    v_ip      text   := nullif(current_setting('edo.ip', true), '');
    v_request text   := nullif(current_setting('edo.request', true), '');
    v_old     jsonb;
    v_new     jsonb;
    v_key     jsonb;
    v_id      text;
begin
    if tg_op = 'TRUNCATE' then -- statement level: keep every row that is about to go
        execute format(
            'insert into data_change (table_name, op, row_id, old_row, actor_id, source, request, ip)
             select $1, ''TRUNCATE'',
                    (select string_agg(r ->> k, '','' order by o) from unnest($2::text[]) with ordinality u (k, o)),
                    edo_data_change_mask(r), $3, $4, $5, $6
               from (select to_jsonb(t) r from %I.%I t) s',
            tg_table_schema, tg_table_name)
            using tg_table_name, tg_argv, v_actor, v_source, v_request, v_ip;
        return null;
    end if;

    if tg_op <> 'INSERT' then v_old := to_jsonb(old); end if;
    if tg_op <> 'DELETE' then v_new := to_jsonb(new); end if;
    if tg_op = 'UPDATE' and v_old = v_new then
        return null; -- nothing changed
    end if;
    v_key := coalesce(v_new, v_old);
    select string_agg(v_key ->> k, ',' order by o) into v_id
      from unnest(tg_argv) with ordinality u (k, o);

    insert into data_change (table_name, op, row_id, old_row, new_row, actor_id, source, request, ip)
    values (tg_table_name, tg_op, v_id, edo_data_change_mask(v_old), edo_data_change_mask(v_new),
            v_actor, v_source, v_request, v_ip);
    return null;
end
$$;
-- +goose StatementEnd

-- security definer: a direct session that may change a table but not write the log is
-- still logged. Pin search_path to this schema so the function cannot be redirected.
-- +goose StatementBegin
do $$
begin
    execute format('alter function edo_data_change() set search_path = %I, pg_temp', current_schema());
end
$$;
-- +goose StatementEnd

-- Puts the triggers on every table of this schema that has none yet and is not in
-- data_change_skip. The migration runner calls it after each run, so a table added by a
-- later migration is logged without anyone remembering to. Returns how many it covered.
-- +goose StatementBegin
create function edo_data_change_attach() returns integer
    language plpgsql as
$$
declare
    t    record;
    args text;
    n    integer := 0;
begin
    for t in
        select c.oid, c.relname
          from pg_class c
         where c.relnamespace = current_schema()::regnamespace
           and c.relkind in ('r', 'p')
           and not c.relispartition
           and c.relname not in (select table_name from data_change_skip)
           and not exists (select 1 from pg_trigger g where g.tgrelid = c.oid and g.tgname = 'edo_data_change_row')
         order by c.relname
    loop
        select coalesce(string_agg(quote_literal(a.attname), ', ' order by k.o), '') into args
          from pg_index i
               cross join unnest(i.indkey) with ordinality k (attnum, o)
               join pg_attribute a on a.attrelid = i.indrelid and a.attnum = k.attnum
         where i.indrelid = t.oid and i.indisprimary;
        execute format('create trigger edo_data_change_row after insert or update or delete on %I
                        for each row execute function edo_data_change(%s)', t.relname, args);
        execute format('create trigger edo_data_change_truncate before truncate on %I
                        for each statement execute function edo_data_change(%s)', t.relname, args);
        n := n + 1;
    end loop;
    return n;
end
$$;
-- +goose StatementEnd

-- Takes one change back: a deleted (or truncated) row is inserted again as it was, an
-- updated row gets its old values, an inserted row is deleted. Refuses when the row has
-- changed since, unless p_force. Secret columns come back empty (a password is set anew).
-- The undo is itself logged.
-- +goose StatementBegin
create function edo_data_change_undo(p_id bigint, p_force boolean default false) returns void
    language plpgsql as
$$
declare
    c     data_change;
    pk    text[];
    cols  text;
    cond  text;
    now_r jsonb;
    old_r jsonb;
begin
    select * into c from data_change where id = p_id;
    if not found then
        raise exception 'data_change % not found', p_id;
    end if;
    perform set_config('edo.request', 'undo data_change ' || p_id, true);

    select array_agg(a.attname::text order by k.o) into pk
      from pg_index i
           cross join unnest(i.indkey) with ordinality k (attnum, o)
           join pg_attribute a on a.attrelid = i.indrelid and a.attnum = k.attnum
     where i.indrelid = c.table_name::regclass and i.indisprimary;
    if pk is null then
        raise exception 'table % has no primary key', c.table_name;
    end if;
    select string_agg(format('t.%I = r.%I', k, k), ' and ') into cond from unnest(pk) k;

    -- the values as they were, without the masked secrets
    old_r := c.old_row - array['password_hash', 'token_hash', 'code_hash', 'provider_token'];

    if c.op in ('UPDATE', 'INSERT') and not p_force then
        execute format('select to_jsonb(t) from %I t, jsonb_populate_record(null::%I, $1) r where %s',
                       c.table_name, c.table_name, cond)
            into now_r using c.new_row;
        if now_r is null or edo_data_change_mask(now_r) <> c.new_row then
            raise exception 'row % of % has changed since change %; pass p_force => true to undo anyway',
                c.row_id, c.table_name, p_id;
        end if;
    end if;

    case c.op
    when 'DELETE', 'TRUNCATE' then
        execute format('insert into %I overriding system value select * from jsonb_populate_record(null::%I, $1)',
                       c.table_name, c.table_name)
            using old_r;
    when 'UPDATE' then
        select string_agg(format('%I = r.%I', k, k), ', ') into cols
          from jsonb_object_keys(old_r) k
         where k <> all (pk)
           and exists (select 1 from pg_attribute a
                        where a.attrelid = c.table_name::regclass and a.attname = k
                          and a.attnum > 0 and not a.attisdropped);
        execute format('update %I t set %s from jsonb_populate_record(null::%I, $1) r where %s',
                       c.table_name, cols, c.table_name, cond)
            using old_r;
    when 'INSERT' then
        execute format('delete from %I t using jsonb_populate_record(null::%I, $1) r where %s',
                       c.table_name, c.table_name, cond)
            using c.new_row;
    end case;
end
$$;
-- +goose StatementEnd

select edo_data_change_attach();

-- +goose Down
-- +goose StatementBegin
do $$
declare
    t record;
begin
    for t in select distinct c.relname
               from pg_trigger g join pg_class c on c.oid = g.tgrelid
              where c.relnamespace = current_schema()::regnamespace
                and g.tgname in ('edo_data_change_row', 'edo_data_change_truncate')
    loop
        execute format('drop trigger if exists edo_data_change_row on %I', t.relname);
        execute format('drop trigger if exists edo_data_change_truncate on %I', t.relname);
    end loop;
end
$$;
-- +goose StatementEnd
drop function edo_data_change_undo(bigint, boolean);
drop function edo_data_change_attach();
drop function edo_data_change();
drop function edo_data_change_mask(jsonb);
drop table data_change_skip;
drop table data_change;
