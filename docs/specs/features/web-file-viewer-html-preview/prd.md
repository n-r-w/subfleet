# Idea: Sandboxed HTML Preview in the File Viewer

## Definitions

See [terms.md](terms.md), the [File Viewer glossary](../web-monitor-file-viewer/terms.md), the [Web Monitor glossary](../web-monitor/terms.md), and the [Subfleet glossary](../../../terms.md).

## Context and Problem

See [problem.md](problem.md) for the observed problems (`PRM.01`: `PRB.01`, `PRB.02`), affected audience, evidence, impact, boundaries, and assumptions.

## Goal

Enable local and remote operators to inspect referenced standalone HTML artifacts (interactive UI mockups, diagrams, and visual reports) directly in the Subfleet File Viewer as live rendered pages in both the inline drawer and separate browser tabs, with seamless switching to raw syntax-highlighted source and line references, while strictly isolating rendered HTML from the Subfleet Web UI origin and host filesystem without restricting the HTML artifact's own external CDN or media assets.

## Affected Scenarios

- Opening a referenced `.html` or `.htm` artifact from an agent answer, tool argument, prompt, or opened Markdown document in the inline File Viewer drawer and interacting with its UI controls, tabs, or theme toggles.
- Opening a referenced HTML artifact with a line reference (for example `#L42-L58` or `:42`) directly into raw syntax-highlighted source at the target lines, and switching between `Preview` and `Raw`.
- Opening an HTML artifact at full viewport width in a dedicated separate File Viewer tab (via `Open in new tab` or `Ctrl`/`Cmd`/middle-click), and opening the direct full-viewport rendered page from the standalone File Viewer tab.
- Viewing both completely offline self-contained HTML mockups (inline CSS, inline JS, inline SVG, `data:` media) and HTML reports or diagrams referencing external CDN libraries, fonts, or images.
- Copying raw HTML source and downloading HTML artifacts locally as non-executing file attachments in both local-only and LAN modes.
- Handling oversized, binary/non-UTF-8, deleted, unreadable, or expired-grant HTML references cleanly.

## Scope and Non-Scope

### In scope

- Rendered HTML preview with a `Preview / Raw` mode switch for authorized `.html` and `.htm` files in both the inline File Viewer drawer and the dedicated separate File Viewer tab, matching Markdown viewer interaction patterns.
- Opening HTML links with `#L...` / `:line` locators in `Raw` mode with target line highlighting and clickable line-jump chip back from `Preview` to `Raw`.
- Separate-tab viewing: full-width dedicated File Viewer tab (with `Preview / Raw`, `Copy`, `Download`, and conversation return navigation), plus a direct rendered preview tab launched from the standalone File Viewer tab (`Open rendered page in new tab`).
- Strict opaque-origin sandbox isolation (`allow-scripts` without `allow-same-origin`) for rendered HTML while preserving the parent Subfleet Web UI content security policy unchanged and leaving external CDN libraries and assets unrestricted for the opened HTML artifact.
- Preserving existing raw source copy, syntax highlighting, line numbers, non-inline attachment downloads (`nosniff`, `attachment`), 2 MiB preview size limit, Drawer grant recovery, and existing File Viewer security guarantees (`RM10` `NRQ.01`, `NRQ.02`).
- Technology-agnostic conceptual UI mockup ([mockup.html](mockup.html)) fixing user flows, information hierarchy, and key states.

### Out of scope

- Inline HTML visual blocks or widgets embedded directly inside the chat message stream.
- Serving multi-file web applications or resolving relative filesystem directories, sibling JS/CSS bundles, or local host assets from inside a rendered HTML preview.
- Filtering external CDN domains or blocking outbound network requests initiated by the rendered HTML artifact itself (opaque-origin sandboxing isolates Subfleet while keeping external prototypes and diagrams unrestricted for the single owner of this local developer tool).
- Server-side snapshot caching or version-pinning of mutable host files between separate viewer requests.
- Running auxiliary external HTTP daemons outside Subfleet.
- Rendering `.xml` or `.xhtml` files as active HTML pages (they remain syntax-highlighted source text).

