# ISS.56: Changes tree nests interactive action buttons inside `<summary>` disclosure elements

[Issue register](../issues.md)

## Key definitions and abbreviations

- **Changes tree**: The hierarchical file and directory tree rendered in the right Inspector's `Changes` tab (`STAGED`, `CHANGES`, and `COMMITTED` groups).
- **Disclosure summary (`<summary>`)**: The native HTML interactive label for a `<details>` element. HTML and ARIA semantics disallow interactive descendants (such as `<button>` controls) inside `<summary>` because browsers expose `<summary>` as a single button-like disclosure trigger.
- **Row actions (`TreeActions`)**: Inline hover-revealed action buttons (`Stage`, `Unstage`, `Discard`, `Delete untracked`, and the `⋮` overflow menu trigger) attached to each group header, directory row, and file row in the Changes tree.

## Context

In Web Workbench, the right Inspector's `Changes` tab groups modified and committed files under collapsible section headers (`STAGED`, `CHANGES`, `COMMITTED`) and collapsible nested directory rows. Each section header and directory row displays inline Git mutation and overflow menu buttons alongside its disclosure toggle.

## Observed Problem

- PRM.01: Collapsible group headers and folder rows in the `Changes` tree render interactive `<button>` controls inside native `<summary>` elements, violating HTML interactive-content rules, degrading keyboard and assistive-technology accessibility, and flooding browser DevTools Issues with hundreds of disallowed-descendant errors on large change trees.
  - PRB.01: Opening a chat or checkout with many modified directories in the `Changes` tab triggers Chromium DevTools `Interactive element inside of a <summary> element` errors for every rendered action button inside group headers and folder rows (for example, 245 issues reported on a single open `Changes` pane).
  - PRB.02: Because `<summary>` acts as an interactive disclosure button in browsers and screen readers, nesting separate `<button>` controls inside `<summary>` creates inconsistent focus, activation, and screen-reader announcements compared with sibling disclosure controls such as the `Files` project tree.

## Affected Audience

Web Workbench operators inspecting Git changes in the `Changes` tab, especially when navigating by keyboard, using assistive technologies, or diagnosing UI issues in browser DevTools.

## Evidence

- Observed in Chromium-based browser DevTools (`Issues` panel) while viewing `Changes` (`?panel=changes`): `245 · Interactive element inside of a <summary> element` (`An interactive element was found within a <summary> element. These elements won't consistently be accessible to people navigating by keyboard or using assistive technology.`).
- In [ChangesTree.tsx](../../../../web/src/components/changes/ChangesTree.tsx#L73-L93), each top-level change group (`STAGED`, `CHANGES`, `COMMITTED`) renders `<details open>` with `<ActionRow as="summary">` containing `<TreeActions>` (which renders inline `<button>` elements for Git mutations and the `⋮` dropdown trigger).
- In [ChangesTree.tsx](../../../../web/src/components/changes/ChangesTree.tsx#L238-L257), every nested directory row renders `<details open>` with `<ActionRow as="summary">` containing `<TreeActions>`.
- In [ChangesTree.tsx](../../../../web/src/components/changes/ChangesTree.tsx#L262-L279), the root `./` directory group row renders `<details open>` with `<ActionRow as="summary">` containing `<TreeActions>`.
- By contrast, the sibling `Files` tree ([ProjectTree.tsx](../../../../web/src/components/files/ProjectTree.tsx#L118-L143)) uses separate sibling row controls without nesting buttons inside `<summary>`.

## Impact

LOW–MEDIUM. Pointer clicks generally work in desktop browsers, but keyboard and assistive-technology accessibility is broken for `Changes` group and folder actions, and Chromium DevTools Issues is flooded with hundreds of HTML conformance errors on repositories with many modified directories.

## Current State

`ChangesTree` relies on native `<details>`/`<summary>` elements for group and folder collapsing while placing `<TreeActions>` buttons directly inside `<ActionRow as="summary">`.

## Desired State

Collapsible group headers and directory rows in `ChangesTree` separate disclosure toggling from row action buttons without nesting interactive elements inside `<summary>`, preserving existing visual layout, hover reveal, right-click context menus, and keyboard accessibility with zero DevTools `Interactive element inside of a <summary> element` issues.

## Problem Boundary

Covers `<details>`/`<summary>` markup with interactive descendants in Web Workbench's `Changes` tree (`ChangesTree`). Other `<details>`/`<summary>` disclosures without interactive descendants (for example, transcript step rows or error technical-details toggles) and Git mutation semantics are outside this issue.

## Assumptions

- No unverified assumptions; all affected `<summary>` sites were verified directly in `web/src/components/`.

## Open Questions

None.
