\set ON_ERROR_STOP on

BEGIN;

DO $guard$
BEGIN
    IF current_database() <> 'steppilot_test'
        OR current_user <> 'postgres' THEN
        RAISE EXCEPTION
            'Authentication fixture requires the disposable test database';
    END IF;

    IF NOT EXISTS (
        SELECT 1
        FROM steppilot.projects
        WHERE id = '00000000-0000-4000-8000-000000000001'
          AND slug = 'integration-test'
          AND owner_login = 'integration-test-owner'
    ) THEN
        RAISE EXCEPTION
            'Apply the base integration fixture first';
    END IF;

    IF EXISTS (
        SELECT 1 FROM steppilot.runs
    ) OR EXISTS (
        SELECT 1 FROM steppilot.api_keys
    ) THEN
        RAISE EXCEPTION
            'Reset the base integration fixture first';
    END IF;
END
$guard$;

-- Test-only bcrypt hash for the synthetic password:
-- synthetic-integration-password
UPDATE steppilot.projects
SET owner_password_hash =
    '$2b$12$yyNsStaRN1RDCVKSOu2V9.v1v2m2yVqYukkpyPwBNhcQHkowRBsk2'
WHERE id = '00000000-0000-4000-8000-000000000001';

-- The first key corresponds to 32 synthetic bytes of 0x11.
-- The second corresponds to 32 synthetic bytes of 0x22.
-- These are predictable test credentials, never real API keys.
INSERT INTO steppilot.api_keys (
    id,
    project_id,
    name,
    key_hash,
    revoked_at
)
VALUES
(
    '00000000-0000-4000-8000-000000000101',
    '00000000-0000-4000-8000-000000000001',
    'integration-active-key',
    decode(
        '02d449a31fbb267c8f352e9968a79e3e5fc95c1bbeaa502fd6454ebde5a4bedc',
        'hex'
    ),
    NULL
),
(
    '00000000-0000-4000-8000-000000000102',
    '00000000-0000-4000-8000-000000000001',
    'integration-revoked-key',
    decode(
        '9f72ea0cf49536e3c66c787f705186df9a4378083753ae9536d65b3ad7fcddc4',
        'hex'
    ),
    statement_timestamp()
);

-- The base fixture already contains an expired session.
-- Give it a known test credential consisting of bytes 0x33.
UPDATE steppilot.sessions
SET token_hash = decode(
    'deb0e38ced1e41de6f92e70e80c418d2d356afaaa99e26f5939dbc7d3ef4772a',
    'hex'
)
WHERE id = '00000000-0000-4000-8000-000000000005';

COMMIT;