## Requirements

### Functional Requirements

- [X] FRQ.01: **HTML preview classification and extension scope.** Authorized regular host files with `.html` or `.htm` extensions (case-insensitive, preserving existing symlink-target extension fallback when a symlink has no extension) are recognized as previewable HTML documents when they are valid UTF-8 within the 2 MiB preview size limit. `.xml` and `.xhtml` files remain plain syntax-highlighted source text.
- [X] FRQ.02: **`Preview / Raw` mode switch and line-reference parity.** In both the File Viewer drawer and the dedicated standalone File Viewer tab, previewable HTML files display the same `Preview | Raw` mode toggle, file identity metadata, `Copy` (copying raw HTML source), `Download`, and `Open in new tab` controls as Markdown previews:
  - Opening an HTML file without a line reference starts in `Preview` mode (live rendered page).
  - Opening an HTML file with a line reference (for example `#L42-L58` or `:42`) starts in `Raw` mode scrolled to and highlighting the target lines, matching Markdown behavior.
  - Clicking the line-reference chip in the header from `Preview` mode switches to `Raw` mode and jumps to the referenced lines.
  - Switching between `Preview` and `Raw` preserves the viewer state without losing transcript context in the drawer or history in a standalone tab; switching from `Raw` to `Preview` refreshes file inspection so edited files, expired Drawer grants, or missing/oversized files are reconciled cleanly.
- [X] FRQ.03: **Interactive live rendering of self-contained and external-resource HTML.** In `Preview` mode, the File Viewer renders the HTML artifact as an interactive web page filling the viewer body without nested double scrollbars:
  - Self-contained single-file HTML artifacts with inline `<style>`, inline `<script>`, inline event handlers, inline `<svg>`, and `data:` media render and respond to user interactions (such as tabs, filters, modals, and theme switches) completely offline.
  - HTML artifacts referencing external CDN libraries, stylesheets, images, or fonts render those external resources when the operator's browser has network access.
  - Unstyled HTML documents without an explicit page background render legibly on a standard light canvas even when the Subfleet Web UI is in dark theme, while styled documents control their own background and theme cleanly.
  - Empty (0-byte) valid HTML files render an empty preview canvas without errors and keep `Copy` disabled in `Raw` mode.
- [X] FRQ.04: **Separate-tab viewing for full-viewport inspection.**
  - Activating `Open in new tab` from the File Viewer drawer or using standard browser new-tab link interactions (`Ctrl`/`Cmd`/middle-click) on an HTML file reference in a transcript or Markdown document opens the dedicated File Viewer tab at full viewport width with `Preview / Raw`, `Copy`, `Download`, and return navigation to the originating conversation.
  - Inside the standalone File Viewer tab, the operator can also activate `Open rendered page in new tab` to open the sandboxed rendered HTML document directly at full viewport dimensions without File Viewer chrome, enforcing the same opaque-origin sandbox as embedded preview.
- [X] FRQ.05: **Preserved raw download and non-HTML rejection.**
  - Downloading an HTML artifact (via the `Download` action or non-preview file-content requests) continues to stream any file size as a non-inline attachment preserving the original filename with MIME sniffing disabled, never rendering or executing the file inline.
  - Rendered HTML preview is served only for authorized files classified as HTML within the 2 MiB valid-UTF-8 boundary; requesting rendered preview for any other granted file type (such as source code, Markdown, image, PDF, binary, or oversized HTML) is rejected.
