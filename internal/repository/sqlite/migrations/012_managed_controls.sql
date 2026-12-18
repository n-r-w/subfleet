-- +goose Up
ALTER TABLE managed_conversations ADD COLUMN provisional_id TEXT;
ALTER TABLE managed_chats ADD COLUMN controls TEXT NOT NULL DEFAULT '{}';
CREATE TABLE managed_messages (
 owner TEXT NOT NULL REFERENCES managed_conversations(owner),
 id INTEGER NOT NULL, revision INTEGER NOT NULL, body TEXT NOT NULL, pending INTEGER NOT NULL,
 PRIMARY KEY(owner,id)
);
CREATE INDEX pending_messages ON managed_messages(owner,id) WHERE pending=1;
INSERT INTO managed_messages SELECT owner,id,1,prompt,0 FROM managed_attempts;
UPDATE managed_chats SET controls=json_object('LastID',coalesce(
 (SELECT max(id) FROM managed_messages WHERE owner=orchestrator_id),0));
ALTER TABLE managed_attempts ADD COLUMN message_id INTEGER;
UPDATE managed_attempts SET message_id=id;
ALTER TABLE managed_attempts DROP COLUMN prompt;
ALTER TABLE managed_attempts ADD COLUMN queued INTEGER NOT NULL DEFAULT 0;
ALTER TABLE managed_attempts ADD COLUMN selection TEXT NOT NULL DEFAULT '{}';
ALTER TABLE managed_operations ADD COLUMN item_id INTEGER;
UPDATE managed_operations SET item_id=attempt_id WHERE kind='send';
ALTER TABLE managed_operations ADD COLUMN revision INTEGER;
ALTER TABLE managed_operations ADD COLUMN run_id TEXT;
ALTER TABLE managed_operations ADD COLUMN input TEXT;
ALTER TABLE managed_operations ADD COLUMN capability_revision INTEGER;
