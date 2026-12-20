# ISS.27: Back and Stop are adjacent in subagent details

[Problem and evidence](problem.md) · Status: Implemented

## Implemented solution

Kept `← Back` pinned top-right (aligned with Fitts's Law from the right Sessions panel), kept status/role badges non-interactive, and placed `■ Stop session` in a separated bottom-left action strip shown only while the session is running (`web/src/components/SessionHeader.tsx`, `MonitorShell.tsx`, `Stop.tsx`, `web/src/styles.css`).

## Constraints and alternatives

Keep Back anchored when the session finishes and Stop disappears. Retain the existing descendant review. Do not require an extra confirmation on every intentional leaf stop merely to compensate for adjacent targets.

## Verification

Covered by `web/src/components/MonitorShell.test.tsx`.