- [X] FRQ.06: **Size limits, invalid encoding, grant recovery, and error handling.**
  - HTML files exceeding the 2 MiB preview size limit (matching Markdown and text previews) fall back to the existing oversized metadata card with immediate `Download` rather than attempting in-browser rendering.
  - Files with `.html`/`.htm` extensions containing binary NUL bytes or invalid UTF-8 fall back to the existing binary metadata card with immediate `Download`.
  - If a file grant expires or the file becomes missing, unreadable, or non-regular when opening or switching from `Raw` to `Preview`, the drawer attempts the existing automatic grant recovery and, when unrecoverable, displays the standard structured File Viewer error card.
  - Opening an `.html` file linked from an opened Markdown document works identically to opening it from a transcript, preserving Drawer `Back` and standalone browser `Back` navigation.

### Non-Functional Requirements

- [X] NRQ.01: **Strict opaque-origin sandbox and zero Web UI origin exposure.** Rendered HTML preview must execute strictly inside an opaque-origin sandbox (`allow-scripts` only; never granting same-origin access, top-level navigation, popups, form submission, or modal dialogs), preserving [web-monitor-file-viewer/prd.md](../web-monitor-file-viewer/prd.md) `NRQ.01`. Rendered HTML must never access the Subfleet Web UI DOM, storage, cookies, opener window, or mutating Subfleet APIs, and the parent Subfleet Web UI content security policy must not be weakened.
- [X] NRQ.02: **Authorization, Antigravity token protection, referrer hygiene, and LAN parity.** Rendered HTML preview enforces the exact same session/task grant authorization, regular-file and symlink checks, Antigravity authentication token path denial ([web-monitor-file-viewer/prd.md](../web-monitor-file-viewer/prd.md) `NRQ.02`), uniform rejection without existence oracle, `no-referrer` header/iframe hygiene, and local/LAN admission rules as existing File Viewer endpoints.
- [X] NRQ.03: **Offline chrome and lazy-loaded viewer boundary.** Subfleet's File Viewer chrome, Markdown renderer, and syntax highlighter remain free of external runtime dependencies (external requests occur only when an opened user HTML artifact itself references external resources). HTML preview UI code and styles stay inside the deferred File Viewer chunk within startup bundle budgets.
- [X] NRQ.04: **Responsive usability across desktop and narrow viewports.** HTML preview works cleanly in the inline drawer (`<= 760px`), full-width desktop separate tabs (`1440×900`), and narrow LAN device viewports (`390×844`) with stable header controls and single-layer scrolling inside the preview viewport.

## Justification of Requirements

| Requirement | Closes / Supports | Rationale |
|---|---|---|
| FRQ.01 | PRB.01, Problem Boundary | Targets standalone HTML artifacts (`.html`, `.htm`) while keeping XML/XHTML inert as source code. |
| FRQ.02 | PRB.02 | Delivers `Preview / Raw` and `#L...` parity with Markdown so iterative visual and source review stay connected in one surface. |
| FRQ.03 | PRB.01, PRB.02, ASM.01 | Supports both offline single-file interactive UI mockups and external-CDN diagrams/reports with readable default canvas styling. |
| FRQ.04 | PRB.01, PRB.02 | Gives remote and local operators full-viewport inspection of wide mockups and diagrams without ad-hoc host HTTP servers. |
| FRQ.05 | Problem Boundary, NRQ.01 | Preserves safe attachment download behavior and prevents non-HTML or invalid/oversized files from being served as executable HTML. |
| FRQ.06 | PRB.01, PRB.02 | Keeps large, binary, deleted, or expired files predictable across Drawer and standalone tabs. |
| NRQ.01, NRQ.02 | Problem Boundary | Preserves Subfleet Web UI origin integrity, mutating-API isolation, Antigravity token protection, and referrer hygiene without blocking external prototype assets. |
| NRQ.03, NRQ.04 | PRB.01, ASM.02 | Preserves offline Subfleet operation, fast remote initial page loads, and usable layout across desktop and narrow LAN viewports. |

