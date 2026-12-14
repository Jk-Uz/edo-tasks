-- +goose Up

-- Archives may be attached: zip and rar join the allowed file types. Added to whatever
-- list the administrator has set, so nothing they chose is lost; already there, unchanged.
update system_setting s
   set value = s.value || (select coalesce(jsonb_agg(e), '[]'::jsonb)
                             from unnest(array['zip', 'rar']) e
                            where not s.value ? e)
 where s.key = 'file.allowed_types' and jsonb_typeof(s.value) = 'array';

-- +goose Down
-- Left as is: an administrator may have allowed zip or rar on purpose.
select 1;
