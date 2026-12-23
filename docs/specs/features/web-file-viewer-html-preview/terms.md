# Feature Terminology: Sandboxed HTML Preview in the File Viewer

For project-wide definitions (`subfleet`, `daemon`, `operator`, `orchestrator`, `subagent`, `session`), see [docs/terms.md](../../../terms.md). For Web UI and File Viewer terms (`Web Monitor`, `local-only mode`, `local-network (LAN) mode`, `transcript file reference`, `line reference`, `referenced file`, `in-browser preview`, `file download`), see [docs/specs/features/web-monitor/terms.md](../web-monitor/terms.md) and [docs/specs/features/web-monitor-file-viewer/terms.md](../web-monitor-file-viewer/terms.md).

## Feature Terms

- **HTML artifact**: A standalone `.html` or `.htm` host file referenced in a session transcript or opened from a Markdown preview (for example, an interactive UI mockup, an architecture diagram page, or a visual report).
- **rendered HTML preview**: Displaying an HTML artifact as a live, interactive rendered web page inside the File Viewer (drawer or separate tab) instead of syntax-highlighted source text.
- **opaque-origin sandbox**: A browser isolation boundary (`sandbox="allow-scripts"` without `allow-same-origin`) that assigns the rendered HTML document a unique `null` origin separate from the Subfleet Web UI origin, preventing access to Subfleet DOM, storage, cookies, opener windows, and same-origin APIs.
- **direct rendered tab**: A dedicated browser tab opening the sandboxed rendered HTML preview directly at full browser viewport dimensions without File Viewer chrome, matching how Subfleet opens native PDF previews in a separate tab.
