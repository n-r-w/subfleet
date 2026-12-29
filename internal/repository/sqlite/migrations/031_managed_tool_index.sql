-- +goose Up
-- Accelerate tool-call correlation, span lookups, and subfleet native attempt projection.
CREATE INDEX managed_tools ON managed_events(owner, attempt_id, tool_id, kind, id)
    WHERE tool_id IS NOT NULL;
CREATE INDEX managed_tool_server ON managed_events(owner, attempt_id, tool_server)
    WHERE tool_server IS NOT NULL;
