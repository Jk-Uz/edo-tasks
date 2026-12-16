# Data master keys: how to generate and set them

Since the data encryption release the backend stores task content encrypted. The data keys
are themselves encrypted with a **master key** that the backend gets from the environment
variable `EDO_DATA_MASTER_KEY`. There is **no default anywhere**: without the variable the
backend refuses to start.

Full design: `docs/data-encryption.md` in the edo repository. Release steps for DevOps:
`docs/data-encryption-devops.md`.

## What you need

| Environment | GitLab variable | Who creates it | Sealed copies |
|---|---|---|---|
| Staging | `EDO_STG_DATA_MASTER_KEY` | DevOps | not needed |
| Production | `EDO_PROD_DATA_MASTER_KEY` | DevOps, with the team lead | **required, before go-live** |

The deploy script (`.gitlab/scripts/service-deploy.sh`) passes the right one to the container
as `EDO_DATA_MASTER_KEY` and stops the deploy if it is empty.

**Rules**

- Two **different** keys. Never reuse the staging key for production.
- Generate each key on a trusted machine, not on a shared server, and not with an online tool.
- Never paste a key into chat, tickets, e-mail, wiki pages, configs or the repository.
- **A lost production key means all task content is lost for good.** No one can recover it,
  not even the developers. Hence the sealed copies below.

## 1. Generate a key

A key is 32 random bytes, written as **64 hex digits** (recommended: GitLab can always mask
it). The backend also accepts 32 bytes in base64 (44 characters).

**Linux / macOS / Git Bash**

```bash
openssl rand -hex 32
```

**Windows PowerShell** (no openssl needed)

```powershell
$b = New-Object byte[] 32; [Security.Cryptography.RandomNumberGenerator]::Create().GetBytes($b); -join ($b | ForEach-Object { $_.ToString('x2') })
```

Run it once for staging and once for production. Each result is one line of 64 characters
from `0-9a-f`. Check that it has exactly 64 characters and no spaces before using it.

## 2. Make the sealed copies (production only, before go-live)

The keepers are **the DevOps team and the team lead**.

1. Write the production key down twice: on paper, or on two encrypted USB sticks.
2. One copy stays with DevOps, the other with the team lead, **in two different places**,
   never on a server or in a password manager shared with the whole team.
3. Read one copy back and compare it with the GitLab variable, character by character.

## 3. Add the GitLab variables

Project `edo-backend` → Settings → CI/CD → Variables → Add variable:

| Field | Value |
|---|---|
| Key | `EDO_STG_DATA_MASTER_KEY` (or `EDO_PROD_DATA_MASTER_KEY`) |
| Value | the key from step 1 |
| Visibility | **Masked** (or *Masked and hidden*) |
| Flags | **Protect variable** on; *Expand variable reference* off |

- *Protected* variables reach only pipelines on protected branches. Make sure `master` and
  `production` are protected (Settings → Repository → Protected branches), otherwise the
  deploy gets an empty key and stops.
- Maintainers can read these variables: keep that role to the people who need it.
- After saving, clear the terminal or close the window where the key was printed.

## 4. Check it worked

After the next deploy, the backend log shows:

- `crypt: data keys ready` (on the very first start also `created=true`)
- `crypt: conversion finished …` on the first start only, with counts of converted rows and files
- `crypt: attachments without file_key: 0`

If it shows `EDO_DATA_MASTER_KEY is not set` or `master key does not open the data keys`,
the variable is missing or is not the key this database was set up with. Nothing was changed;
fix the variable and deploy again. **Never** "fix" it by clearing the `data_key` table: that
makes all encrypted content unreadable.

## 5. Local development

Any developer database needs its own key, made the same way and kept next to that database's
password:

```bash
export EDO_DATA_MASTER_KEY=$(openssl rand -hex 32)
```

The integration tests make their own keys; they need no variable.

## 6. Later

| Event | What to do |
|---|---|
| Someone who knew the production key leaves; or yearly | Master key rotation. **Not built yet** (design D30): the backend reads only one master key today. Until it is built, keep the number of people who know the key small. Ask the developers to build it when it is first needed. |
| Restoring a database from a backup | Use the master key of **that** environment. Without it the restored data is unreadable. |
| A key or a database dump may have leaked | Tell the team lead at once. Data key rotation (D29) is also not built yet. |
