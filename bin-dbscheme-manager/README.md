# bin-dbscheme-manager

Database schema management of the **Asterisk** database for **VoIPBin**.

-   **asterisk_config** -- Manages Asterisk-related database
    schema (Alembic).

The application tables of the services are not managed here: each service
owns its tables and applies its own `migrations/` directory at startup
(see `docs/workflows/service-owned-migrations.md`).

CI does not apply these migrations. A change in this directory runs the CircleCI
job `migration-lint`, which only checks the migration chain, and on `main` also
shows the manual approval `migration-applied-checkpoint` (see `docs/operations.md`).

## Database Setup

Before using **Alembic**, you must create the required databases.

Run the following SQL commands:

```sql
CREATE DATABASE asterisk CHARACTER SET utf8 COLLATE utf8_general_ci;
```

## Initial Setup

The `asterisk_config` directory contains an **alembic.ini.sample** file.
Before running Alembic commands, you **must** copy it to `alembic.ini` and
update the database connection settings.

``` sh
cd asterisk_config
cp alembic.ini.sample alembic.ini
```

Then, edit `alembic.ini` and set `sqlalchemy.url` to
`mysql+pymysql://<user>:<password>@<host>/asterisk`. `requirements.txt` installs
PyMySQL, so the `mysql://` form of the sample fails with `No module named 'MySQLdb'`.


## Adding a Database Change

To create a new migration for **asterisk_config**:

``` sh
cd asterisk_config
alembic -c alembic.ini revision -m "<your change title>"
```

## Naming Convention for Migration Titles

Follow this format for migration messages:

``` text
<table_name>_<action: create/add/remove/alter/drop>_<type: table/column/index>_<items>
```

### Examples:

``` sh
alembic -c alembic.ini revision -m "ps_endpoints add column dtls_auto_gen"
alembic -c alembic.ini revision -m "ps_example create table"
```


## Applying Database Migrations

On staging and production only a human runs the `upgrade` and `downgrade`
commands below, connected to the **VPN**. AI agents may run them only against a
local throwaway database.

``` sh
cd asterisk_config
alembic -c alembic.ini upgrade head
```

## Rolling Back Migrations

To revert the last applied migration:

``` sh
alembic -c alembic.ini downgrade -1
```

To revert to a specific migration (replace `<revision_id>` with the
actual ID):

``` sh
alembic -c alembic.ini downgrade <revision_id>
```

Example:

``` sh
alembic -c alembic.ini downgrade e89e30cee53f
```

Run these commands inside `asterisk_config`.


## Checking Migration Status

To check the current applied migration:

``` sh
alembic current --verbose
```

Example output:

``` text
INFO  [alembic.runtime.migration] Context impl MySQLImpl.
INFO  [alembic.runtime.migration] Will assume non-transactional DDL.
Current revision(s) for mysql+pymysql://<db-user>:<db-password>@<db-host>/asterisk:
Rev: <revision-id>
Parent: <parent-revision-id>
Path: <repo-root>/bin-dbscheme-manager/asterisk_config/config/versions/<revision-id>_<title>.py

    <title>

    Revision ID: <revision-id>
    Revises: <parent-revision-id>
    Create Date: <date>
```

Run this inside `asterisk_config` to check the status.

## Viewing Migration History

To list all migrations:

``` sh
alembic history --verbose
```

Example output:

``` text
Rev: <revision-id> (head)
Parent: <parent-revision-id>
Path: <repo-root>/bin-dbscheme-manager/asterisk_config/config/versions/<revision-id>_<title>.py

    <title>

    Revision ID: <revision-id>
    Revises: <parent-revision-id>
    Create Date: <date>
...
```

Run this inside `asterisk_config` to check the migration history.

## Database Details

**Asterisk Configuration (asterisk_config)** 
- Manages **Asterisk-related** database schema. 
- Uses the default Alembic version table: `alembic_version`

These tables are managed by `asterisk_config/`. At runtime `bin-registrar-manager` writes `ps_endpoints`, `ps_auths` and `ps_aors`, and the registrar Asterisk writes `ps_contacts`. The `registrar-control` commands `domain-migrate` and `domain-migrate-rollback`, run with `--execute`, also delete the `ps_contacts` rows of the endpoints they move. The registrar Asterisk reads these four tables plus `ps_domain_aliases` and `ps_endpoint_id_ips`; its global and transport settings come from `pjsip.conf`, not from `ps_globals` or `ps_transports`. Kamailio does not use this database.

| table_name | owning_service | notes |
|---|---|---|
| ps_endpoints | asterisk-config | PJSIP endpoint definitions |
| ps_auths | asterisk-config | PJSIP authentication records |
| ps_aors | asterisk-config | PJSIP address-of-record bindings |
| ps_contacts | asterisk-config | PJSIP contact registrations |
| ps_domain_aliases | asterisk-config | PJSIP domain alias mappings |
| ps_globals | asterisk-config | PJSIP global settings |
| ps_endpoint_id_ips | asterisk-config | PJSIP endpoint identification rules |
| ps_transports | asterisk-config | PJSIP transport configurations |

> The Asterisk schema is sourced from `asterisk/contrib/ast-db-manage`. When upgrading Asterisk, copy the new version files from the Asterisk repo into `asterisk_config/config/versions/`.

## Updating Asterisk Database Schema

To fetch the latest Asterisk DB schema:

``` sh
cd <asterisk-source>
git pull
cp <asterisk-source>/contrib/ast-db-manage/config/versions/* <repo-root>/bin-dbscheme-manager/asterisk_config/config/versions
```
<!-- Updated dependencies: 2026-02-20 -->
