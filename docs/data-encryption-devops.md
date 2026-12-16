# Encryption release — instructions for DevOps

For: the DevOps team and the team lead. Background and reasons: [data-encryption.md](data-encryption.md) (decisions D1–D59).

From this release EDO encrypts task contents and files with a **master key** that only you hold. The backend **does not start without it**. If the key is lost, every encrypted task and file is lost for good: there is no recovery, not even by us.

Work through the sections in order. Staging first; production only after staging has been checked.

---

## 1. Generate the two master keys (once)

One key for staging, a different one for production. Never reuse one for the other.

On a trusted machine (not the CI runner, not a shared server):

```bash
openssl rand -hex 32
```

Run it twice. Each result is 64 hex digits, which GitLab can always mask (base64 from `openssl rand -base64 32` is accepted too). A step-by-step guide, with a PowerShell command for Windows, is in the backend repository: `deploy/MASTER-KEYS.md`.

Don't paste the keys into chat, tickets, e-mail or wiki pages.

## 2. Keep sealed copies (production key, before go-live)

Decision D52: the keepers are **the DevOps team and the team lead**.

- Write the production key down twice: on paper or on two encrypted USB sticks.
- One copy is kept by DevOps, one by the team lead, **in two different places**, not on any server.
- Never store a copy next to the database backups. A backup is useless without the key, and that is the point.
- Write down where the copies are, and who has them, in your own password vault or runbook (where, not the key itself).

The staging key needs no sealed copy: losing it loses only staging data.

## 3. Add the GitLab variables

Project `edo-backend` → Settings → CI/CD → Variables:

| Key | Value | Flags |
|---|---|---|
| `EDO_STG_DATA_MASTER_KEY` | the staging key | Masked, **Protected** |
| `EDO_PROD_DATA_MASTER_KEY` | the production key | Masked, **Protected** |

- **Protected** means the variable is only given to pipelines on protected branches. Check that `master` and `production` are protected branches (Settings → Repository → Protected branches), otherwise the deploy gets an empty key and the backend refuses to start.
- Limit who has the Maintainer role on the project: maintainers can read these variables.
- The release's deploy script passes the variable to the container as `EDO_DATA_MASTER_KEY`. Nothing else to configure.

## 4. Staging deploy

1. Make sure `EDO_STG_DATA_MASTER_KEY` is set (section 3).
2. Merge / run the pipeline as usual. The STAGING job deploys automatically.
3. At its first start the backend creates its keys and converts the existing staging data (seconds). Check its log for:
   - `crypt: data keys ready`
   - `crypt: conversion finished` with the counts of rows and files,
   - `crypt: attachments without file_key: 0`.
4. If instead the log says `EDO_DATA_MASTER_KEY is not set` or `master key does not open the data keys`, the variable is missing or wrong: fix it and redeploy. Nothing was changed in that case.
5. Tell us; we check staging (open tasks, files, search, export) before production.

## 5. Production deploy (planned outage)

Decision D47: one short outage, agreed with the team in advance. Expected length: under 15 minutes in total, most of it the backups.

1. **Announce the outage** to users.
2. **Stop the service** so nothing writes during the backup:
   ```bash
   docker service scale live-edo-backend_urbanlab-edo-backend=0
   ```
   (Check the exact name with `docker service ls`; the stack folder is `live-<project>`.)
3. **Back up the database schema** (required, it is the only way back, D44):
   ```bash
   pg_dump -h <db host> -U <db user> -d qurilish_obj_db -n urbanlab_edo -Fc -f edo-before-encryption.dump
   ```
4. **Copy the RustFS bucket prefix** `urbanlab-edo-files/edo/` to a separate place (for example `mc mirror` to another bucket or a local disk).
5. Make sure `EDO_PROD_DATA_MASTER_KEY` is set and its sealed copies exist (sections 2–3).
6. Run the **LIVE** job (manual, branch `production`).
7. Check the log as in section 4.3.
8. Tell us; we check production. When it's confirmed, **end the outage**.

### If something goes wrong

- The backend refuses to start because of the key: fix the variable and run LIVE again. No data was changed.
- Anything else during the conversion: don't improvise. Keep the service stopped and call us. The way back is restoring the dump from step 3 and the files from step 4, then deploying the previous image.

## 6. After production is confirmed

- **Delete the backup from step 3 and the file copy from step 4** within 7 days. They hold the data unencrypted (D53).
- **Find out how long the shared database `qurilish_obj_db` keeps its regular backups and WAL archives** (D53, Q5) and tell the team lead. Every backup taken before go-live still holds plaintext until it expires.
- Ask the urban DBAs whether EDO can get **its own database user** with rights only on schema `urbanlab_edo` instead of sharing `qurilish_obj_user` (D46).

## 7. Later: secrets that are in the repository (D45)

These are currently committed as defaults in `edo-backend/configs/application-Production.yml` (and staging's in `application-Staging.yml`). They stay there for now (D49). When you're ready, for each one: create a new value, set it as a Masked + Protected GitLab variable, and tell us so we pass it through the deploy script and delete the default from the file in the same release:

- database password (`DB_PASSWORD`)
- `auth.secret-key` (`EDO_SECRET_KEY`): changing it signs everyone out once and requires re-entering SSO client secrets in the admin screen
- RustFS access and secret keys (`S3_ACCESS_KEY`, `S3_SECRET_KEY`)
- population register password (`REESTR_PASSWORD`)
- SSO client secret (`AUTH_URBAN_SSO_CLIENT_SECRET`), changed together with the urban.uz SSO team
- first administrator's password (`EDO_ADMIN_PASSWORD`)

They have to be **changed**, not just moved, because the old values stay in the Git history forever.

## 8. Ongoing

| When | What |
|---|---|
| Someone who knew the production key leaves | Master key rotation (D30) re-wraps the data keys in seconds without an outage, but it is **not built yet**. Tell us; we build it when first needed. Then new sealed copies. |
| Yearly | Same master key rotation, once built. |
| Restoring production from a backup | First get the master key from a sealed copy; then restore; then start. Without the key the restored database is unreadable. |
| A database dump may have leaked | Tell the team lead and us at once. Data key rotation (D29) is not built yet either. |
