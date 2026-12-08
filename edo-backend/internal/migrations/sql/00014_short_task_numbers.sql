-- +goose Up

-- Task numbers without the year and without zero padding: RT-1, RT-2, … one counter per
-- document type. Only the shipped default is replaced; a template the administrator
-- chose stays as it is. Numbers already issued do not change.
update system_setting set value = '"{DOC}-{N}"', updated_at = now()
 where key = 'task.number_template' and value = '"{DOC}-{YYYY}-{NNNN}"';

-- +goose Down
update system_setting set value = '"{DOC}-{YYYY}-{NNNN}"', updated_at = now()
 where key = 'task.number_template' and value = '"{DOC}-{N}"';
