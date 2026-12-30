-- +goose Up
ALTER TABLE session_activity ADD COLUMN visibility INTEGER NOT NULL DEFAULT 0;
ALTER TABLE managed_messages ADD COLUMN accepted_at_ms INTEGER;
ALTER TABLE managed_attempts ADD COLUMN closed_to_corrections INTEGER NOT NULL DEFAULT 0;
ALTER TABLE managed_attempts ADD COLUMN queue_revision INTEGER;
ALTER TABLE managed_operations ADD COLUMN accepted_at_ms INTEGER;
ALTER TABLE managed_operations ADD COLUMN write_authorized INTEGER NOT NULL DEFAULT 0;
ALTER TABLE managed_operations ADD COLUMN edit_revision INTEGER NOT NULL DEFAULT 0;
ALTER TABLE managed_operations ADD COLUMN edit_owner TEXT;

CREATE INDEX managed_operation_origin ON managed_operations(owner,item_id) WHERE kind IN ('send','queue');
CREATE INDEX managed_operation_attempt ON managed_operations(owner,attempt_id,disposition);

-- Keep the existing visible placement when a matching write-intent fact exists.
UPDATE session_activity SET visibility = 2 WHERE managed_event IN (
    SELECT accepted.id FROM managed_events accepted
    WHERE accepted.kind = 'turn_accepted' AND EXISTS (
        SELECT 1 FROM managed_events sent
        WHERE sent.owner = accepted.owner AND sent.attempt_id = accepted.attempt_id
          AND sent.item_id = accepted.item_id AND sent.kind = 'input_sent'
    )
);

-- Preparing attempts have no write-intent position yet. Post their frozen members in order.
INSERT INTO managed_events(owner,attempt_id,kind,item_id)
SELECT m.owner,m.attempt_id,'ordinary_posted',m.item_id
FROM managed_attempts a JOIN managed_members m ON m.owner = a.owner AND m.attempt_id = a.id
WHERE a.outcome IS NULL AND a.delivery = 'preparing' AND NOT EXISTS (
    SELECT 1 FROM managed_events e
    WHERE e.owner = a.owner AND e.attempt_id = a.id AND e.kind = 'input_sent'
)
ORDER BY m.owner,m.attempt_id,m.position;

-- The prior writer did not fence native steering writes. Treat each admitted operation as possibly written.
UPDATE managed_operations SET write_authorized = 1 WHERE kind = 'steer' AND disposition = 'admitted';
INSERT INTO managed_events(owner,attempt_id,kind,item_id)
SELECT owner,attempt_id,'steer_admitted',id FROM managed_operations
WHERE kind = 'steer' AND disposition = 'admitted' ORDER BY rowid;

-- These times order migration facts, not submissions. Their original acceptance time is unknown.
INSERT INTO session_activity(task_id,caller_id,created_at_ms,managed_event,visibility)
SELECT owner,owner,0,id,CASE WHEN kind = 'steer_admitted' THEN 2 ELSE 0 END
FROM managed_events WHERE kind IN ('ordinary_posted','steer_admitted') ORDER BY id;
