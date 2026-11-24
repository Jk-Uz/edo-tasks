-- +goose Up

-- Who gets late reminders (FR-033, BR-042): by default each executor still owing a result
-- and the task giver's daily digest, as before; heads of the vertical can be added.
insert into system_setting (key, value) values ('reminder.late_recipients', '["EXECUTORS", "GIVER"]')
on conflict (key) do nothing;

-- +goose Down
delete from system_setting where key = 'reminder.late_recipients';
