-- +goose Up

-- Product defaults only. Buyer-specific data (references, structure, SSO provider) is loaded separately.
-- The first administrator is created by the service on start (auth.bootstrap-admin), not here.

insert into system_setting (key, value)
values ('app.timezone', '"Asia/Tashkent"'),
       ('task.number_template', '"{DOC}-{YYYY}-{NNNN}"'),
       ('task.max_executors', '50'),
       ('reminder.time', '"09:00"'),
       ('reminder.late_interval_days', '1'),
       ('file.max_size_mb', '50'),
       ('file.allowed_types', '["pdf","doc","docx","xls","xlsx","ppt","pptx","jpg","jpeg","png"]'),
       ('branding.system_name', '{"uz": "EDO Topshiriqlar", "uz-Cyrl": "ЭДО Топшириқлар", "ru": "ЭДО Поручения"}'),
       ('telegram.enabled', 'false'),
       ('telegram.detail_level', '"MINIMAL"');

insert into auth_provider (code, type, display_name, sort_order)
values ('local', 'LOCAL', '{"uz": "Login va parol", "uz-Cyrl": "Логин ва парол", "ru": "Логин и пароль"}', 0);

-- +goose Down
delete from auth_provider where code = 'local';
delete from system_setting;
