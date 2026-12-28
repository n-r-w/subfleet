# Problem Statement

## Key definitions and abbreviations
- **Web Workbench**: Subfleet's browser-based operator interface for running and inspecting chats, subagents, diffs, and project files.
- **Right Inspector**: The collapsible, resizable right-hand panel in Web Workbench currently hosting `Activity`, `Changes`, and `Files`.
- **Worktree**: A Git checkout directory (main or linked worktree) associated with a chat or delegated subagent.
- **PTY session**: A daemon-owned pseudo-terminal process running an interactive host shell in a verified working directory.

## Context
Developers using Web Workbench routinely alternate between prompting agents, reviewing changed files, and running local commands (tests, linters, Git commands, build scripts, or interactive inspection tools) in the chat's or subagent's worktree directory. Because managed chats frequently live in isolated worktrees under Subfleet's state directory, finding and navigating to the exact worktree in an external terminal requires copying paths and switching windows repeatedly.

## Observed Problem
- PRM.01: Developers working in Web Workbench cannot run interactive shell commands inside the active chat's or subagent's worktree without leaving the browser and manually navigating to that directory in an external terminal.
  - PRB.01: While inspecting a chat in a linked worktree, a developer wants to run `go test`, `git status`, or a build command in that checkout. Today, Web Workbench offers no interactive shell, so the developer must copy the worktree path from the header or file browser, open an external terminal, `cd` to the path, and switch windows back and forth to compare output with the chat.
  - PRB.02: When working across multiple concurrent chats or a subagent with its own linked worktree, switching context in Web Workbench leaves external terminal windows pointing at previous directories, making it easy to run destructive or misleading commands in the wrong checkout.
  - PRB.03: Even if a terminal surface were placed inside the existing right Inspector panel, the current `560 px` maximum panel width caps horizontal columns too tightly on wide monitors for test output, Git logs, and tabular CLI output.

## Affected Audience
Single-developer Subfleet operators working in Web Workbench on desktop and remote browser sessions.

## Evidence
- `docs/roadmap.md` (`RM13`) tracks the missing embedded terminal capability for Web Workbench.
- `web/src/state/usePanels.ts` caps `sizes.Activity.max` at `560` pixels regardless of available monitor width, even though dynamic viewport budgeting (`width - 360`) already protects the center chat pane.
- `web/src/components/shell/MonitorShell.tsx` exposes only `Activity`, `Changes`, and `Files` inside the right Inspector panel with no shell surface.

## Impact
MEDIUM: Repeated window switching, manual `cd` into temporary worktree paths, and worktree mix-ups slow down the edit-verify-prompt loop during everyday coding in Web Workbench, and become acute when accessing Web Workbench remotely over LAN without a separate SSH terminal open to each worktree.

## Current State
Web Workbench provides three right Inspector tabs (`Activity`, `Changes`, `Files`), bounded to at most `560 px` width on desktop. Operators must run all shell commands outside Web Workbench.

## Desired State
Operators can switch to a `Terminal` tab inside the right Inspector panel to run one or more interactive shell sessions directly inside the active chat's or viewed subagent's verified working directory, drag the right Inspector wider to the left whenever they want more horizontal space, and switch chats or reload the browser without losing running shells or recent scrollback.

## Problem Boundary
Covers interactive operator shell sessions inside Web Workbench scoped to an open chat or viewed subagent working directory, together with raising the right Inspector panel's horizontal resize limit. Out of boundary: agent-executed shell tools, persistent survival across daemon restarts, global keyboard shortcuts, row context-menu terminal launchers, or standalone pop-out terminal windows.

## Assumptions
- The Subfleet daemon runs on a Unix-like host (Linux/macOS) supporting PTY allocation and POSIX process-group signals.
- Operators run a modern desktop or mobile browser supporting WebSockets and Canvas/DOM rendering used by xterm.js.

## Open Questions
None. All key interaction, placement, and scoping constraints are settled.
