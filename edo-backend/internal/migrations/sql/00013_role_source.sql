-- +goose Up

-- Where a person's role comes from: null = set in EDO (Boshqaruv → Xodimlar),
-- 'URBAN' = taken from their urban.uz account at sign-in; such a role is not edited here.
alter table employee add column role_source text check (role_source in ('URBAN'));

-- +goose Down
alter table employee drop column role_source;
