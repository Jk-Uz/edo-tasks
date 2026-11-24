-- +goose Up

-- The unit a person works in today (primary workplace), or null. A workplace counts from
-- its start date to its end date inclusive, so a transfer dated in the future changes
-- nothing until that day.
-- +goose StatementBegin
create function edo_employee_unit(p_employee bigint) returns bigint
    language sql stable as
$$
select unit_id
  from employment
 where employee_id = p_employee and is_primary
   and start_date <= edo_today() and (end_date is null or end_date >= edo_today())
 order by start_date desc
 limit 1
$$;
-- +goose StatementEnd

-- Is p_unit inside the scope p_scope? Inside means: p_scope itself or any unit below it,
-- or a unit of a subordinate organisation whose curator unit is p_scope or below it
-- (BR-078, BR-089).
-- +goose StatementBegin
create function edo_unit_in_scope(p_unit bigint, p_scope bigint) returns boolean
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

-- +goose Down
drop function edo_unit_in_scope(bigint, bigint);
drop function edo_employee_unit(bigint);
