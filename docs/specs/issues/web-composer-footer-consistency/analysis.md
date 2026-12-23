# Analysis Results: Web Workbench Composer and Pane Footer Framing Consistency

This analysis examines why the active chat composer looks visually detached compared to the docked `Archive` footer in Web Workbench, checks how surrounding chrome and composer states behave, and compares concrete design options to inform the layout decision for [ISS.47](problem.md).

## Scope

- **In scope**: Structural framing, borders, surfaces, and spacing of `.sf-composer`, `.sf-composer-box`, `.sf-queue`, `.sf-composer-status`, `.sf-archive-footer`, `.sf-archived-bar`, and pane headers across dark and light themes.
- **Out of scope**: Composer editing behavior, keyboard shortcuts, queue mechanics, and panel header button hierarchy (already governed by [UI Controls and Navigation Guidelines](../../../guidelines/ui-controls-and-navigation.md)).

## Key definitions and abbreviations

- **Feed canvas (`--sf-bg`)**: Base background used for scrollable content areas (chat list, message timeline, right sidebar body).
- **Chrome surface (`--sf-surface`)**: Elevated surface used for structural panel headers, footers, and framed controls.
- **Structural divider (`--sf-border`)**: `1px` border separating adjacent panes and separating docked headers/footers from scrollable bodies.

## Executive Summary

Inspection of Web Workbench CSS and components confirms that every structural header and footer in the application uses docked edge-to-edge `--sf-surface` chrome separated by `1px solid var(--sf-border)`, except `.sf-composer`. The active composer is rendered directly on `--sf-bg` with outer margins, rounded corners, and no top divider, making it float visually next to the docked `Archive` footer.

**Impact**: LOW (visual cohesion and stream-boundary clarity).
**Recommended next step**: Adopt `OPT.01` (docked edge-to-edge composer consistent with `Archive` and pane headers) or, if keeping an inset bordered text input box is preferred, `OPT.02` (docked footer tray with inset input box mirroring `.sf-chat-tools`), then verify dark/light themes and queue/status states visually.

## Background and Context

Web Workbench follows a compact, desktop/IDE-style multi-pane layout with explicit `1px` pane splitters and quiet docked headers. When `Archive` has entries, its docked footer sits at the bottom-left of the screen right next to the center pane's composer, exposing the contrast between a docked chrome bar and a floating chat-card composer.

## Method and Data Sources

Static inspection of Web Workbench components and stylesheets:
- [web/src/styles.css](../../../../web/src/styles.css)
- [web/src/workbench.css](../../../../web/src/workbench.css)
- [web/src/components/Chats.tsx](../../../../web/src/components/Chats.tsx)
- [web/src/components/ChatListControls.tsx](../../../../web/src/components/ChatListControls.tsx)
- [web/src/components/Composer.tsx](../../../../web/src/components/Composer.tsx)
- [web/src/components/Queue.tsx](../../../../web/src/components/Queue.tsx)
- [web/src/components/ArchivedBar.tsx](../../../../web/src/components/ArchivedBar.tsx)
- [web/src/components/stream/floatingScrollNav.css](../../../../web/src/components/stream/floatingScrollNav.css)

No runtime changes or live browser prototypes were produced during this analysis.

## Observations

