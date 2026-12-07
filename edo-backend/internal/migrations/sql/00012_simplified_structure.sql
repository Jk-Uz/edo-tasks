-- +goose Up

-- Simplified structure and roles (docs/employee-roles-spec.md):
--   * one organisation; a two-level unit tree, blok -> bo'lim;
--   * subordinate organisations become ordinary bo'lims of the block that curated them;
--   * every active person holds exactly one of ADMIN / CONTROLLER (GIVER) /
--     DEPUTY (EXECUTOR + HEAD scoped to own unit) / EXECUTOR;
--   * positions are no longer shown: every open workplace gets the built-in XODIM position.
-- Runs on an empty database (fresh install, tests) as well as on loaded data.

insert into job_position (code, name, category, rank, default_role)
values ('XODIM', '{"uz": "Xodim", "uz-Cyrl": "Ходим", "ru": "Сотрудник"}', 'SPECIALIST', 0, 'EXECUTOR')
on conflict (code) do nothing;

insert into reference_item (kind, code, name, sort_order)
values ('UNIT_TYPE', 'BLOCK', '{"uz": "Blok", "uz-Cyrl": "Блок", "ru": "Блок"}', 0),
       ('UNIT_TYPE', 'DEPARTMENT', '{"uz": "Bo''lim", "uz-Cyrl": "Бўлим", "ru": "Отдел"}', 0)
on conflict (kind, code) do nothing;

-- A scope is now just a subtree: there are no curated organisations any more.
-- +goose StatementBegin
create or replace function edo_unit_in_scope(p_unit bigint, p_scope bigint) returns boolean
    language sql stable as
$$
select exists (select 1 from org_unit_closure c where c.ancestor_id = p_scope and c.descendant_id = p_unit)
$$;
-- +goose StatementEnd

-- Moves one open workplace to another unit: closed yesterday and reopened today, so the
-- history keeps where the person was; a workplace that starts today or later is just moved.
-- +goose StatementBegin
create function edo_mig_move_employment(p_employment bigint, p_unit bigint, p_position bigint) returns void
    language plpgsql as
$$
declare
    w employment;
begin
    select * into w from employment where id = p_employment;
    if w.unit_id = p_unit then
        return;
    end if;
    if w.start_date < edo_today() then
        update employment set end_date = edo_today() - 1 where id = w.id;
        insert into employment (employee_id, unit_id, position_id, start_date, is_primary)
        values (w.employee_id, p_unit, p_position, edo_today(), w.is_primary);
    else
        update employment set unit_id = p_unit where id = w.id;
    end if;
end
$$;
-- +goose StatementEnd

-- +goose StatementBegin
do $$
declare
    v_root     bigint;
    v_xodim    bigint;
    v_block    bigint;
    v_dept     bigint;
    v_top      bigint;
    o          record;
    u          record;
    p          record;
    v_target   bigint;
    v_parent   bigint;
    v_folded   jsonb := '[]';
    v_flat     jsonb := '[]';
    v_roles    jsonb := '[]';
    v_role     text;
    v_old      text;
    v_scope    bigint;
    v_unit     bigint;