**Omitted or changed items from raw input:**
- Restrictive CDN allowlisting and `connect-src 'none'` from the initial roadmap sketch were intentionally relaxed to pure opaque-origin sandboxing (`sandbox allow-scripts; frame-ancestors 'self'`) so arbitrary external CDNs (such as Tailwind CDN, D3, or external images) work in operator prototypes without friction while still isolating the Subfleet Web UI origin and APIs.
- Server-side snapshot caching and a separate SPA wrapper route for chromeless tabs were intentionally omitted to keep the local developer tool simple.

## Critical Scenarios

All requirements (`FRQ.01`-`FRQ.06`, `NRQ.01`-`NRQ.04`) are verified by the end-to-end scenarios below; no requirement is left without a scenario.

- SCN.01: **Interactive self-contained HTML mockup in Drawer and `Preview / Raw` switching (`FRQ.01`, `FRQ.02`, `FRQ.03`, `NRQ.03`, `NRQ.04`).**
  - *Actor:* Operator viewing a session transcript in the Subfleet Web UI (local or LAN).
  - *Precondition:* The transcript references a self-contained interactive `mockup.html` containing inline CSS, inline JS (event listeners and inline `onclick` handlers), inline SVG, and `data:` media.
  - *Trigger:* Operator clicks the `mockup.html` link in the transcript, interacts with tabs/controls inside the rendered mockup, toggles `Preview` -> `Raw`, clicks `Copy`, and toggles `Raw` -> `Preview`.
  - *Expected behavior:* The File Viewer drawer opens in `Preview` mode without disturbing transcript scroll position. The mockup renders live with working inline JS controls and single-layer scrolling inside the preview viewport, making zero external network requests. Switching to `Raw` shows syntax-highlighted HTML source with line numbers; `Copy` copies the exact raw HTML source; switching back to `Preview` refreshes and displays the rendered page cleanly.

- SCN.02: **Line-referenced HTML link and `#L` jump parity (`FRQ.02`, `FRQ.06`).**
  - *Actor:* Operator reviewing markup changes referenced at specific lines.
  - *Precondition:* A transcript or opened Markdown document contains a link `mockup.html#L42-L46`.
  - *Trigger:* Operator clicks `mockup.html#L42-L46`, switches from `Raw` to `Preview`, and then clicks the `L42-46` chip in the header.
  - *Expected behavior:* The viewer opens directly in `Raw` mode with lines 42-46 scrolled into view and highlighted. Switching to `Preview` displays the rendered HTML page. Clicking `L42-46` switches back to `Raw` mode and jumps to lines 42-46. When opened from a Markdown document, `Back` returns cleanly to that Markdown document.

- SCN.03: **Full-viewport separate File Viewer tab and direct rendered tab (`FRQ.04`, `NRQ.01`, `NRQ.04`).**
  - *Actor:* Operator inspecting a wide desktop UI mockup or diagram from a remote browser.
  - *Precondition:* `mockup.html` is open in the File Viewer drawer and linked in the transcript.
  - *Trigger:* Operator clicks `Open in new tab` in the drawer (and separately `Ctrl`/`Cmd`-clicks the transcript link), toggles `Preview / Raw` in the dedicated tab, and clicks `Open rendered page in new tab` from the standalone File Viewer tab.
  - *Expected behavior:* The dedicated File Viewer tab opens at full viewport width with `Preview / Raw`, `Copy`, `Download`, and return link to the conversation. On narrow LAN viewports (`390×844`), header controls remain aligned and accessible without layout overflow. Clicking `Open rendered page in new tab` opens the sandboxed HTML directly at full viewport dimensions without File Viewer chrome, still running in an opaque `null` origin isolated from Subfleet.

