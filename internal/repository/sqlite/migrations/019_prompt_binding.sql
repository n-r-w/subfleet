-- +goose Up
-- Prompt selection survives queue edits, frozen attempt membership and steering admission.
ALTER TABLE managed_messages ADD COLUMN binding TEXT NOT NULL DEFAULT 'null';
ALTER TABLE managed_operations ADD COLUMN binding TEXT NOT NULL DEFAULT 'null';
