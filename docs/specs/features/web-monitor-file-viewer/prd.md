# Idea: Viewing and Downloading Transcript-Referenced Files in Web Monitor

## Definitions

All domain terms follow [docs/terms.md](../../../terms.md), [docs/specs/features/web-monitor/terms.md](../web-monitor/terms.md), and [terms.md](terms.md).

## Context and Problem

See [problem.md](problem.md) (`PRM.01`, `PRB.01` through `PRB.03`).

## Goal

Enable Subfleet operators reviewing session transcripts in the Web Monitor (in both local-only and local-network modes) to click transcript file references in agent answers, tool invocation arguments, and prompts to preview common file formats directly in the browser without losing transcript context (or in a separate browser tab when preferred) and to download referenced files of any format locally, while strictly limiting browser file access to transcript references and direct references in Markdown documents opened through the viewer.

## Affected Scenarios

- Reviewing an agent answer that links to edited source files (with line references such as `#L10-L20`) or generated Markdown reports stored inside or outside the session's working directory, opening them inline to verify changes without losing scroll position, or opening them side by side in a separate browser tab.
- Auditing tool invocations and delegated prompts by opening referenced files directly from tool path arguments and file references in prompts instead of manually copying paths into an external editor.
- Monitoring sessions from a secondary device on the local network (LAN mode) and inspecting linked Markdown reports, source code, or images directly in the browser, or downloading binary/office/archive artifacts to open locally.
- Following an active running session as new agent answers, tool calls, and prompts stream in with newly referenced files.
- Re-opening an older historical session or following a previously opened file link after its access grant has expired or after a file has been removed from disk.

## Scope and Non-Scope