- SCN.04: **External resource support vs Subfleet origin and path isolation (`FRQ.03`, `NRQ.01`, `NRQ.02`).**
  - *Actor:* Operator opening an HTML artifact in both local-only and LAN modes.
  - *Precondition:* (1) An HTML file references external CDN scripts/styles/images; (2) a hostile `.html` file attempts to access `window.parent.document`, `localStorage`, `document.cookie`, send a mutating `POST` request to a Subfleet endpoint, submit a `<form>`, open a popup via `window.open`, or navigate `window.top.location`; (3) an HTML file path points to a protected Antigravity authentication path or an unreferenced path.
  - *Trigger:* Operator opens each file in HTML `Preview` mode and inspects browser isolation and server responses.
  - *Expected behavior:* External resources referenced by the HTML file are not blocked by preview CSP and receive no `Referer` header. Every hostile action against Subfleet fails: origin is opaque (`null`), `window.parent` DOM and storage/cookies are inaccessible, mutating requests carrying `Origin: null` are rejected (`403`) by local and LAN admission guards, popups/forms/top-navigation are blocked, the parent Web UI CSP remains unchanged, and unreferenced or protected Antigravity paths are rejected uniformly without disclosing file existence.

- SCN.05: **Unstyled HTML readability, empty HTML, oversized HTML, binary `.html`, and safe attachment download (`FRQ.01`, `FRQ.03`, `FRQ.05`, `FRQ.06`).**
  - *Actor:* Operator opening edge-case HTML files and downloading HTML artifacts.
  - *Precondition:* Transcript references: (1) an unstyled `plain.htm` (`<h1>Hello</h1>`) while Subfleet is in dark theme, (2) a 0-byte `empty.html`, (3) an oversized `huge.html` (> 2 MiB), (4) a binary file renamed `corrupt.html`, and (5) a non-HTML file `main.go`.
  - *Trigger:* Operator opens each in the File Viewer, triggers `Download` on `plain.htm` and `huge.html`, requests non-preview file content for `plain.htm`, and attempts direct HTML preview for `main.go`, `huge.html`, and `corrupt.html`.
  - *Expected behavior:* `plain.htm` renders dark text clearly on a light preview canvas; `empty.html` opens cleanly with disabled `Copy`; `huge.html` displays the oversized card with immediate `Download`; `corrupt.html` displays the binary card with immediate `Download`. Downloading `plain.htm` or `huge.html` (and requesting non-preview file content) always serves `application/octet-stream` with `Content-Disposition: attachment` and `X-Content-Type-Options: nosniff`. Direct HTML preview requests for `main.go`, `corrupt.html`, and `huge.html` are rejected.

- SCN.06: **Expired grant recovery, live edits, and missing-file handling when switching `Raw -> Preview` (`FRQ.02`, `FRQ.06`, `NRQ.02`).**
  - *Actor:* Operator who opened `mockup.html#L10` in `Raw` mode in the drawer (and separately in a standalone tab).
  - *Precondition:* After initial inspection, (a) the file is edited on disk, or (b) the file grant expires, or (c) the file is deleted on disk.
  - *Trigger:* Operator switches from `Raw` to `Preview`.
  - *Expected behavior:* When edited on disk, `Raw`, `Copy`, `size`, and rendered `Preview` reflect the updated file. When the grant expired in the drawer and the file still exists, the drawer automatically refreshes the grant and renders the preview. When the file was deleted on disk or the standalone tab's grant expired, the viewer displays the standard structured File Viewer error card (`File not found on the host` or `Expired or invalid file link`).

## Open Questions

No open questions.

## Technical Supplement

No technical supplement needed; technical design choices are documented in [solution.md](solution.md).

## References

- [problem.md](problem.md) - Problem statement and boundaries for RM30.
- [mockup.html](mockup.html) - Conceptual UI mockup covering drawer, standalone tab, narrow LAN viewport, and fallback states.
- [docs/roadmap.md](../../../roadmap.md#rm30implemented-sandboxed-html-preview-in-the-file-viewer) - Roadmap entry RM30.
- [docs/specs/features/web-monitor-file-viewer/prd.md](../web-monitor-file-viewer/prd.md) - Base File Viewer requirements (`RM10`, including `NRQ.01` and `NRQ.02`).
- [docs/guidelines/ui-controls-and-navigation.md](../../../guidelines/ui-controls-and-navigation.md) - Header anatomy, quiet chrome controls, and accessibility rules.
