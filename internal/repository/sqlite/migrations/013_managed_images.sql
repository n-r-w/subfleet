-- +goose Up
-- Ordered image metadata follows the original text. Keep binary data out of snapshots.
ALTER TABLE managed_messages ADD COLUMN images TEXT NOT NULL DEFAULT '[]';
ALTER TABLE managed_operations ADD COLUMN images TEXT NOT NULL DEFAULT '[]';
CREATE TABLE managed_image_blobs (
 owner TEXT NOT NULL REFERENCES managed_conversations(owner),
 part_id TEXT NOT NULL,
 content BLOB NOT NULL,
 PRIMARY KEY(owner,part_id)
);