begin
    select id into v_root from organization where parent_id is null;
    if v_root is null then
        return; -- nothing loaded yet
    end if;
    select id into v_xodim from job_position where code = 'XODIM';
    select id into v_block from reference_item where kind = 'UNIT_TYPE' and code = 'BLOCK';
    select id into v_dept from reference_item where kind = 'UNIT_TYPE' and code = 'DEPARTMENT';

    -- 1. A single committee unit above the blocks: its children become blocks, and it
    --    stays a block of its own (Rahbariyat, for the Rais).
    if (select count(*) from org_unit where organization_id = v_root and parent_id is null) = 1 then
        select id into v_top from org_unit where organization_id = v_root and parent_id is null;
        if exists (select 1 from org_unit where parent_id = v_top) then
            update org_unit set parent_id = null, updated_at = now() where parent_id = v_top;
            update org_unit set sort_order = 0, updated_at = now() where id = v_top;
        end if;
    end if;

    -- 2. Each subordinate organisation becomes one bo'lim of the block above its curator unit.
    for o in select * from organization where parent_id is not null order by id loop
        -- The block: the top ancestor of the curator unit (in the tree as it is after step 1).
        v_parent := null;
        if o.curator_unit_id is not null then
            with recursive up as (
                select id, parent_id from org_unit where id = o.curator_unit_id
                union all
                select x.id, x.parent_id from org_unit x join up on x.id = up.parent_id)
            select id into v_parent from up where parent_id is null;
        end if;

        if (select count(*) from org_unit where organization_id = o.id and parent_id is null) = 1 then
            select id into v_target from org_unit where organization_id = o.id and parent_id is null;
            update org_unit
               set organization_id = v_root, parent_id = v_parent,
                   name = o.name, active = o.active, updated_at = now()
             where id = v_target;
        else
            insert into org_unit (organization_id, parent_id, name, type_id, active)
            values (v_root, v_parent, o.name, v_dept, o.active)
            returning id into v_target;
        end if;

        -- Every other unit of the organisation is folded into the new bo'lim.
        for u in select id from org_unit where organization_id = o.id and id <> v_target loop
            for p in select id from employment where unit_id = u.id and end_date is null loop
                perform edo_mig_move_employment(p.id, v_target, v_xodim);
            end loop;
            update org_unit
               set organization_id = v_root, parent_id = coalesce(v_parent, v_target), active = false, updated_at = now()
             where id = u.id;
            v_flat := v_flat || to_jsonb(u.id);
        end loop;

        update organization set active = false, curator_unit_id = null, updated_at = now() where id = o.id;
        v_folded := v_folded || jsonb_build_object('organization', o.code, 'unitId', v_target, 'blockId', v_parent);
    end loop;

    -- 3. Anything deeper than blok -> bo'lim is folded into its bo'lim.
    loop
        select c.id, b.id as dept, b.parent_id as block into u
          from org_unit c
          join org_unit b on b.id = c.parent_id
          join org_unit t on t.id = b.parent_id
         where t.parent_id is null
         limit 1;
        exit when not found;
        -- c sits at depth 2: fold it and everything below it into b.
        for p in
            with recursive down as (
                select id from org_unit where id = u.id
                union all
                select x.id from org_unit x join down on x.parent_id = down.id)
            select w.id from employment w where w.unit_id in (select id from down) and w.end_date is null
        loop
            perform edo_mig_move_employment(p.id, u.dept, v_xodim);
        end loop;
        with recursive down as (
            select id from org_unit where id = u.id
            union all
            select x.id from org_unit x join down on x.parent_id = down.id)
        update org_unit set parent_id = u.block, active = false, updated_at = now()
         where id in (select id from down);
        v_flat := v_flat || to_jsonb(u.id);
    end loop;

    -- 4. The closure table and the unit types follow the new tree.
    delete from org_unit_closure;
    insert into org_unit_closure (ancestor_id, descendant_id, depth)
    with recursive t as (
        select id as ancestor_id, id as descendant_id, 0 as depth from org_unit
        union all
        select t.ancestor_id, x.id, t.depth + 1 from t join org_unit x on x.parent_id = t.descendant_id)
    select ancestor_id, descendant_id, depth from t;
    update org_unit set type_id = case when parent_id is null then v_block else v_dept end, updated_at = now()
     where organization_id = v_root;

    -- 5. Roles: one per active person.
    for p in select e.id, e.login from employee e where e.status = 'ACTIVE' order by e.id loop
        select string_agg(r.role || coalesce(':' || r.scope_unit_id, ''), ',' order by r.role) into v_old
          from role_assignment r
         where r.employee_id = p.id
           and (r.valid_from is null or r.valid_from <= edo_today()) and (r.valid_to is null or r.valid_to >= edo_today());
        v_scope := null;
        v_unit := null;
        v_role := null;
        if exists (select 1 from role_assignment r where r.employee_id = p.id and r.role = 'ADMIN'
                     and (r.valid_from is null or r.valid_from <= edo_today()) and (r.valid_to is null or r.valid_to >= edo_today())) then
            v_role := 'ADMIN';
        elsif exists (select 1 from role_assignment r where r.employee_id = p.id and r.role = 'GIVER'
                        and (r.valid_from is null or r.valid_from <= edo_today()) and (r.valid_to is null or r.valid_to >= edo_today())) then
            v_role := 'CONTROLLER';
        else
            -- A head scoped to a block oversees that block.
            select r.scope_unit_id into v_scope
              from role_assignment r join org_unit s on s.id = r.scope_unit_id
             where r.employee_id = p.id and r.role = 'HEAD' and s.parent_id is null
               and (r.valid_from is null or r.valid_from <= edo_today()) and (r.valid_to is null or r.valid_to >= edo_today())
             order by r.id limit 1;
            if v_scope is null and exists (
                   select 1 from role_assignment r where r.employee_id = p.id and r.role = 'HEAD' and r.scope_unit_id is null
                      and (r.valid_from is null or r.valid_from <= edo_today()) and (r.valid_to is null or r.valid_to >= edo_today())) then
                -- An unscoped head is read by where they sit: in a block that has bo'lims they
                -- are its deputy; in a bo'lim, an ijrochi; anywhere else (the Rais), nazoratchi.
                select w.unit_id into v_unit from employment w
                 where w.employee_id = p.id and w.is_primary and w.end_date is null;
                if v_unit is null or exists (select 1 from org_unit where id = v_unit and parent_id is null
                                               and not exists (select 1 from org_unit k where k.parent_id = v_unit)) then
                    v_role := 'CONTROLLER';
                elsif exists (select 1 from org_unit where id = v_unit and parent_id is null) then
                    v_scope := v_unit;
                end if;
            end if;
            if v_role is distinct from 'CONTROLLER' then
                v_role := case when v_scope is not null then 'DEPUTY' else 'EXECUTOR' end;
            end if;
        end if;

        delete from role_assignment where employee_id = p.id;
        if v_role = 'ADMIN' then
            insert into role_assignment (employee_id, role) values (p.id, 'ADMIN');
        elsif v_role = 'CONTROLLER' then
            insert into role_assignment (employee_id, role) values (p.id, 'GIVER');
        elsif v_role = 'DEPUTY' then
            -- The scope is the person's own unit: put them into the block they oversee.
            select w.unit_id into v_unit from employment w
             where w.employee_id = p.id and w.is_primary and w.end_date is null;
            if v_unit is null then
                insert into employment (employee_id, unit_id, position_id, start_date, is_primary)
                values (p.id, v_scope, v_xodim, edo_today(), true);
            elsif v_unit <> v_scope then
                perform edo_mig_move_employment(
                    (select w.id from employment w where w.employee_id = p.id and w.is_primary and w.end_date is null),
                    v_scope, v_xodim);
            end if;
            insert into role_assignment (employee_id, role) values (p.id, 'EXECUTOR');
            insert into role_assignment (employee_id, role, scope_unit_id) values (p.id, 'HEAD', v_scope);
        else
            insert into role_assignment (employee_id, role) values (p.id, 'EXECUTOR');
        end if;
        v_roles := v_roles || jsonb_build_object('login', p.login, 'old', coalesce(v_old, ''), 'new', v_role);
    end loop;

    -- 6. Positions are no longer shown: every open workplace gets XODIM.
    update employment set position_id = v_xodim where end_date is null or end_date >= edo_today();

    -- 7. People who can no longer execute: their open tasks wait for the giver to reassign.
    update task set needs_reassign = true
     where completed_at is null and not needs_reassign
       and id in (select x.task_id from task_executor x
                   where x.removed_at is null and x.status is distinct from 'RELEASED'
                     and not exists (select 1 from role_assignment r where r.employee_id = x.employee_id and r.role = 'EXECUTOR'));

    -- 8. The login of everyone who signs in through SSO is their PINFL (administrators keep theirs).
    update employee e set login = e.pinfl, updated_at = now()
     where e.pinfl is not null and e.login <> e.pinfl
       and not exists (select 1 from role_assignment r where r.employee_id = e.id and r.role = 'ADMIN')
       and not exists (select 1 from employee x where lower(x.login) = lower(e.pinfl) and x.id <> e.id);

    insert into audit_log (action, object_type, details)
    values ('ORG_CHANGED', 'organization', jsonb_build_object(
        'op', 'simplified structure migration',
        'foldedOrganizations', v_folded,
        'flattenedUnits', v_flat,
        'roles', v_roles,
        'withoutPinfl', (select coalesce(jsonb_agg(login order by login), '[]') from employee where status = 'ACTIVE' and pinfl is null),
        'withoutUnit', (select coalesce(jsonb_agg(e.login order by e.login), '[]') from employee e
                         where e.status = 'ACTIVE'
                           and not exists (select 1 from employment w where w.employee_id = e.id and w.is_primary and w.end_date is null))));
end
$$;
-- +goose StatementEnd

drop function edo_mig_move_employment(bigint, bigint, bigint);

-- +goose Down
-- The data change is one-way; only the scope function goes back to the curator-aware version.
-- +goose StatementBegin
create or replace function edo_unit_in_scope(p_unit bigint, p_scope bigint) returns boolean
    language sql stable as
$$
select exists (select 1 from org_unit_closure c where c.ancestor_id = p_scope and c.descendant_id = p_unit)
    or exists (select 1
                 from org_unit u
                 join organization o on o.id = u.organization_id
                 join org_unit_closure c on c.descendant_id = o.curator_unit_id
                where u.id = p_unit and c.ancestor_id = p_scope)
$$;
-- +goose StatementEnd
