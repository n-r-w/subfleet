-- +goose Up

ALTER TABLE sessions ADD COLUMN attempt_id INTEGER NOT NULL DEFAULT 1;

-- Prompt numbers can be reused after refusal. Only the admission ID is unique.
CREATE TABLE execution_attempts (
    session_id TEXT NOT NULL REFERENCES sessions(id),
    attempt_id INTEGER NOT NULL,
    prompt_number INTEGER NOT NULL,
    phase TEXT NOT NULL,
    evidence_seq INTEGER,
    PRIMARY KEY (session_id, attempt_id)
);

-- Give each recorded disposition an identity. An accepted turn's later result
-- is not a second candidate; a refused retry of the same number is.
-- For an overlapping turn the uncertainty on its synthetic result takes
-- precedence over the slot allocated by turn_accepted.
WITH turn_evidence AS (
    SELECT session_id, prompt_number,
        coalesce(max(seq) FILTER (WHERE json_extract(payload_json,'$.failure.uncertain')), min(seq)) AS seq
    FROM session_events
    WHERE kind IN ('turn_accepted','turn_steered','steering_failed','turn_finished')
    GROUP BY session_id, prompt_number
), evidence AS (
    SELECT session_id, prompt_number, seq FROM turn_evidence
    UNION ALL
    SELECT session_id, prompt_number, seq FROM session_events WHERE kind='submission_failed'
), dispositions AS (
    SELECT e.session_id, e.seq, e.prompt_number,
        CASE
            WHEN e.kind IN ('turn_accepted','turn_steered') THEN 'acknowledged'
            WHEN json_extract(e.payload_json,'$.failure.code') = 'daemon_shutdown'
              OR json_extract(e.payload_json,'$.outcome') = 'stopped' THEN 'canceled'
            WHEN e.kind = 'steering_failed' OR json_extract(e.payload_json,'$.failure.uncertain') THEN 'uncertain'
            WHEN json_extract(e.payload_json,'$.failure.code') = 'prompt_refused' THEN 'refused'
            WHEN e.kind = 'turn_finished' AND e.prompt_number=1 AND s.turn_started_at_ms IS NOT NULL THEN 'acknowledged'
            ELSE 'unsuccessful'
        END AS phase
    FROM evidence d JOIN session_events e ON e.session_id=d.session_id AND e.seq=d.seq
    JOIN sessions s ON s.id=e.session_id
), candidate AS (
    SELECT s.id, s.prompt_number + (s.status <> 'starting') AS number, s.status,
        (SELECT e.seq FROM session_events e WHERE e.session_id=s.id
           AND e.prompt_number=s.prompt_number + (s.status <> 'starting')
           AND e.kind IN ('input_sent','input_queued','submission_failed') ORDER BY e.seq DESC LIMIT 1) AS seq
    FROM sessions s
), attempts AS (
    SELECT session_id, seq, prompt_number, phase FROM dispositions
    UNION ALL
    SELECT c.id, c.seq, c.number, CASE e.kind
        WHEN 'input_sent' THEN 'dispatching' WHEN 'input_queued' THEN 'queued' ELSE 'preparing' END
    FROM candidate c LEFT JOIN session_events e ON e.session_id=c.id AND e.seq=c.seq
    WHERE e.kind IN ('input_sent','input_queued') OR (c.status='starting' AND c.seq IS NULL)
)
INSERT INTO execution_attempts(session_id,attempt_id,prompt_number,phase,evidence_seq)
SELECT session_id, row_number() OVER (PARTITION BY session_id ORDER BY seq NULLS LAST), prompt_number, phase, seq
FROM attempts;

-- A saved summary without journal evidence still needs an execution boundary.
INSERT INTO execution_attempts(session_id,attempt_id,prompt_number,phase)
SELECT id, 1, prompt_number, CASE WHEN turn_started_at_ms IS NOT NULL THEN 'acknowledged' ELSE 'unsuccessful' END
FROM sessions s WHERE NOT EXISTS (SELECT 1 FROM execution_attempts a WHERE a.session_id=s.id);

UPDATE sessions SET attempt_id=(SELECT max(attempt_id) FROM execution_attempts WHERE session_id=sessions.id);
