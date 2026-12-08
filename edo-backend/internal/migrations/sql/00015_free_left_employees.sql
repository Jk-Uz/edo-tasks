-- People who left are removed from every list; their record stays only under old tasks and
-- history. It gives up what is unique to the person (login, PINFL, e-mail), the password and
-- the linked accounts, so the same person can be added again as a new employee.

-- +goose Up
update employee
   set login = '~left-' || id, pinfl = null, email = null, password_hash = null, updated_at = now()
 where status = 'LEFT' and login not like '~left-%';
delete from employee_identity i using employee e where e.id = i.employee_id and e.status = 'LEFT';

-- +goose Down
-- The freed identifiers are not restored.
select 1;
