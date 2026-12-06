# Problem Statement

## Key definitions and abbreviations

See `docs/terms.md` for `backend`, `driver`, `profile`, `host agent`, `orchestrator`, `session`, `turn`, `settlement`, `resumption`, and `watch`.

## Context

Subfleet currently runs Antigravity (`agy`) subagents exclusively through the `tmux_session` driver (`internal/driver/tmux` and `internal/driver/tmux/antigravity`), launching the interactive `agy` TUI inside a `tmux` pane and tracking session lifecycle by inspecting terminal output, PID presence locks, and internal transcript files (`transcript_full.jsonl`, `conversation_summaries.db`, `conversations/<id>.db`).

## Observed Problem

- PRM.01: Operators and host agents cannot rely on stable, predictable Antigravity (`agy`) sessions in Subfleet because interactive `tmux` terminal automation is inherently fragile and breaks when TUI behavior, internal file formats, or interactive execution flows change, resulting in failed or stuck turns, inaccurate progress/error reporting, and ongoing manual troubleshooting. Scenario: an operator and host agent run Antigravity subagent sessions in Subfleet (startup, prompt submission, progress observation, follow-up/steering, interruption, settlement, and resumption) expecting consistent, reliable turn execution. Step at which it breaks now: configuration loading (`internal/config/catalog.go`, `resolveBackend`) binds `antigravity` exclusively to `driver.TmuxSession` (`internal/driver/tmux` + `internal/driver/tmux/antigravity`), which requires `tmux` on `PATH` (`internal/driver/tmux/service.go`) and controls the interactive TUI through screen/log readiness heuristics (`readiness`), keystroke submission and interruption (`submission.go`, `interrupt.go`), presence-lock session discovery (`discovery/presence_lock.go`), and reverse-engineered polling of internal JSONL/SQLite/protobuf files (`observation/transcript_sqlite.go`, `observation/checkpoint.go`, `status/conversation_error.go`). Examples: recurring breakage on interactive `agy` sessions caused by TUI readiness shifts, keystroke timing, backgrounded tool-call tracking desynchronization, internal SQLite/protobuf schema changes, and `tmux` host dependency.

## Affected Audience

- Local developer/operator configuring, monitoring, and maintaining Antigravity subagents in Subfleet.
- Host agents and orchestrators delegating tasks to Antigravity subagents over MCP.

## Evidence

- Source inspection of `internal/config/catalog.go`, `internal/driver/tmux/{service.go,launch.go,submission.go,interrupt.go,observation.go}`, and `internal/driver/tmux/antigravity/{readiness,discovery,observation,status}` showing dependence on `tmux`, screen/log readiness heuristics, keystroke delivery, presence locks, and internal JSONL/SQLite/protobuf files.

## Impact

**HIGH.**

- **Unreliable Antigravity session execution (`PRM.01`, HIGH)**: Delegated Antigravity turns can fail, stall, or misreport progress and outcomes whenever interactive TUI behavior or internal storage shifts, requiring repeated fixes and manual recovery while keeping `tmux` as a hard host dependency.

## Current State

- `internal/config/catalog.go` maps `antigravity` exclusively to `driver.TmuxSession` with profile `driver.Antigravity`.
- `internal/driver/tmux/service.go` requires `tmux` on `PATH` for every Antigravity session.
- Antigravity startup, session identity discovery, prompt delivery, interruption, and turn settlement all depend on interactive TUI state, keystrokes, presence locks, and internal JSONL/SQLite/protobuf files.

## Desired State

- Operators and host agents can run Antigravity subagent sessions in Subfleet reliably and predictably without depending on fragile interactive `tmux` terminal automation, while keeping the existing `tmux` mode available as a separate option.

## Problem Boundary

- **In scope**: Unreliable Antigravity (`agy`) session execution in Subfleet caused by depending exclusively on interactive `tmux` terminal automation.
- **Out of scope**: Removing or deprecating the existing `tmux` mode for Antigravity; existing non-Antigravity drivers (`pi_rpc`, `codex_app_server`).

## Assumptions

No unverified assumptions affect whether this problem exists.

## Open Questions

No open questions remain for the problem definition.
