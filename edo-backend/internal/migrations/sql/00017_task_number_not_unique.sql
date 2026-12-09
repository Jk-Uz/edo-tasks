-- +goose Up

-- A task number need not be unique: tasks are numbered after their source document
-- (e.g. RT-087), and one document may give several tasks. Automatic numbers still skip
-- numbers in use.
alter table task drop constraint task_number_key;
create index task_number_idx on task (number);

-- +goose Down
drop index task_number_idx;
alter table task add constraint task_number_key unique (number);
