-- +goose Up

-- No "Rais" role: a head (HEAD) always heads a unit. A head over the whole organisation,
-- who saw every task and was left out of the dashboard, is no longer possible.
delete from role_assignment where role = 'HEAD' and scope_unit_id is null;
alter table role_assignment add constraint role_assignment_head_has_unit
    check (role <> 'HEAD' or scope_unit_id is not null);

-- +goose Down
alter table role_assignment drop constraint role_assignment_head_has_unit;
