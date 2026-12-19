# Problem Statement

**ISS.08 — Fixed.**

## Context

The web UI session detail header ([SessionHeader.tsx](../../../../web/src/components/SessionHeader.tsx#L54-L65)) currently displays two timestamps: `Created:` (`session.created_at`) and `Last change:` (`session.latest_activity_at`).

## Observed Problem

1. `Last change` does not update while an agent is actively working and only changes once work finishes, which looks inconsistent and misleading during live monitoring.
2. As a raw timestamp, `Last change` provides little practical value compared to knowing how long the agent has been working or took to complete its work.

## Affected Audience

Operators monitoring live or completed agent sessions in the web UI.

## Desired State

Replace `Last change` in the session detail header with the agent's work duration (how long the agent has been running / worked), updating meaningfully during active work and reflecting total work time once finished.
