# Problem Statement

## Key definitions and abbreviations

For project-wide definitions (`subfleet`, `daemon`, `operator`, `orchestrator`, `subagent`, `session`), see [docs/terms.md](../../../terms.md). For Web UI and file-viewing terms (`local-only mode`, `local-network (LAN) mode`, `transcript file reference`, `in-browser preview`, `file download`), see [docs/specs/features/web-monitor/terms.md](../web-monitor/terms.md) and [docs/specs/features/web-monitor-file-viewer/terms.md](../web-monitor-file-viewer/terms.md).

- **HTML artifact**: A standalone `.html` file generated or referenced during a session (for example, an interactive UI mockup, an architecture or data-flow diagram page, or a visual report).
- **Rendered HTML preview**: Viewing an HTML artifact as a live, interactive rendered web page in the browser rather than as raw HTML source code, while keeping its scripts strictly isolated from the Subfleet Web UI origin and APIs.

## Context

Operators use the Subfleet Web Workbench and Web Monitor from both the host workstation and remote devices (over a local network, SSH tunnel, or reverse proxy) to review session transcripts and artifacts. During design, analysis, and verification work, sessions routinely produce interactive HTML artifacts such as conceptual UI mockups (for example, `docs/specs/features/*/mockup.html` and scratch mockups) as well as interactive diagrams and reports.

The File Viewer already resolves transcript links to these files and renders Markdown, raster images, SVG, and PDFs directly in the browser, but displays `.html` files solely as syntax-highlighted source text.

## Observed Problem

- PRM.01: Operators reviewing HTML artifacts referenced in Subfleet sessions cannot view them as rendered web pages in the File Viewer, breaking interactive review of UI mockups and HTML visuals, especially when working remotely from another computer or device.
  - PRB.01: Remote operators cannot open interactive UI mockups or visual HTML reports directly in the browser. Scenario: An assistant generates an interactive HTML UI mockup or visual report on the Subfleet host and links it in chat; the operator works through the Subfleet Web UI from a different computer and clicks the file link to inspect layout, themes, and interactive states. Step where it breaks: The File Viewer opens the `.html` file strictly as source text and provides no rendered preview mode, while browsers on the remote device have no access to the host's local filesystem paths. To see the page rendered, the operator must either download every updated version of the file manually and open it locally, ask the assistant for static screenshots (losing interactivity and state exploration), or resort to ad-hoc temporary HTTP servers on extra ports that risk leaking processes and failing across firewalls or tunnels. Examples: Reviewing an interactive multi-state workbench UI mockup stored in a scratch folder or `docs/specs/features/*/mockup.html` from a remote browser shows raw HTML/CSS/JS lines instead of the interface.
  - PRB.02: Iterative mockup and diagram reviews lose continuity because source inspection and visual inspection are disconnected. Scenario: During a multi-turn design discussion, the operator alternates between inspecting a rendered HTML mockup or diagram (both inline in the File Viewer drawer and at full viewport width in a separate browser tab) and checking its markup or jumping to a specific line reference. Step where it breaks: Because `.html` files have no `Preview / Raw` view parity with Markdown files, operators must leave Subfleet to render each revision externally and re-download the file after every edit, interrupting review flow and making side-by-side comparison of revisions slow.

## Affected Audience

- Subfleet operators reviewing HTML UI mockups, interactive prototypes, diagrams, and reports through the Web UI, especially when connecting remotely from another machine, tablet, or mobile browser.

## Evidence

- In [docs/specs/features/web-monitor-file-viewer/prd.md](../web-monitor-file-viewer/prd.md) (`NRQ.01` and scope exclusions), active HTML rendering was explicitly deferred during initial File Viewer delivery: `.html` files are shown as syntax-highlighted source text and streamed only as downloads (`attachment`) to prevent script execution in the Web Monitor's browser origin.
- Across existing feature specifications in this repository (`docs/specs/features/*/mockup.html`), interactive conceptual UI mockups are already authored as self-contained single-file `.html` documents with inline styles and scripts, yet clicking any of them in the Subfleet File Viewer displays raw markup rather than the mockup.

## Impact

- **HIGH (Remote UI and visual review workflow):** Remote operators cannot inspect interactive HTML mockups or visual reports in-place in Subfleet, forcing repetitive manual download-and-open cycles or brittle ad-hoc HTTP servers on additional host ports.
- **MEDIUM (Local review ergonomics):** Even on the host machine, operators reviewing linked HTML mockups must download or locate the file outside Subfleet after every revision instead of viewing it directly in the File Viewer drawer or a dedicated browser tab.

## Current State

- Clicking a referenced `.html` file in a transcript opens the File Viewer in source-code view with syntax highlighting, copy, download, and separate-tab source view.
- Downloading an `.html` file serves it as a non-inline attachment without MIME sniffing.
- No in-browser rendered HTML preview exists in either the File Viewer drawer or a separate File Viewer tab.

## Desired State

Operators opening a referenced `.html` file in the Subfleet File Viewer (locally or remotely, in the drawer or in a separate browser tab) can view it as a live rendered page, switch between rendered preview and raw source code, and inspect both self-contained HTML mockups and HTML diagrams/reports using external CDN libraries or assets, without granting the rendered HTML access to the Subfleet Web UI origin, host files, or Subfleet APIs.

## Problem Boundary

Covered:
- Rendering authorized `.html` / `.htm` files opened through the Subfleet File Viewer (in the drawer, in a dedicated File Viewer tab, and in a direct rendered preview tab) while keeping raw source view and safe attachment downloads available.
- Supporting both self-contained single-file HTML pages (inline CSS, JS, and `data:` media) and HTML pages that load external visualization libraries, fonts, or media, while isolating rendered HTML strictly from the Subfleet Web UI origin, cookies/storage/DOM, and mutating Subfleet APIs via an opaque-origin sandbox.

Not covered:
- Inline HTML visual directives embedded directly inside the chat message stream (separate future concern).
- Serving multi-file web applications or resolving arbitrary relative filesystem directories from inside an HTML preview.
- Allowing rendered HTML to access the Subfleet Web UI origin, read unreferenced host files, or mutate Subfleet state.
- Restricting external CDN hosts or arbitrary outbound browser requests made by the rendered HTML artifact itself (Subfleet is a single-owner local developer tool; opaque-origin sandboxing protects Subfleet while keeping external prototypes and diagrams unrestricted).
- Running auxiliary external HTTP daemons outside Subfleet.

## Assumptions

- ASM.01: Interactive HTML artifacts intended for File Viewer preview (such as UI mockups and standalone visual reports) are authored as single `.html` / `.htm` files with inline styles/scripts (and optionally external CDN libraries or assets), rather than multi-file bundles expecting a directory server.
- ASM.02: Keeping the Subfleet File Viewer chrome, Markdown renderer, and syntax highlighter free of external runtime dependencies remains preserved; external network requests occur only when an opened user HTML file itself references external resources and network access is available.

## Open Questions

No open questions.
