-- +goose Up

-- The giver may take a task off control at any time with a note and files (RELEASE):
-- an entry with no executor, which everyone who sees the task can read.
alter table task_entry drop constraint task_entry_kind_check;
alter table task_entry add constraint task_entry_kind_check
    check (kind in ('RESULT', 'ADDITION', 'CO_COMMENT', 'RETURN', 'SERIES_DECISION', 'RELEASE'));

-- +goose Down
delete from attachment where entry_id in (select id from task_entry where kind = 'RELEASE');
delete from task_entry where kind = 'RELEASE';
alter table task_entry drop constraint task_entry_kind_check;
alter table task_entry add constraint task_entry_kind_check
    check (kind in ('RESULT', 'ADDITION', 'CO_COMMENT', 'RETURN', 'SERIES_DECISION'));
