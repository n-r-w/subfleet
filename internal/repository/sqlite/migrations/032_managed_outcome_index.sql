-- +goose Up
-- Support outcome reads without scanning all managed events.
CREATE INDEX managed_events_outcome ON managed_events(id) WHERE outcome IS NOT NULL;
