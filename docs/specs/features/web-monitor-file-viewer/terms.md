# Feature Terminology: Viewing and Downloading Transcript-Referenced Files in Web Monitor

For project-wide definitions (`subfleet`, `daemon`, `operator`, `orchestrator`, `external orchestrator`, `subagent`, `session`, `turn`, `watch`), see [docs/terms.md](../../../terms.md). For Web Monitor terms (`terminal monitor (sfw)`, `project`, `transcript`, `local-only mode`, `local-network (LAN) mode`), see [docs/specs/features/web-monitor/terms.md](../web-monitor/terms.md).

## Feature Terms

- **Web Monitor**: The browser-based session monitoring interface served by the Subfleet daemon in local-only or local-network (LAN) mode (see [web-monitor/problem.md](../web-monitor/problem.md)).
- **transcript file reference**: A reference to a file on the host machine appearing inside a session transcript, including a Markdown link in an agent answer (absolute path, relative path, or `file://` URI, with or without a line reference), an explicit `file://` URI in a prompt, or a file path argument in a tool invocation.
- **line reference**: An optional single-line or line-range locator attached to a transcript file reference (for example, `#L10` or `#L10-L20`) identifying target lines within a text file.
- **referenced file**: The host-machine file identified by a transcript file reference.
- **in-browser preview**: Viewing a referenced file directly inside the browser (such as formatted Markdown, plain text or source code, or an image) without opening a separate local application.
- **file download**: Saving a copy of a referenced file from the host machine to the operator's browsing device for opening in a local application, regardless of file format.
