-- +goose Up
-- Membership survives returns to pending; an unsent message can later be withdrawn.
CREATE TABLE managed_members (
 owner TEXT NOT NULL, attempt_id INTEGER NOT NULL, position INTEGER NOT NULL,
 message_id INTEGER NOT NULL, item_id TEXT NOT NULL,
 PRIMARY KEY(owner,attempt_id,position),
 UNIQUE(owner,attempt_id,item_id),
 FOREIGN KEY(owner,attempt_id) REFERENCES managed_attempts(owner,id)
);
INSERT INTO managed_members(owner,attempt_id,position,message_id,item_id)
 SELECT owner,id,0,message_id,'instruction' FROM managed_attempts WHERE message_id IS NOT NULL;
ALTER TABLE managed_attempts DROP COLUMN message_id;
