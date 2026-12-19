-- +goose Up
CREATE TABLE managed_messages (
 owner TEXT NOT NULL REFERENCES managed_conversations(owner),
 id INTEGER NOT NULL, revision INTEGER NOT NULL, body TEXT NOT NULL, pending INTEGER NOT NULL,
 images TEXT NOT NULL DEFAULT '[]',
 PRIMARY KEY(owner,id)
);
CREATE INDEX pending_messages ON managed_messages(owner,id) WHERE pending=1;
