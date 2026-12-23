# UI Time and Metadata Consistency Glossary

See the [Subfleet glossary](../../../terms.md) and the [Web Workbench glossary](../../features/web-workbench/terms.md) for general project terminology.

- **Entity timing**: The canonical timestamp-and-duration summary displayed for top-level or nested execution entities (chats and subagents) in navigation cards and detail headers, formatted as `Dec 21, HH:MM, <dur>`.
- **Operation timing**: The canonical timestamp (and optional execution duration) displayed on momentary steps inside a chat timeline or subagent transcript, omitting the date and placing optional duration to the left of a right-aligned `HH:MM` column (`10s  01:21`, or `01:21` for instantaneous events).
- **Parent navigation chip**: The compact clickable badge with a `corner-left-up` icon displayed in a nested subagent's detail header to navigate up to its parent subagent session.
- **Timing source of truth**: The single module per UI surface (`web/src/utils/time.ts` in Web UI, `internal/controller/watch/render/time.go` in TUI) that owns all human-facing date, time, and duration formatting rules.
