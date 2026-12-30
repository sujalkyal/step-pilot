\set ON_ERROR_STOP on

BEGIN;

-- This fixture is exclusively for the disposable test database.
DO $guard$
BEGIN
    IF current_database() <> 'steppilot_test'
        OR current_user <> 'postgres' THEN
        RAISE EXCEPTION
            'Retention fixture requires the test database';
    END IF;

    IF EXISTS (SELECT 1 FROM steppilot.runs) THEN
        RAISE EXCEPTION
            'Apply the base integration fixture first';
    END IF;
END
$guard$;

-- The base fixture already contains:
-- 004: an active visitor session
-- 005: an expired visitor session

-- Add an expired visitor whose active work must be retained,
-- two expired unreferenced sessions, and a live owner session.
INSERT INTO steppilot.sessions (
    id,
    project_id,
    kind,
    token_hash,
    created_at,
    expires_at
)
SELECT
    fixture.id::uuid,
    '00000000-0000-4000-8000-000000000001'::uuid,
    fixture.kind,
    decode(repeat(fixture.digest, 32), 'hex'),
    statement_timestamp() - INTERVAL '2 hours',
    statement_timestamp() + fixture.expiry_offset
FROM (
    VALUES
        (
            '00000000-0000-4000-8000-000000000006',
            'visitor',
            '66',
            INTERVAL '-1 hour'
        ),
        (
            '00000000-0000-4000-8000-000000000007',
            'owner',
            '77',
            INTERVAL '-1 hour'
        ),
        (
            '00000000-0000-4000-8000-000000000008',
            'visitor',
            '88',
            INTERVAL '-1 hour'
        ),
        (
            '00000000-0000-4000-8000-000000000009',
            'owner',
            '99',
            INTERVAL '1 hour'
        )
) AS fixture(id, kind, digest, expiry_offset);

-- Construct 56 synthetic execution records:
--
-- 51 terminal runs from expired visitor 005.
--  1 terminal run from expired visitor 006.
--  2 active runs from expired visitor 006.
--  1 terminal run from live visitor 004.
--  1 terminal owner run.
--
-- 52 runs are eligible for deletion.
--  4 runs must be preserved.

WITH records AS (
    SELECT
        'visitor'::text AS actor_kind,
        '00000000-0000-4000-8000-000000000005'::uuid
            AS session_id,
        'interrupted'::text AS status
    FROM generate_series(1, 51)

    UNION ALL

    VALUES
        (
            'visitor',
            '00000000-0000-4000-8000-000000000006'::uuid,
            'interrupted'
        ),
        (
            'visitor',
            '00000000-0000-4000-8000-000000000006'::uuid,
            'queued'
        ),
        (
            'visitor',
            '00000000-0000-4000-8000-000000000006'::uuid,
            'running'
        ),
        (
            'visitor',
            '00000000-0000-4000-8000-000000000004'::uuid,
            'interrupted'
        ),
        (
            'owner',
            NULL::uuid,
            'interrupted'
        )
),
timed_records AS (
    SELECT
        records.*,
        CASE
            WHEN s.expires_at <= statement_timestamp()
                THEN s.created_at + INTERVAL '10 minutes'
            ELSE statement_timestamp()
        END AS occurred_at
    FROM records
    LEFT JOIN steppilot.sessions AS s
      ON s.id = records.session_id
)
INSERT INTO steppilot.runs (
    project_id,
    version_id,
    actor_kind,
    visitor_session_id,
    status,
    input,
    accepted_at,
    started_at,
    finished_at,
    next_event_seq
)
SELECT
    '00000000-0000-4000-8000-000000000001'::uuid,
    '00000000-0000-4000-8000-000000000003'::uuid,
    actor_kind,
    session_id,
    status,
    '{"email":"demo@example.invalid","plan":"Starter"}'::jsonb,
    occurred_at,
    CASE
        WHEN status <> 'queued' THEN occurred_at
    END,
    CASE
        WHEN status = 'interrupted' THEN occurred_at
    END,
    CASE status
        WHEN 'queued' THEN 2
        WHEN 'running' THEN 3
        ELSE 9
    END
FROM timed_records;

-- Construct four steps for every execution.
-- Interrupted runs have one interrupted attempt;
-- later steps were never executed.
INSERT INTO steppilot.step_runs (
    run_id,
    step_key,
    position,
    label,
    status,
    resolved_input,
    started_at,
    finished_at
)
SELECT
    r.id,
    step.definition ->> 'key',
    step.position,
    step.definition ->> 'label',
    CASE
        WHEN r.status <> 'interrupted' THEN 'waiting'
        WHEN step.position = 1 THEN 'interrupted'
        ELSE 'not_run'
    END,
    CASE
        WHEN r.status = 'interrupted'
            AND step.position = 1
        THEN '{"email":"demo@example.invalid"}'::jsonb
    END,
    CASE
        WHEN r.status = 'interrupted'
            AND step.position = 1
        THEN r.started_at
    END,
    CASE
        WHEN r.status = 'interrupted'
        THEN r.finished_at
    END
FROM steppilot.runs AS r
JOIN steppilot.workflow_versions AS v
  ON v.id = r.version_id
CROSS JOIN LATERAL
    jsonb_array_elements(v.definition -> 'steps')
    WITH ORDINALITY AS step(definition, position);

INSERT INTO steppilot.step_attempts (
    step_run_id,
    attempt_no,
    status,
    started_at,
    finished_at
)
SELECT
    id,
    1,
    'interrupted',
    started_at,
    finished_at
FROM steppilot.step_runs
WHERE status = 'interrupted';

-- Create execution events to verify cascading deletion.
INSERT INTO steppilot.run_events (
    run_id,
    seq,
    event_type,
    step_key,
    message,
    occurred_at
)
SELECT
    r.id,
    e.seq,
    e.event_type,
    e.step_key,
    'Synthetic retention test event.',
    r.accepted_at
FROM steppilot.runs AS r
CROSS JOIN (
    VALUES
        (1, 'run.queued', NULL::text),
        (2, 'run.started', NULL),
        (3, 'step.started', 'verify'),
        (4, 'step.interrupted', 'verify'),
        (5, 'step.not_run', 'pay'),
        (6, 'step.not_run', 'provision'),
        (7, 'step.not_run', 'welcome'),
        (8, 'run.interrupted', NULL)
) AS e(seq, event_type, step_key)
WHERE e.seq < r.next_event_seq;

COMMIT;