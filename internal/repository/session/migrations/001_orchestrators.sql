-- +goose Up
CREATE TABLE sequences (
    name TEXT PRIMARY KEY NOT NULL,
    last_value INTEGER NOT NULL
);

CREATE TABLE orchestrators (
    id TEXT PRIMARY KEY NOT NULL,
    token_hash TEXT UNIQUE NOT NULL,
    initialized_at_ms INTEGER NOT NULL,
    last_local_seq INTEGER NOT NULL DEFAULT 0
);
