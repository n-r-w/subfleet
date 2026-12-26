# RM43 Approved Design Notes: Subagent Context Window Usage

See [problem.md](problem.md) for the problem statement and boundary.

## Scope and Persistence

- Collect, persist, and display context window utilization for delegated subagents across backends that report structured context telemetry (ACP, Codex, and Pi).
- Expose optional `context_usage` on `WebSessionSummary` and `WebSessionDetail`.
- Update open Web Workbench views live without creating synthetic transcript entries.
- Persist the latest snapshot in SQLite so completed and reopened subagents retain their last known usage across reloads and daemon restarts.

## Approved UI Placement and States

- **Subagent Detail header:** Render a compact mini-ring + rounded integer percentage inline in the `SessionHeader` metadata strip after entity timing (`· ○ 42%`) inside the non-truncating timing slot so the working directory path shrinks first on narrow viewports.
- **Subagents panel cards:** Render the same compact mini-ring + percentage right-aligned on the bottom timing row (`.sf-card-time`) of each card in the right `Subagents` list without changing card height.
- **Popover and thresholds:** Hovering over or tapping the indicator opens a read-only `Context window` popover (`<used>/<limit> (<pct>%)` + progress bar, without manual compaction actions), using the same thresholds as managed chats (`<70%` accent, `70-89%` warning, `>=90%` danger). Clamp the visual arc and label to `100%` on overshoot while preserving exact figures in the popover.
- **Unavailable telemetry:** Omit the indicator completely without placeholders when telemetry is unavailable (for example, `tmux`, newly started subagents before their first report, or explicit post-compaction clears).

## Design Assets

- Interactive mockup: [mockup.html](mockup.html)
- Approved dark theme preview: [dark.png](dark.png)
- Approved light theme preview: [light.png](light.png)
