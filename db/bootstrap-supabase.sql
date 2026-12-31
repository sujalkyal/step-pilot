\set ON_ERROR_STOP on

BEGIN;

-- ============================================================
-- 1. HOSTED DATABASE SAFETY GUARD
-- ============================================================

DO $database_guard$
BEGIN
    IF current_database() <> 'postgres'
        OR current_user <> 'postgres' THEN
        RAISE EXCEPTION
            'Unexpected Supabase database or administrator';
    END IF;

    IF (
        SELECT count(*)
        FROM pg_catalog.pg_roles
        WHERE rolname IN (
            'anon',
            'authenticated',
            'service_role',
            'supabase_admin'
        )
    ) <> 4 THEN
        RAISE EXCEPTION
            'Expected Supabase-managed roles are missing';
    END IF;
END
$database_guard$;


-- ============================================================
-- 2. RESTRICTED APPLICATION ROLE
-- ============================================================

DO $bootstrap$
DECLARE
    app_role_oid oid;
BEGIN
    SELECT oid INTO app_role_oid
    FROM pg_catalog.pg_roles
    WHERE rolname = 'steppilot_app';

    IF app_role_oid IS NULL THEN
        CREATE ROLE steppilot_app
            LOGIN
            NOSUPERUSER
            NOCREATEDB
            NOCREATEROLE
            NOINHERIT
            NOREPLICATION
            NOBYPASSRLS;

        SELECT oid INTO app_role_oid
        FROM pg_catalog.pg_roles
        WHERE rolname = 'steppilot_app';
    END IF;

    IF EXISTS (
        SELECT 1
        FROM pg_catalog.pg_roles
        WHERE oid = app_role_oid
          AND (
              NOT rolcanlogin
              OR rolsuper
              OR rolcreatedb
              OR rolcreaterole
              OR rolinherit
              OR rolreplication
              OR rolbypassrls
          )
    ) THEN
        RAISE EXCEPTION
            'steppilot_app has unexpected privileges';
    END IF;

    IF EXISTS (
        SELECT 1
        FROM pg_catalog.pg_auth_members
        WHERE member = app_role_oid
    ) THEN
        RAISE EXCEPTION
            'steppilot_app must not belong to another role';
    END IF;
END
$bootstrap$;


-- ============================================================
-- 3. PRIVATE APPLICATION SCHEMA
-- ============================================================

CREATE SCHEMA IF NOT EXISTS steppilot
    AUTHORIZATION postgres;

DO $schema_check$
DECLARE
    expected_owner oid;
    actual_owner oid;
BEGIN
    SELECT oid INTO expected_owner
    FROM pg_catalog.pg_roles
    WHERE rolname = current_user;

    SELECT nspowner INTO actual_owner
    FROM pg_catalog.pg_namespace
    WHERE nspname = 'steppilot';

    IF actual_owner IS DISTINCT FROM expected_owner THEN
        RAISE EXCEPTION
            'steppilot schema has an unexpected owner';
    END IF;
END
$schema_check$;


-- ============================================================
-- 4. SCHEMA ACCESS
-- ============================================================

-- Do not modify the provider-managed public schema,
-- database-wide permissions or other Supabase schemas.

REVOKE ALL ON SCHEMA steppilot
FROM PUBLIC, anon, authenticated, service_role;

REVOKE CREATE ON SCHEMA steppilot
FROM steppilot_app;

GRANT USAGE ON SCHEMA steppilot
TO steppilot_app;


-- ============================================================
-- 5. DEFAULT OBJECT PRIVILEGES
-- ============================================================

ALTER DEFAULT PRIVILEGES FOR ROLE postgres
    IN SCHEMA steppilot
    REVOKE ALL ON TABLES
    FROM PUBLIC, anon, authenticated, service_role;

ALTER DEFAULT PRIVILEGES FOR ROLE postgres
    IN SCHEMA steppilot
    REVOKE ALL ON SEQUENCES
    FROM PUBLIC, anon, authenticated, service_role;

COMMIT;