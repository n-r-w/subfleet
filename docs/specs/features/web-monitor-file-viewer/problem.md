# Problem Statement

## Key definitions and abbreviations

For project-wide definitions (`subfleet`, `daemon`, `operator`, `orchestrator`, `external orchestrator`, `subagent`, `session`, `turn`, `watch`), see [docs/terms.md](../../../terms.md). For Web Monitor terms (`terminal monitor (sfw)`, `project`, `transcript`, `local-only mode`, `local-network (LAN) mode`), see [docs/specs/features/web-monitor/terms.md](../web-monitor/terms.md). For feature-specific terms (`Web Monitor`, `transcript file reference`, `line reference`, `referenced file`, `in-browser preview`, `file download`), see [terms.md](terms.md).

## Context

Operators use the Web Monitor to supervise active and completed subagent sessions across projects from a browser, either on the host machine running the Subfleet daemon (local-only mode) or from another device on the same local network without authentication (LAN mode). During normal coding, investigation, and documentation tasks, session transcripts frequently reference files on the host machine: agent answers link to edited source files, specifications, and generated reports (both inside the session's working directory and in external directories such as scratch or artifact folders); tool invocations list the file paths read or modified; and prompts include `file://` references to input documents. While the Web Monitor makes transcripts easy to read in a browser, those file references remain dead ends.

## Observed Problem

- PRM.01: Operators reviewing session transcripts in the Web Monitor cannot open, inspect, or download referenced files directly from the browser, forcing manual context switching to external host tools on the local machine and completely preventing access to referenced files when monitoring from another device on the local network.
  - PRB.01: File links in agent answers are either unclickable or navigate away from the session. Scenario: A subagent finishes an investigation, code change, or document draft and replies with Markdown links pointing to source files, reports, or artifacts (using `file://` URIs, relative paths within the session's working directory, or absolute host paths, often with line references such as `#L10-L20`), and the operator clicks a link in the transcript to check the referenced content. Step where it breaks: Links using `file://` URIs or relative paths are rendered without clickable targets (and browsers block direct `file://` navigation from HTTP pages), while links using absolute paths remain clickable but navigate to an unrecognized Web Monitor URL that redirects the browser back to the landing view, discarding the open session and scroll position. Examples: Clicking a link to a newly written report in a scratch or artifact directory does nothing; clicking an absolute-path link to a modified source file resets the browser tab to the Web Monitor root view instead of showing the file.
  - PRB.02: File paths in tool invocations and prompts are inert plain text that cannot be opened during review. Scenario: While auditing what a subagent read, edited, or was instructed to examine, the operator expands a tool invocation entry (showing file path arguments) or a prompt entry containing an explicit `file://` reference to an input file, and wants to inspect that file directly from the transcript. Step where it breaks: Tool invocation arguments and prompt entries render solely as non-interactive plain text with no way to open or save the referenced file, forcing the operator to manually copy the path, leave the browser for an editor, file manager, or terminal on the host machine, and locate the file separately. Examples: Auditing a sequence of file-reading and file-editing tool calls requires copying each path out of the Arguments section one by one into a local editor; checking an input specification linked via `file://` in a delegated subagent prompt requires finding and opening that file outside the Web Monitor.
  - PRB.03: Referenced files cannot be viewed or retrieved from another device on the local network, nor downloaded when their format is not browser-viewable text. Scenario: An operator monitors sessions in LAN mode from a laptop, tablet, or secondary workstation, or reviews a session whose transcript references an image, PDF, office document, or archive stored on the host machine, and wants to view common formats in the browser or download any referenced file locally. Step where it breaks: The Web Monitor provides no way to read, preview, or download referenced host files. On a secondary LAN device, copying a host path is unusable because that path does not exist on the viewing device; for non-text artifacts, even on the host machine the operator cannot preview or download the file from the browser. Examples: An operator checking a subagent's report from a laptop on the local network sees a link to a Markdown analysis or screenshot stored on the workstation and has no way to read or retrieve it without logging into the workstation separately; an operator reviewing a session that produced a `.docx` report or archive cannot download it from the Web Monitor to open locally.

## Affected Audience

- Individual developers acting as Subfleet operators while reviewing active or completed subagent transcripts in the Web Monitor, both on the host machine and from secondary devices on a trusted local network.

## Evidence

- Verified against current Web Monitor behavior and feature documentation ([docs/specs/features/web-monitor/problem.md](../web-monitor/problem.md), [docs/specs/features/web-monitor/prd.md](../web-monitor/prd.md)):
  - The Web Monitor currently exposes only project listings, session listings, session details and transcripts, live session stream updates, and daemon configuration reload; it has no capability to inspect or download referenced files.
  - In rendered agent answers, `file://` URIs and relative file links appear as non-clickable text, while absolute-path links trigger a redirect to the Web Monitor root view instead of opening the file.
  - Tool invocation arguments and prompt entries render exclusively as plain text without clickable file references.
  - In LAN mode, secondary devices can read transcripts containing host file paths over HTTP but have no local access to the host filesystem to open those paths.

## Impact

- **MEDIUM** for local-workstation supervision: Operators lose time copying file paths out of transcripts, switching between the browser and an editor or terminal, locating files outside the current workspace, and recovering lost session position after clicking broken absolute-path links.
- **HIGH** for local-network (LAN) supervision and artifact-heavy sessions: Operators on a secondary device on the local network cannot inspect or retrieve files referenced in transcripts at all without separately connecting to the host machine, leaving linked reports, edited source files, and visual or binary artifacts inaccessible during review.

## Current State

- The Web Monitor displays fleet-wide projects, session lists, and live or historical transcripts in both local-only and unauthenticated local-network (LAN) modes.
- Agent answers render formatted Markdown, while tool invocation arguments and prompts render as plain text.
- Clicking or attempting to open transcript file references (`file://` URIs, relative paths, absolute paths, or tool path arguments) fails to show or download the referenced file: most references are non-clickable, and clickable absolute-path links redirect away from the active session to the root view.

## Desired State

An operator reading a session transcript in the Web Monitor, whether on the host machine or from another device on the local network, can follow transcript file references in agent answers, tool invocation arguments, and explicit `file://` references in prompts to inspect common file formats directly in the browser (without losing their place in the transcript, or in a separate browser tab when preferred) or download referenced files of any format locally, without opening arbitrary unreferenced host files to browser access.

## Problem Boundary

Covered:
- Inspecting and downloading host files referenced inside Web Monitor session transcripts, covering Markdown links in agent answers, file path arguments in tool invocations, and explicit `file://` references in prompts, including files located outside the session's working directory.
- In-browser preview of common browser-viewable file formats (including navigating to referenced lines where present) and local download of referenced files of any format, in both local-only and local-network (LAN) modes.
- Preserving transcript reading context during inspection as well as supporting inspection in a separate browser tab.
- Restricting browser file access strictly to files referenced in transcripts rather than exposing arbitrary host filesystem paths.

Not covered:
- Creating, editing, renaming, or deleting host files from the Web Monitor.
- General-purpose repository or host filesystem browsing (directory trees, arbitrary path entry, or workspace-wide file search outside transcript references).
- Opening or previewing referenced files inside the terminal monitor (`sfw`).
- User authentication, role-based access control, or exposing the Web Monitor to untrusted public networks.

## Assumptions

- ASM.01: Referenced files reside on the host machine running the Subfleet daemon and are readable under the daemon process's OS permissions when opened; files moved or deleted after being referenced in a transcript are no longer available to read.
- ASM.02: Consistent with the Web Monitor trust model ([docs/specs/features/web-monitor/problem.md](../web-monitor/problem.md), `ASM.01`), when local-network (LAN) mode is enabled, the local network is trusted for unauthenticated access to session transcripts and to files explicitly referenced in those transcripts, while unreferenced host files must remain inaccessible.
- ASM.03: Agents and external orchestrators routinely link both to files inside a session's working directory and to files outside it (such as scratch directories, temporary reports, and session artifacts), so the problem spans files beyond a single project root.

## Open Questions

No open questions.
