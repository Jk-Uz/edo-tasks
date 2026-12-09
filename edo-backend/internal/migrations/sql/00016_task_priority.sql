-- +goose Up

-- Priority of a task (muhimlik): optional. A recurring task keeps it on its series, so
-- every instance has the same.
alter table task add column priority text check (priority in ('HIGH', 'MEDIUM', 'LOW'));
alter table task_series add column priority text check (priority in ('HIGH', 'MEDIUM', 'LOW'));

-- task_v lists task.*: it is made again so that it has the new column.
drop view task_v;
create view task_v as
select t.*,
       case
           when t.completed_at is not null then 'DONE'
           when t.due_date < d.today then 'OVERDUE'
           else 'IN_PROGRESS'
           end                as status,
       t.due_date - d.today   as days_left,
       case
           when t.completed_at is not null or t.due_date is null then null
           when t.due_date < d.today then 'OVERDUE'
           when t.due_date = d.today then 'TODAY'
           when t.due_date - d.today <= 3 then 'NEAR'
           end                as deadline_group
from task t
         cross join (select edo_today() as today) d;

-- +goose Down
drop view task_v;
alter table task drop column priority;
alter table task_series drop column priority;
create view task_v as
select t.*,
       case
           when t.completed_at is not null then 'DONE'
           when t.due_date < d.today then 'OVERDUE'
           else 'IN_PROGRESS'
           end                as status,
       t.due_date - d.today   as days_left,
       case
           when t.completed_at is not null or t.due_date is null then null
           when t.due_date < d.today then 'OVERDUE'
           when t.due_date = d.today then 'TODAY'
           when t.due_date - d.today <= 3 then 'NEAR'
           end                as deadline_group
from task t
         cross join (select edo_today() as today) d;
