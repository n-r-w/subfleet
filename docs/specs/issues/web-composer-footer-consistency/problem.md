# ISS.47: Inconsistent framing between the docked Archive footer and the floating chat composer

[Issue register](../issues.md) · [Analysis and design proposals](analysis.md)

## Key definitions and abbreviations

- **Docked pane chrome**: Full-width header or footer bars rendered on the elevated chrome surface (`--sf-surface`), flush with the vertical pane borders, and separated from the scrollable pane body by a `1px` structural divider (`--sf-border`).
- **Chat composer**: The bottom input area of an active managed chat in the center pane, containing status/recovery notices, the pending message queue (when present), and the message input editor with its toolbar.
- **Archive footer**: The bottom control strip of the left Chats pane showing `Archive <N>` (or `Empty archive <N>` while inside Archive view).

## Context

Web Workbench organizes its desktop layout into three vertical panes separated by `1px` borders: the left Chats pane, the center Main Chat pane, and the right Activity/Changes pane. Top headers across all three panes and bottom footers in the left pane (`Archive`) and archived center views (`Archived chat · read-only` / `Archived session · read-only`) share one docked pane-chrome treatment. In an active managed chat, however, the bottom input area uses a detached floating card style instead.

## Observed Problem

- PRM.01: Bottom pane controls in Web Workbench mix two incompatible framing models, making the active chat composer appear visually unanchored next to the framed `Archive` footer and pane borders.
  - PRB.01: When viewing an active managed chat with the left Chats sidebar open and at least one archived item present, the bottom of the left pane is closed by a full-width docked `Archive` footer strip with a `1px` top border, while the adjacent bottom of the center pane has no top divider and renders the chat input as a rounded card inset from all edges on the scrollable feed canvas. The composer looks like it floats in empty space rather than belonging to the same framed pane structure.
  - PRB.02: When the message stream scrolls above the composer, there is no horizontal pane boundary separating the scrollable content area from the static input region below it, whereas top headers and the read-only archived chat footer draw an explicit edge-to-edge boundary.
  - PRB.03: When queued messages or operation status banners appear above the active composer, they stack as additional inset blocks on the same feed canvas without a unified footer boundary, reinforcing the visual disconnect from the docked chrome around the rest of the workspace.

## Affected Audience

Web Workbench users interacting with active managed chats across desktop and narrow viewports in both dark and light themes.

## Evidence

- [web/src/styles.css](../../../../web/src/styles.css#L233-L240): All panel headers (`.sf-side > header`, `.sf-review > header`, `.sf-task-head`, `.sf-chat-tools`) share `background: var(--sf-surface)` and `border-bottom: 1px solid var(--sf-border)`.
- [web/src/styles.css](../../../../web/src/styles.css#L500-L505) and [web/src/components/Chats.tsx](../../../../web/src/components/Chats.tsx#L339-L353): `.sf-archive-footer` renders a full-width docked footer with `border-top: 1px solid var(--sf-border)` and `background: var(--sf-surface)`.
- [web/src/workbench.css](../../../../web/src/workbench.css#L861-L868) and [web/src/components/ArchivedBar.tsx](../../../../web/src/components/ArchivedBar.tsx#L8-L14): `.sf-archived-bar` (the center pane footer for archived tasks) uses the same full-width `border-top: 1px solid var(--sf-border)` and `background: var(--sf-surface)`.
- [web/src/styles.css](../../../../web/src/styles.css#L550-L584) and [web/src/components/Composer.tsx](../../../../web/src/components/Composer.tsx#L124-L234): `.sf-composer` uses `background: var(--sf-bg)` with `padding: 6px 14px 10px` and no `border-top`, wrapping a rounded `.sf-composer-box` (`border: 1px solid var(--sf-border); border-radius: 10px; background: var(--sf-surface)`) and rounded `.sf-queue` (`border-radius: 8px`).

## Impact

LOW. The visual mismatch does not block chat functionality, but it weakens visual cohesion across adjacent panes and blurs the boundary between the scrollable chat feed and the static composer area.

## Current State

- Every pane header, the left `Archive` footer, and the archived-chat bottom notice are docked edge-to-edge on `--sf-surface` with a `1px` `--sf-border` divider.
- The active chat composer is the sole footer region rendered without a top divider, floating with outer margins and rounded corners on the `--sf-bg` feed background.

## Desired State

- The active chat composer and adjacent pane footers follow one consistent visual framing convention across Web Workbench, clearly separating the scrollable chat stream from the input area in both dark and light themes, including when queued messages or status notices are visible.

## Problem Boundary

Visual framing and footer boundary consistency for the Web Workbench chat composer, pending queue / status stack inside the composer zone, and adjacent pane footers (`Archive` and `ArchivedBar`). Excludes composer behavior, input mechanics, and non-footer controls.

## Assumptions

No assumptions.

## Open Questions

None at the problem level. Candidate design directions are captured in [analysis.md](analysis.md).
