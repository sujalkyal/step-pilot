\set ON_ERROR_STOP on

BEGIN;

-- This fixture must never reset normal development data.
DO $guard$
BEGIN
    IF current_database() <> 'steppilot_test'
        OR current_user <> 'postgres' THEN
        RAISE EXCEPTION
            'Fixture requires the disposable test database';
    END IF;
END
$guard$;

TRUNCATE TABLE
    steppilot.run_events,
    steppilot.step_attempts,
    steppilot.step_runs,
    steppilot.runs,
    steppilot.api_keys,
    steppilot.sessions,
    steppilot.workflow_versions,
    steppilot.workflows,
    steppilot.projects;

-- Synthetic project. This is not a usable login credential.
INSERT INTO steppilot.projects (
    id,
    slug,
    owner_login,
    owner_password_hash
)
VALUES (
    '00000000-0000-4000-8000-000000000001',
    'integration-test',
    'integration-test-owner',
    'test-fixture-only'
);

-- Seed an onboarding definition for admission tests.
INSERT INTO steppilot.workflows (
    id,
    project_id,
    slug,
    draft
)
VALUES (
    '00000000-0000-4000-8000-000000000002',
    '00000000-0000-4000-8000-000000000001',
    'onboarding',
    '{
        "schema_version": 1,
        "name": "Customer onboarding",
        "description": "Synthetic integration test workflow",
        "input_fields": {
            "email": "string",
            "plan": "string"
        },
        "steps": [
            {
                "key": "verify",
                "label": "Verify email",
                "action": "demo",
                "operation": "verify_email",
                "inputs": {
                    "email": "input.email"
                }
            },
            {
                "key": "pay",
                "label": "Simulate payment",
                "action": "demo",
                "operation": "simulate_payment",
                "inputs": {
                    "customer_id": "steps.verify.customer_id",
                    "plan": "input.plan"
                }
            },
            {
                "key": "provision",
                "label": "Provision account",
                "action": "demo",
                "operation": "provision_account",
                "inputs": {
                    "customer_id": "steps.verify.customer_id",
                    "receipt_id": "steps.pay.receipt_id"
                }
            },
            {
                "key": "welcome",
                "label": "Send welcome",
                "action": "demo",
                "operation": "send_welcome",
                "inputs": {
                    "account_id": "steps.provision.account_id",
                    "email": "input.email"
                }
            }
        ]
    }'::jsonb
);

INSERT INTO steppilot.workflow_versions (
    id,
    project_id,
    workflow_id,
    version_no,
    source_revision,
    definition
)
SELECT
    '00000000-0000-4000-8000-000000000003',
    project_id,
    id,
    1,
    draft_revision,
    draft
FROM steppilot.workflows
WHERE id = '00000000-0000-4000-8000-000000000002';

UPDATE steppilot.projects
SET demo_version_id =
    '00000000-0000-4000-8000-000000000003'
WHERE id =
    '00000000-0000-4000-8000-000000000001';

-- Active visitor.
INSERT INTO steppilot.sessions (
    id,
    project_id,
    kind,
    token_hash,
    expires_at
)
VALUES (
    '00000000-0000-4000-8000-000000000004',
    '00000000-0000-4000-8000-000000000001',
    'visitor',
    decode(repeat('11', 32), 'hex'),
    statement_timestamp() + INTERVAL '1 hour'
);

-- Expired visitor.
INSERT INTO steppilot.sessions (
    id,
    project_id,
    kind,
    token_hash,
    created_at,
    expires_at
)
VALUES (
    '00000000-0000-4000-8000-000000000005',
    '00000000-0000-4000-8000-000000000001',
    'visitor',
    decode(repeat('22', 32), 'hex'),
    statement_timestamp() - INTERVAL '2 hours',
    statement_timestamp() - INTERVAL '1 hour'
);

COMMIT;