**In scope:**
- Turning transcript file references into interactive links in:
  - Markdown links inside agent answers (`file://` URIs, relative paths resolved against the session's working directory, and absolute host paths, with or without line references);
  - file path arguments inside tool invocation entries;
  - explicit `file://` URIs and recognizable absolute or relative paths in prompts and agent answers, both bare and backticked, with or without line references. Recognizable paths include named files with common extensions, special filenames such as `Makefile` and `Dockerfile`, and absolute paths such as `/tmp/myscript:42` with an explicit line locator.
- Opening referenced files in an inline viewer panel over the Web Monitor (preserving active session, expanded entries, and scroll position) as well as opening them in a dedicated separate browser tab (via an action in the viewer and standard browser new-tab link interactions).
- Transcript-authorized file access with a bounded, sufficiently long lifetime, supporting referenced files both inside and outside the session's working directory while rejecting arbitrary unreferenced host paths.
- One-hop navigation from an opened Markdown document to linked files and embedded local images. Each newly opened document exposes its own direct references.
- In-browser preview for common formats (formatted Markdown with raw-source toggle, plain text and source code with offline syntax highlighting, line numbers, and line-reference navigation/highlighting, common web images, native PDF viewing in a separate browser tab, and size-guarded fallback for oversized text files) plus metadata-and-download fallback for unsupported or binary formats.
- Unrestricted-format local file download preserving the original filename, in both local-only and LAN modes.
- Live availability of clickable file references on newly arriving transcript entries and clear error feedback for missing, unreadable, non-regular, or expired file links.

**Out of scope:**
- Creating, editing, renaming, or deleting host files from the Web Monitor.
- General repository or host filesystem browsing (directory trees, arbitrary path input, or workspace-wide file search outside transcript references).
- Inferring file references inside fenced or indented code blocks, or from ambiguous prose such as extensionless directories, domains, version strings, format names (`.md`), globs or abbreviated paths with ellipses.
- Crawling or preloading linked documents, or granting references from files that have not been opened.
- Rendering `.html` files as active executable web pages inside the Web Monitor's browser origin (`.html` files are previewed safely as source code and downloadable).
- Clicking file references inside nested subagent delegation summary cards or workflow event cards.
- Opening or previewing files in the terminal monitor (`sfw`).
- User authentication, role-based access control, or exposing the Web Monitor to untrusted public networks.

## Requirements

### Functional Requirements

- [X] FRQ.01: **Clickable file references in agent answers.** Markdown file links, explicit `file://` URIs, and recognizable paths in prose or inline code open the referenced file rather than redirecting to the Web Monitor root. Resolve relative paths against the session working directory and preserve absolute paths and line locators (for example `#L10-L20`, `:42` or `:10-20`). Keep inline code monospace, existing link labels intact, and fenced or indented code blocks inert. External links (`http://`, `https://`, `mailto:`) and in-document anchors keep their behavior. Copy still returns the original Markdown.
- [X] FRQ.01.1: **Local images in agent answers.** Show embedded images inline in both main chats and subagent sessions. Resolve relative paths from the chat or session working directory and preserve absolute paths. Fit large images to the message width without distortion. Clicking an image opens the file viewer unless the author supplied an enclosing link. Show a readable fallback with the original label when the image is unavailable.
- [X] FRQ.02: **Clickable file references in tool invocation arguments and prompts.** In expanded tool invocation entries, argument values representing host file paths (absolute paths, `file://` URIs, or paths relative to the session's working directory) provide an interactive link to open the referenced file while keeping non-path arguments (such as shell commands, search queries, or external URLs) plain and preserving readable, copyable argument text. In expanded prompts, explicit `file://` URIs and the same recognizable bare and backticked paths as in answers are clickable, with line references preserved. Match complete tokens only, leave fenced and indented code blocks untouched, and preserve punctuation, backticks, plain-text layout, native selection and copying.
- [ ] FRQ.03: **Session-scoped file access with bounded lifetime.** The Web Monitor serves file content and metadata strictly for regular host files referenced in a known session transcript or directly in a Markdown preview opened from that session (including files located outside the session's working directory, such as scratch notes or generated artifacts). Any attempt to request an unreferenced or arbitrary host path is rejected without disclosing whether that path exists on disk. Directories and other non-regular filesystem entries are rejected. Granted file links remain valid for a sufficiently long bounded lifetime and expire automatically afterwards; opening or refreshing the corresponding session transcript re-establishes valid access for that session's file references, while opening an expired or unknown link displays a clear expiration notice directing the operator back to the session transcript. Access rules apply uniformly in both local-only and LAN modes.
- [ ] FRQ.03.1: **Follow references in opened Markdown.** Resolve relative links, recognizable bare and backticked paths and local images against the opened document's actual directory, including through symlinks. Keep line ranges and existing link labels intact. Show Markdown and HTML images inline. A normal click opens the target in the same viewer; Drawer Back or browser Back returns to the previous file without disturbing the transcript. Native new-tab interactions remain available. Nested errors leave Back usable.
- [X] FRQ.04: **Inline viewer panel and dedicated separate-tab viewing.** Activating a transcript file reference with a standard click opens the file in an inline viewer panel over the Web Monitor without leaving the current session or losing expanded transcript entries and scroll position. The operator can also open any referenced file in a separate browser tab both through an explicit control in the inline viewer and through standard browser new-tab link interactions (such as `Ctrl+click`, `Cmd+click`, middle-click, or link context menu) directly on the transcript reference. Both viewing surfaces display file identity metadata (at minimum: filename, host path, and file size) and a download action.
- [X] FRQ.05: **In-browser preview for common formats, line navigation, and fallbacks.** The viewer renders common formats directly in the browser:
  - **Markdown** (`.md`, `.markdown`): safely rendered formatted view with a toggle to switch to raw source text (with line numbers and copy support);
  - **Plain text and source code** (common code, configuration, markup, log, and data text files, plus auto-detected valid UTF-8 text files, with markup such as `.html` shown as source text): monospace view with offline syntax highlighting for common languages, line numbers, copy support, and automatic scrolling plus visual highlighting of the referenced line or line range when a line reference is present;
  - **Images** (common web raster formats such as PNG, JPEG, GIF, WebP, AVIF, and safely isolated SVG image display): rendered visually inline;
  - **PDF** (`.pdf`): supports opening the PDF in a separate browser tab for native browser PDF viewing without weakening the main monitoring page's content-security protections, alongside download; inside the inline viewer panel, displays file metadata with direct actions to open in a new tab or download;
  - **Oversized text previews**: text and Markdown previews enforce a sensible maximum preview size so very large files do not freeze the browser, informing the operator of the file size and preview limit and offering immediate download;
  - **Unsupported or binary formats**: files that are not supported for in-browser preview display a clear metadata summary (filename, path, size, and detected file type when available) with a direct download action instead of raw binary output.
- [X] FRQ.06: **Unrestricted-format local file download.** Any transcript-authorized referenced file, regardless of format or size (both previewable and non-previewable formats), can be downloaded locally to the operator's browsing device in both local-only and LAN modes, preserving the file's original name and instructing the browser to save the file rather than execute or inline-render it.
- [X] FRQ.07: **Live transcript link availability and clear error states.** Show transcript entries immediately. In answers, tool arguments, prompts and opened Markdown, enable local links only after confirming that the target is a regular file, including through allowed symlinks. Missing paths, broken symlinks and directories stay as non-clickable text. Apply this automatically to live entries without a page reload. When a referenced file cannot be opened or downloaded, the viewer displays a clear, specific status message distinguishing at minimum: file missing or deleted on the host, permission denied / unreadable on the host, non-regular file (such as a directory), expired or invalid link grant, and daemon unreachable.

### Non-Functional Requirements

- [X] NRQ.01: **Active-content and script isolation.** Previewing or downloading any referenced file (including `.md`, `.html`, `.svg`, `.pdf`, or arbitrary binary artifacts) must never execute scripts in the Web Monitor's browser origin or weaken its content security protections. Markdown preview must apply the same strict sanitization as transcript answers, HTML files must never run as active same-origin pages, and downloads must disable browser MIME sniffing and inline execution.
- [X] NRQ.02: **Protection of Antigravity authentication token files.** File access through the Web Monitor must never read, preview, or serve Antigravity's authentication token or its file, even if that path appears in a session transcript.
- [ ] NRQ.03: **Bounded resource usage and streaming downloads.** Each opened Markdown preview grants at most 500 distinct direct references. Tracking of granted file references must remain bounded over long-running daemon uptime (through expiration and capacity limits), and downloading large files must stream without buffering unbounded file contents in memory or degrading live session monitoring.
- [X] NRQ.04: **Zero external runtime dependencies.** All viewer UI, Markdown rendering, and bundled syntax highlighting must operate completely offline and on an isolated local network without loading scripts, styles, fonts, or assets from external hosts (consistent with [web-monitor/prd.md](../web-monitor/prd.md) `NRQ.03`).
- [X] NRQ.05: **Responsive viewer experience across viewports.** Both the inline viewer panel and the dedicated file tab must remain readable and usable across desktop monitors and narrow LAN device viewports (laptops, tablets, mobile screens), handling long host paths, wide code lines, and large images without broken layouts.
- [X] NRQ.06: **Compatibility with existing monitoring, LAN isolation, and tooling.** Existing Web Monitor capabilities, strict LAN isolation of MCP endpoints and orchestrator client hooks ([web-monitor/prd.md](../web-monitor/prd.md) `NRQ.01`), omission of `orchestrator_token` in displayed tool arguments (`NRQ.02`), and `sfw` / MCP / hook workflows must continue operating unchanged.

## Justification of Requirements

| Requirement | Closes / Supports | Rationale |
|---|---|---|
| FRQ.01 | PRB.01 | Restores broken and stripped file links in agent Markdown answers while preserving external link behavior and clean raw-Markdown copying. |
| FRQ.02 | PRB.02 | Eliminates manual path copying for tool file arguments and file references in prompts without breaking readability or turning non-path arguments into false links. |
| FRQ.03 | PRB.01, PRB.02, PRB.03, ASM.02, ASM.03 | Enables access to referenced files both inside and outside the session working directory across local and LAN modes while preventing arbitrary host filesystem exposure and unbounded grant accumulation. |
| FRQ.03.1 | PRB.01, PRB.03 | Lets operators follow a report to the cited files and see its illustrations without leaving the viewer. |
| FRQ.04 | PRB.01, PRB.02 | Keeps transcript context intact during quick checks via an inline panel while allowing side-by-side inspection in a separate browser tab. |
| FRQ.05 | PRB.01, PRB.03 | Lets operators read Markdown, syntax-highlighted code (at referenced lines), images, and PDFs (in a separate tab) directly in the browser while safely handling oversized and binary files. |
| FRQ.06 | PRB.03 | Lets operators retrieve any referenced file format locally, closing the gap for secondary LAN devices and non-browser formats (such as `.docx` or archives). |
| FRQ.07 | PRB.01, PRB.02, PRB.03, ASM.01 | Ensures live sessions expose verified links automatically and handles deleted, unreadable, or expired files predictably. |
| NRQ.01, NRQ.02 | Problem Boundary, ASM.02 | Prevents opened or downloaded artifacts from compromising the Web Monitor browser origin and enforces the project's Antigravity token protection rule. |
| NRQ.03 | PRB.03 | Prevents long-lived daemons or large artifact downloads from exhausting memory or disrupting live monitoring. |
| NRQ.04, NRQ.05 | PRB.03 | Guarantees reliable operation on secondary LAN devices and offline environments across screen sizes. |
| NRQ.06 | Problem Boundary | Ensures zero regression in existing Web Monitor behavior, LAN isolation, and `sfw`/MCP tooling. |

**Omitted or changed items from raw input:**
- Recognizable paths in prose and backticks are included even without a Markdown link. Restricting detection to complete file references avoids turning ordinary text such as `github.com/org/repo/README.md`, `/home/user/repo`, `v1.8.5` and `docs/.../prd.md` into local file links.
- Inspecting only the opened document avoids recursive filesystem traversal. Refreshing a transcript renews its direct links; reopening a document renews its own links.
- File links inside nested subagent delegation cards or workflow event cards are omitted from initial scope (focusing on agent answers, tool arguments, and prompts).
- Executing or rendering `.html` files as active pages is omitted; `.html` files are previewed as source code and remain downloadable for local viewing.

## Critical Scenarios

All approved requirements (`FRQ.01`-`FRQ.07`, `NRQ.01`-`NRQ.06`) are verified by the end-to-end scenarios below; no requirement is left without a scenario.

- SCN.01: **Agent answer Markdown, bare and backticked file references, line navigation, inline panel context preservation, separate-tab viewing, and clean raw copy (`FRQ.01`, `FRQ.04`, `FRQ.05`).**
  - *Actor:* Operator in a browser reviewing a session whose working directory is `/home/dev/project`.
  - *Precondition:* The session transcript contains an expanded agent answer with: (1) a relative Markdown link `[service.go](internal/service.go#L18-L24)` targeting a Go source file inside the session working directory, (2) a `file://` Markdown link `[analysis](file:///home/dev/scratch/analysis.md)` targeting a Markdown file outside the session working directory, (3) an absolute-path Markdown link `[config](/home/dev/project/config.yaml#L5)`, (4) an external link `https://example.com/docs`, (5) an in-document anchor `#summary`, (6) bare `docs/report.md` and backticked `` `web/src/styles.css:10-20` ``, and (7) the same paths in a fenced example.
  - *Trigger:* Operator scrolls midway down a long transcript with several expanded entries, clicks `[service.go](internal/service.go#L18-L24)`, activates "Open in new tab" inside the inline viewer, closes the inline viewer, `Ctrl/Cmd+clicks` `[analysis](file:///home/dev/scratch/analysis.md)`, toggles `Preview / Raw` on `analysis.md`, opens each prose and inline-code path, clicks the `https://` link, and clicks the answer's Copy button.
  - *Expected behavior:* Clicking `service.go#L18-L24` opens the inline viewer panel over the Web Monitor showing the compact file header (filename, full host path, file size, clickable `L18-24` jump indicator, Copy, Download, Open in new tab, Close), syntax-highlighted Go code with line numbers, and lines 18-24 scrolled into view and highlighted, while keeping the session URL, expanded entries, and transcript scroll position intact. Closing the panel leaves the transcript at the exact prior scroll position. Both "Open in new tab" and `Ctrl/Cmd+click` open the dedicated separate file tab with header metadata, Download, and content (`analysis.md` opens in formatted Markdown preview and switches cleanly to line-numbered copyable Raw source). The bare report opens in Preview and the inline code link opens the stylesheet at lines 10–20. The example stays inert and the Markdown link label is not a second link. The `https://` link opens externally as before, `#summary` behaves as an in-page anchor, and the answer's Copy button copies the original unrewritten Markdown text rather than viewer URLs.

- SCN.01.1: **Follow a report from the Drawer and a separate tab (`FRQ.03.1`, `NRQ.02`, `NRQ.03`).**
  - *Precondition:* A session links to `docs/report.md` containing `[next](next.md)`, a backticked `../main.go:12`, a local PNG and a protected reference.
  - *Trigger:* Open the report, follow the next document, go Back and select the source reference. Repeat in a standalone tab.
  - *Expected behavior:* The report displays the PNG and no protected link. The next document opens beside the report, Back restores the report, and the source opens at line 12. The Drawer retains transcript state; the standalone tab uses browser history.

- SCN.02: **Tool invocation file path arguments, prompt file references, non-path selectivity, and `orchestrator_token` omission (`FRQ.02`, `FRQ.04`, `NRQ.06`).**
  - *Actor:* Operator auditing a session transcript in the Web Monitor.
  - *Precondition:* The session transcript contains: (1) a prompt entry with plain text, an explicit `file:///home/dev/specs/input.md#L10` URI, a bare path `internal/foo.go`, a backticked path `` `/tmp/report.md:42` ``, and an extensionless directory `/home/user/repo`; (2) a tool invocation entry whose arguments include file path values (such as an absolute `Path` and a relative `file_path`), non-path arguments (`CommandLine: "git diff internal/service.go"`, `Query: "foo/bar"`, `URL: "https://example.com"`), and a recorded `orchestrator_token` field.
  - *Trigger:* Operator expands both entries, clicks each file reference in the prompt, clicks each file path argument in the tool entry, and selects/copies text from both entries.
  - *Expected behavior:* In the prompt, `file:///home/dev/specs/input.md#L10` opens `input.md` (with line 10 target preserved), `internal/foo.go` opens relative to the session working directory, and the backticked path opens the absolute report at line 42. The directory stays plain text and native selection/copying includes the original backticks. In the tool entry, `orchestrator_token` remains omitted, the file path arguments open their referenced files in the inline viewer, and non-path arguments (`CommandLine`, `Query`, `URL`) remain plain text without false file links.

- SCN.03: **Images, PDF separate-tab viewing, binary and oversized fallbacks, and unrestricted-format streaming download in local and LAN modes (`FRQ.05`, `FRQ.06`, `NRQ.03`).**
  - *Actor:* Operator using a browser on the host machine (local-only mode) and on a secondary laptop on the local network (LAN mode).
  - *Precondition:* A session transcript references five host files: a PNG image (`diagram.png`), an SVG image (`chart.svg`), a PDF document (`spec.pdf`), a binary Word document (`report.docx`), and a large plain-text log exceeding the inline preview size cap (for example, 50 MB `run.log`).
  - *Trigger:* From both local and LAN browsers, operator clicks each file link, activates "Open PDF in new tab" for `spec.pdf`, and downloads `report.docx`, `run.log`, and `diagram.png`.
  - *Expected behavior:* `diagram.png` and `chart.svg` render visually inline scaled to fit the viewer. `spec.pdf` displays a metadata card in the inline panel with actions to open the PDF in a separate browser tab (rendering natively in the browser without weakening main-page protections) or download it. `report.docx` shows a clear metadata card (filename, host path, size, detected type) and Download action instead of raw binary text. `run.log` reports its file size and inline preview limit with a direct Download action instead of freezing the browser. Downloading each file streams the complete file to the browsing device (including over LAN) preserving its original filename as a saved attachment, without unbounded memory buffering or stalling concurrent live session updates.

- SCN.04: **Transcript-authorized access enforcement, unreferenced path rejection, directory rejection, and Antigravity token protection (`FRQ.03`, `NRQ.02`).**
  - *Actor:* Client or browser in local-only or LAN mode.
  - *Precondition:* A session transcript references `/home/dev/project/README.md` (regular file), a directory `/home/dev/project/internal`, and a test transcript entry containing the path to Antigravity's authentication token file; meanwhile `/etc/hosts` and `/home/dev/.ssh/config` exist on the host but are not referenced in any transcript.
  - *Trigger:* Client attempts to: (1) open and download `/home/dev/project/README.md` via its transcript link; (2) craft or tamper with file-viewer or download requests targeting `/etc/hosts`, `/home/dev/.ssh/config`, and a nonexistent path `/nonexistent/file`; (3) inspect the reference to `/home/dev/project/internal` and open a previously linked file replaced by a directory; (4) open or download the Antigravity authentication token path.
  - *Expected behavior:* (1) `README.md` opens and downloads normally. (2) Every request for an unreferenced or tampered target is rejected uniformly with the same invalid/unavailable error, without disclosing whether the path exists on disk. (3) The directory reference is not clickable. The previously linked file now shows a non-regular-file error. (4) Antigravity's authentication token file is never read, previewed, or served under any circumstance.

- SCN.05: **Bounded grant lifetime, expiration recovery via session reopen, and daemon restart handling (`FRQ.03`, `FRQ.07`, `NRQ.03`).**
  - *Actor:* Operator in a browser.
  - *Precondition:* Operator opens a transcript-referenced file in a separate browser tab; subsequently, either the link grant expires (or is evicted under capacity bounds after extended daemon uptime) or the daemon restarts.
  - *Trigger:* (1) Operator refreshes the stale separate file tab; (2) operator returns to the Web Monitor, opens or refreshes the session transcript, and clicks the same file link again.
  - *Expected behavior:* (1) Refreshing the stale tab displays a clear expired-link message instructing the operator to return to the session transcript and re-open the link. (2) Opening or refreshing the session transcript automatically re-establishes valid access for that session's file references, and clicking the link opens the file again.

- SCN.06: **Live streaming transcript references and host filesystem error states (`FRQ.07`).**
  - *Actor:* Operator watching an actively running session transcript.
  - *Precondition:* While the session runs, newly arriving entries reference: (1) a valid newly created Markdown report, (2) a file deleted after its link becomes active but before the operator clicks it, and (3) a file on disk lacking read permissions; afterwards, the daemon is stopped temporarily.
  - *Trigger:* Without refreshing the Web Monitor page, operator clicks the newly streamed links for the valid, deleted, and unreadable files, and then clicks a link while the daemon is stopped.
  - *Expected behavior:* Newly arrived regular file references become interactive after verification without page refresh. The valid file opens normally. Each failure displays a distinct, specific error state: missing/deleted file, permission denied / unreadable file, and daemon unreachable, without crashing or clearing the viewed session transcript.

- SCN.07: **Active-content and XSS isolation across HTML, Markdown, SVG, and downloads (`NRQ.01`).**
  - *Actor:* Operator opening untrusted agent-generated files in the Web Monitor.
  - *Precondition:* A session transcript references three files containing script payloads: `payload.html` (inline `<script>` tag), `payload.md` (embedded `<script>`, inline `onerror` handler, and `javascript:` URI), and `payload.svg` (`<script>` and `onload` attributes).
  - *Trigger:* Operator opens each file in both the inline viewer and a separate browser tab, and downloads `payload.html` and `payload.svg`.
  - *Expected behavior:* `payload.html` displays strictly as source text (never executed as an active HTML document in the Web Monitor origin); `payload.md` strips all scripts, event handlers, and unsafe link schemes in Preview mode identically to agent answers; `payload.svg` renders in an isolated image context with zero script execution; downloads save as attachments without MIME sniffing or inline execution. No script from any referenced file executes in the Web Monitor origin.

- SCN.08: **Zero external network dependencies, responsive viewer layout, and compatibility with existing LAN isolation and tooling (`NRQ.04`, `NRQ.05`, `NRQ.06`).**
  - *Actor:* Operator on a desktop browser (1440x900) and a narrow LAN viewport (390x844) with all external internet access blocked, while `sfw`, MCP orchestration, and client hooks remain in use on the host.
  - *Trigger:* Open syntax-highlighted code with a very long host path and wide lines, toggle Markdown `Preview / Raw`, view a large image, open a dedicated file tab, and download a file; concurrently verify LAN access attempts to MCP/hook endpoints and local `sfw`/MCP/hook operation.
  - *Expected behavior:* Zero requests go to external internet hosts (including for syntax highlighting and all viewer assets). On both desktop and narrow viewports, the compact viewer header, action controls, truncated long path (with full path accessible), horizontally scrollable code lines, and scaled images remain readable and operable without broken page-level overflow. LAN requests to MCP and orchestrator client hook endpoints remain strictly rejected/unreachable, and `sfw`, MCP, and hook workflows operate unchanged.

## Open Questions

No open questions.

## Technical Supplement

No technical supplement items recorded at the requirements stage.

## References

- [problem.md](problem.md)
- [terms.md](terms.md)
- [mockup.html](mockup.html) - Conceptual, technology-agnostic UI mockup illustrating transcript file links (agent answers, tool arguments, prompts), inline viewer overlay, dedicated browser tab, narrow LAN viewport, supported previews, fallbacks, and error states (illustrative reference only, not a literal visual or markup specification).
- [docs/terms.md](../../../terms.md)
- [docs/specs/features/web-monitor/problem.md](../web-monitor/problem.md)
- [docs/specs/features/web-monitor/terms.md](../web-monitor/terms.md)
- [docs/specs/features/web-monitor/prd.md](../web-monitor/prd.md)