- Top chrome bars across all three panes (`.sf-chat-tools`, `.sf-task-head`, `.sf-side > header`, `.sf-review > header`) use `background: var(--sf-surface)`, `padding: 5px 8px`, and `border-bottom: 1px solid var(--sf-border)` ([web/src/styles.css](../../../../web/src/styles.css#L233-L240)).
- Inside `.sf-chat-tools`, rounded Ant Design inputs (`Search chats`, `Project` selector) sit inside the docked `--sf-surface` band ([web/src/components/ChatListControls.tsx](../../../../web/src/components/ChatListControls.tsx#L73-L108)).
- The left pane's bottom bar (`.sf-archive-footer`) uses `border-top: 1px solid var(--sf-border)` and `background: var(--sf-surface)` ([web/src/styles.css](../../../../web/src/styles.css#L500-L505)).
- The center pane's read-only footer for archived items (`.sf-archived-bar`) uses `border-top: 1px solid var(--sf-border)` and `background: var(--sf-surface)` ([web/src/workbench.css](../../../../web/src/workbench.css#L861-L868)).
- The center pane's active composer container (`.sf-composer`) uses `background: var(--sf-bg)` with `padding: 6px 14px 10px` and no `border-top` ([web/src/styles.css](../../../../web/src/styles.css#L550-L557)).
- Inside `.sf-composer`, `.sf-composer-box` is styled as an elevated rounded box (`background: var(--sf-surface); border: 1px solid var(--sf-border); border-radius: 10px`) with `:focus-within { border-color: var(--sf-accent) }` ([web/src/styles.css](../../../../web/src/styles.css#L572-L584)).
- `.sf-composer` also hosts `.sf-composer-status` (recovery banners/actions) and `.sf-queue` (a rounded `8px` bordered container with an internal `.sf-queue-head` bar and `.sf-queue-edit` card) stacked vertically above `.sf-composer-box` with `gap: 8px` ([web/src/components/Composer.tsx](../../../../web/src/components/Composer.tsx#L125-L132), [web/src/styles.css](../../../../web/src/styles.css#L594-L616)).
- The floating `↓` (Jump to latest) stream control is positioned inside `.sf-stream-viewport` at `bottom: 10px`, directly above `.sf-composer` ([web/src/components/stream/floatingScrollNav.css](../../../../web/src/components/stream/floatingScrollNav.css#L77-L79)).

## Analysis and Interpretations

- The visual clash is caused by mixing two layout metaphors across adjacent panes: docked IDE chrome (`--sf-surface` + edge-to-edge `1px` dividers) everywhere except the active composer, which uses a floating consumer-chat card (`--sf-bg` margins + rounded border + no top divider).
  - Evidence: Direct comparison of `.sf-archive-footer`, `.sf-archived-bar`, and `.sf-chat-tools` against `.sf-composer` and `.sf-composer-box` in [web/src/styles.css](../../../../web/src/styles.css) and [web/src/workbench.css](../../../../web/src/workbench.css).
- Switching between an active chat and an archived chat in the center pane also flips the footer geometry between floating (`.sf-composer`) and docked (`.sf-archived-bar`).
  - Evidence: Conditional rendering in [web/src/components/TaskActivity.tsx](../../../../web/src/components/TaskActivity.tsx#L236-L238) and CSS definitions of `.sf-archived-bar` vs `.sf-composer`.
- Any change to `.sf-composer` must explicitly account for three stacked states (composer alone, composer + `Queue` / inline queue edit card, composer + `OperationStatus` recovery bar) and for visual contrast in both dark and light themes, so borders do not double up awkwardly or lose `:focus-within` clarity.
  - Evidence: Component layout in [web/src/components/Composer.tsx](../../../../web/src/components/Composer.tsx#L125-L234) and [web/src/components/Queue.tsx](../../../../web/src/components/Queue.tsx#L183-L317).

## Hypotheses and Tests

No open hypotheses. All layout causes were verified directly in the stylesheets and components.

## Options and Trade-offs

- **OPT.01: Docked edge-to-edge composer (matching `Archive`, `ArchivedBar`, and pane headers)**
  - **Design**: Turn `.sf-composer` into a full-width docked footer panel (`background: var(--sf-surface)`, `border-top: 1px solid var(--sf-border)`, no outer card margins or `10px` outer box radius). Show focus via an accent top border or subtle inset accent indicator on `:focus-within`. When `Queue` or `OperationStatus` is visible, dock them flush above the editor as stacked full-width bands separated by `1px` horizontal dividers instead of nested rounded boxes.
  - **Pros**: Complete visual consistency with `Archive`, `ArchivedBar`, and all three pane headers; crisp termination line for the scrollable message stream and floating `↓` button; eliminates wasted outer margin space (fits compact desktop-workbench density); avoids double borders.
  - **Cons**: Moves away from the rounded floating chat-input look; requires careful `:focus-within` styling and light-theme surface tuning so the editor clearly reads as an editable input field rather than static chrome.
  - **Risks**: Low; purely CSS/layout adjustments in the composer and queue stack.
  - **Cost/effort**: Small (CSS updates + visual verification in dark/light themes across normal, focused, failed/recovery, and queued/editing states).
  - **When to choose**: When full IDE-style pane consistency and maximum space efficiency are the priority.

- **OPT.02: Docked footer tray (`border-top`) containing an inset rounded input box (mirroring `.sf-chat-tools`)**
  - **Design**: Give `.sf-composer` a full-width `border-top: 1px solid var(--sf-border)` and docked chrome background (`--sf-surface`), while keeping `.sf-composer-box` (and `.sf-queue`) as inset rounded controls inside that tray using a contrasting input background (for example `--sf-bg`, mirroring how `Search chats` and `Project` sit inside `.sf-chat-tools`).
  - **Pros**: Eliminates the "floating in mid-air" effect by anchoring the entire bottom region to the pane frame and aligning structurally with `Archive` and `.sf-chat-tools`; preserves the familiar rounded input box, crisp all-around `:focus-within` accent border, and clean visual separation between `Queue` and the main draft box.
  - **Cons**: Introduces nested borders (tray top border + inner box border) and consumes slightly more vertical padding than `OPT.01`.
  - **Risks**: Low; requires verifying contrast of `--sf-bg` inside `--sf-surface` in light mode (`#f6f8fa` inside `#ffffff`) as well as dark mode (`#0d1117` inside `#161b22`).
  - **Cost/effort**: Small (CSS updates + dark/light visual verification).
  - **When to choose**: When preserving a distinct rounded input box and strong all-around focus ring is preferred while still docking the bottom composer area to the pane grid.

- **OPT.03: Remove docked framing from `Archive` (and `ArchivedBar`) to match the floating composer (Not recommended)**
  - **Design**: Keep `.sf-composer` floating on `--sf-bg` and restyle `.sf-archive-footer` and `.sf-archived-bar` as borderless or floating bottom controls.
  - **Pros**: Keeps a consumer-chat floating aesthetic at the bottom of the screen.
  - **Cons**: Leaves the bottom mismatched against the docked top headers and rigid `1px` three-pane splitter grid; removes clear separation between scrolled chat list items and the `Archive` action.
  - **Risks**: Medium visual inconsistency across top vs. bottom chrome unless the entire workbench shell is redesigned.
  - **Cost/effort**: Small for footers only, large if redesigning the whole shell.
  - **When to choose**: Only if the workbench intentionally shifts away from docked IDE-style panes across the entire UI.

## Recommendation

Adopt **OPT.01** as the primary recommendation because it brings the active composer into full alignment with `Archive`, `ArchivedBar`, and every pane header in Web Workbench while reclaiming margin space and avoiding nested borders. If keeping a distinct rounded input box with an all-around focus ring is preferred, **OPT.02** is the clean alternative that stays consistent with the `.sf-chat-tools` header pattern.

## Action Plan

1. **P1**: Select between `OPT.01` and `OPT.02` (resolves `QST.01`).
2. **P2**: Update `.sf-composer`, `.sf-composer-box`, `.sf-queue`, and `.sf-composer-status` styles in `web/src/styles.css` (and `docs/guidelines/ui-controls-and-navigation.md` if establishing a canonical pane-footer rule).
3. **P3**: Visually verify dark and light themes across desktop and narrow viewports, covering: empty/active composer, focused composer, composer with `Queue` + inline queue edit card, composer with `OperationStatus` recovery bar, active `Archive` footer alignment, and floating `↓` scroll button clearance.

## Assumptions

- No assumptions.

## Open Questions

### QST.01: Preferred footer framing model (`OPT.01` vs `OPT.02`)

- **Purpose**: Decide whether the active composer should become a fully docked edge-to-edge panel (`OPT.01`) or keep an inset rounded input box inside a docked footer tray (`OPT.02`). Without this decision, implementation cannot proceed without risking rework.
- **Impact**: MEDIUM (determines the visual framing of the primary chat input across all managed chats).
- **Expected answer**: Selection of `OPT.01`, `OPT.02`, or a specified hybrid.
- **Work done so far**: Analyzed all pane headers, footers, theme tokens, queue/status states, and floating scroll navigation CSS.
- **Resolution**: To be decided before starting implementation of ISS.47.

## References

- [ISS.47 Problem Statement](problem.md) - Issue definition and observed symptoms.
- [UI Controls and Navigation Guidelines](../../../guidelines/ui-controls-and-navigation.md) - Existing Web Workbench surface and chrome rules.
- [web/src/styles.css](../../../../web/src/styles.css) - Styles for pane headers, `.sf-archive-footer`, `.sf-composer`, `.sf-composer-box`, and `.sf-queue`.
- [web/src/workbench.css](../../../../web/src/workbench.css) - Styles for `.sf-archived-bar`.
