-- +goose Up

-- "Daily" is its own recurrence type (FR-007, BR-050): one day after the previous deadline.
-- It needs no interval of its own, so its series rows keep interval_days empty.
alter table task drop constraint task_recurrence_check;
alter table task add constraint task_recurrence_check
    check (recurrence in ('ONCE', 'DAILY', 'EVERY_N_DAYS', 'WEEKLY', 'MONTHLY', 'PERMANENT'));
alter table task_series drop constraint task_series_recurrence_check;
alter table task_series add constraint task_series_recurrence_check
    check (recurrence in ('DAILY', 'EVERY_N_DAYS', 'WEEKLY', 'MONTHLY'));

-- +goose Down
alter table task_series drop constraint task_series_recurrence_check;
alter table task_series add constraint task_series_recurrence_check
    check (recurrence in ('EVERY_N_DAYS', 'WEEKLY', 'MONTHLY'));
alter table task drop constraint task_recurrence_check;
alter table task add constraint task_recurrence_check
    check (recurrence in ('ONCE', 'EVERY_N_DAYS', 'WEEKLY', 'MONTHLY', 'PERMANENT'));
