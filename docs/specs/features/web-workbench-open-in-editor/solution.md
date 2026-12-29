# Technical Solution: Open Chat, Project, and Files in External Editor

## Problem Statement
See [problem.md](problem.md), [terms.md](terms.md), and [prd.md](prd.md). Operators cannot open a chat worktree, a registered project or checkout, or an inspected folder/file/line in a desktop editor from Web Workbench, even though the UI already has physical host paths and the daemon runs under a known OS user.

This feature builds on implemented [Web Workbench Project Workspace](../web-workbench-project-workspace/solution.md) (`RM55`) and is recommended to be sequenced directly after [Web Workbench Unified Center Stage and Diff Review](../web-workbench-unified-center-review/solution.md) (`RM58`) and before [Live Workspace Monitoring](../web-workbench-live-workspace-monitoring/solution.md) (`RM60`), so it attaches directly to the center-stage `DiffView.tsx`, standalone `DiffViewerPage.tsx`, `FileViewerHeader.tsx` (`PathCopyMenu`), and `ReferenceActions.tsx` (`useReferenceActions`) in one pass.

## Proposed Solution
Implement external-editor launching purely as browser-side custom URI construction backed by one optional read-only daemon metadata field (`host_user`), with zero server-side GUI spawning, zero new database tables, and zero Settings modal bloat:

1. **Expose daemon OS username (`host_user`) alongside `home_path`:** Add a small helper `projectdir.HostUser() mo.Option[string]` (resolved once at startup alongside `projectdir.HomePath()` via `os/user.Current()` with `USER` env fallback) and thread optional `host_user?: string` onto the existing Web bootstrap/detail responses (`WebTasksResponse`, `SessionDetailResponse`, `WebFileResponse`) and `WebChanges` (so standalone `/tasks/:id/diff` and `/projects/:key/diff` tabs introduced by `RM58` resolve auto-SSH too). No new endpoints or extra HTTP requests are added.
2. **Single pure URI builder and browser-local preference hook (`web/src/utils/externalEditor.ts` + `web/src/state/useExternalEditor.tsx`):**
   - Centralize the seven preset definitions (`vscode`, `vscode-insiders`, `cursor`, `windsurf`, `antigravity`, `vscodium`, `zed`), path-segment percent encoding, directory/file/line formatting, and auto/override SSH resolution in one pure TypeScript module.
   - The outer provider owns the browser-local preferences described below. Each provider scope resolves its connection target and shares its launch callback through React context. Nested scopes inherit the daemon username unless they supply their own.
3. **One reusable quiet-chrome split control and one shared menu-item helper (`web/src/components/editor/`):**
   - `OpenInEditorButton`: `26px` quiet-chrome split control (`[Editor icon + label | ▾]`, with `compact` icon-only prop and CSS `@container` collapse on narrow headers). Left click launches the deep link via a transient `<a href={uri}>` click (preserving SPA state and live SSE/WebSocket streams); caret click opens an AntD dropdown listing all presets (with checkmark on current default) plus a divider and a quiet connection footer row (`rvnikulenk@10.222.2.21 · auto` / `Local machine · auto`) that expands inline to switch `Auto | Local | Custom SSH` and `Reset to auto`.
   - `useOpenInEditorMenuItem`: builds the `Open in <Default Editor>` menu entry with a nested preset submenu for AntD `MenuProps['items']`, shared across `ProjectLifecycleMenu`, `TaskLifecycleMenu`, and `ReferenceActions` (`FileRowMenu`, `ChangesTree`, and `FileViewer` line right-click menu).

```mermaid
---
config:
  layout: elk
  flowchart:
    wrappingWidth: 700
    htmlLabels: true
---
flowchart TD
  Daemon["`**Daemon Startup**
  projectdir.HostUser() -> host_user`"]
  API["`**Existing Web API Responses**
  WebTasksResponse, SessionDetailResponse, WebFileResponse, WebChanges`"]
  Prefs["`**Browser-Local State**
  localStorage: default editor + connection override`"]
  Builder["`**buildEditorUri()**
  auto loopback/SSH + segment encoding + trailing / or :line`"]
  Split["`**OpenInEditorButton**
  TaskHeader, ProjectWorkspace, FileViewerHeader, DiffView`"]
  Menus["`**useOpenInEditorMenuItem**
  ProjectLifecycleMenu, TaskLifecycleMenu, ReferenceActions`"]
  OS["`**OS Protocol Handler**
  vscode://, cursor://, windsurf://, zed://, ...`"]

  Daemon --> API
  API --> Builder
  Prefs --> Builder
  Builder --> Split
  Builder --> Menus
  Split --> OS
  Menus --> OS
```

### Folder structure
```text
api/operator/
  main.tsp                                      # Modified: add optional host_user?: string on WebTasksResponse, SessionDetailResponse, WebFileResponse, and WebChanges
  *.gen.go, webapi/server.gen.go                # Regenerated via task generate
internal/
  infra/projectdir/
    directories.go                              # Modified: add HostUser() mo.Option[string] alongside HomePath()
  app/
    service.go                                  # Modified: resolve hostUser once at startup and pass to webmonitor, webfile, and workbench reviewer
  usecase/
    webmonitor/                                 # Modified: carry hostUser alongside homeDir in Tasks and SessionDetail responses
    webfile/                                    # Modified: carry hostUser alongside homeDir in WebFileView
    workbench/                                  # Modified: carry hostUser on Changes review responses for standalone /diff tabs
  controller/web/
    interfaces.go, types.go, task_types.go, review_types.go  # Modified: add HostUser mo.Option[string] to response DTOs
    tasks.go, handlers.go, files.go, review.go               # Modified: map HostUser to generated OpenAPI pointer field
web/src/
  api/
    schema.gen.ts, types.ts                     # Regenerated / updated with host_user?: string
  utils/
    externalEditor.ts                           # New: preset registry, loopback detection, SSH target resolution, URI builder, safe anchor launch
    externalEditor.test.ts                      # New: unit tests for local/remote/override, encoding, dot folders, line numbers, Zed vs VS Code family
  state/
    useExternalEditor.tsx                       # New: ExternalEditorProvider + hook backed by localStorage (default editor, connection override, daemon hostUser)
  components/
    editor/
      EditorIcons.tsx                           # New: crisp inline SVG glyphs for the 7 editor presets
      OpenInEditorButton.tsx                    # New: quiet-chrome split button + preset dropdown + inline SSH override footer
      OpenInEditorButton.css                    # New: 26px quiet-chrome split button and inline SSH override styles
      OpenInEditorMenuItem.tsx                  # New: shared AntD menu item with a nested preset submenu
      editorPresetItems.tsx                     # New: shared default-launch label and preset item builder
      OpenInEditorButton.test.tsx               # New: component tests for switching default editor, SSH override, disabled state, URI emission
    shell/MonitorShell.tsx                      # Modified: wrap workspace in ExternalEditorProvider fed by chatList.hostUser / sessionDetail.host_user
    task/TaskHeader.tsx                         # Modified: render OpenInEditorButton in tools group (disabled when worktree removed)
    projects/ProjectWorkspace.tsx               # Modified: render OpenInEditorButton in Project Header for active checkout
    chats/TaskLifecycleMenu.tsx                 # Modified: add Open in <Editor> submenu to ProjectLifecycleMenu (alongside Copy path) and TaskLifecycleMenu
    files/ReferenceActions.tsx                  # Modified: prepend Open in <Editor> submenu in useReferenceActions before Copy relative/absolute path (covers Files, Changes, FileViewer lines; excluded from header copy-only PathCopyMenu)
    fileviewer/FileViewerHeader.tsx             # Modified: render compact OpenInEditorButton in tools group (passes selected lineStart)
    fileviewer/FileViewer.tsx                   # Modified: provide ExternalEditorProvider fed by the inspected file's host_user in both presentations
    changes/DiffView.tsx                        # Modified (after RM58 splits DiffView out of Changes.tsx): render compact OpenInEditorButton in DiffView tools group
    changes/DiffViewerPage.tsx                  # Modified (after RM58): provide ExternalEditorProvider fed by changes.host_user for standalone /diff tabs
tests/
  cases/workbench/                              # Updated: assert optional host_user metadata exposure end-to-end where appropriate
```

### Data Models
- **No SQLite schema migration and no `config.yaml` changes.**
- **Browser-local preferences (`localStorage`):**
  - `subfleet.externalEditor.id`: `EditorId` (`"vscode" | "vscode-insiders" | "cursor" | "windsurf" | "antigravity" | "vscodium" | "zed"`), defaulting to `"vscode"`; unknown stored values fall back cleanly to `"vscode"`.
  - `subfleet.externalEditor.connection`: JSON object `{ mode: "auto" | "local" | "ssh"; sshHost?: string }`, defaulting to `{ mode: "auto" }`; malformed stored JSON falls back to `{ mode: "auto" }`.
- **Editor presets (`web/src/utils/externalEditor.ts`):** An ordered map pairs each `EditorId` with its display label. The ID is the URI scheme, and Zed uses its own path format.
- **Backend read-only metadata (`mo.Option[string]`):**
  - `HostUser mo.Option[string]` propagated alongside `HomePath mo.Option[string]` on `webmonitor` task/session view models, `webfile` file view model, and `workbench` / `web.Changes` review responses (for standalone `/diff` tabs).

### Programming Interfaces
- **`projectdir.HostUser() mo.Option[string]` (`internal/infra/projectdir/directories.go`):**
  - Returns the trimmed current OS username from `os/user.Current()`, falling back to `os.Getenv("USER")` when `user.Current()` fails, or `mo.None[string]()` if empty.
- **`web/src/utils/externalEditor.ts`:**
  - `isLoopbackHostname(hostname: string): boolean` — matches `localhost`, `127.0.0.1`, `::1`, `[::1]`, and `*.localhost` (case-insensitive).
  - `resolveConnectionTarget({ hostname, hostUser, override })` — pure resolver returning a local or SSH destination, each with a `source` of `'auto'` or `'custom'`; SSH destinations also carry the effective `host`.
  - `buildEditorUri({ editor, absPath, isDir, line, target }): string` — pure URI formatter.
  - `openEditorUri(uri: string): void` — creates a detached `<a href={uri} rel="noopener noreferrer">` and invokes `.click()` without altering SPA navigation or interrupting live connections.
- **`web/src/state/useExternalEditor.tsx`:**
  - `<ExternalEditorProvider hostUser={hostUser}>` shares preferences, the effective target, and the launcher with controls that read `useExternalEditor()`.

### Contracts
Defined in `api/operator/main.tsp` and generated via `task generate`:
- **`WebTasksResponse`**: adds optional `host_user?: string;` directly alongside `home_path?: string;`.
- **`SessionDetailResponse`**: adds optional `host_user?: string;` directly alongside `home_path?: string;`.
- **`WebFileResponse`**: adds optional `host_user?: string;` directly alongside `home_path?: string;`.
- **`WebChanges`**: adds optional `host_user?: string;` so standalone `/tasks/:id/diff` and `/projects/:key/diff` tabs (`RM58`) can resolve auto-SSH without an extra request.

Backward-compatible additive fields only; existing clients ignoring unknown fields continue working unchanged.

### Behavior and Configuration
- **URI construction rules (`buildEditorUri`):**
  - Normalize `absPath` by stripping trailing slashes (preserving root `/`), splitting on `/`, and applying `encodeURIComponent` to each non-empty segment so spaces, `#`, `?`, and `%` are safely encoded while `/` remains literal.
  - Directory target (`isDir === true`): append a trailing `/` (e.g., `/home/rvnikulenk/my.repo/`).
  - File target (`isDir === false`): omit trailing `/`; when `line` is a positive integer (e.g., `selectedRange?.start ?? lineStart`), append `:${line}` (e.g., `/home/rvnikulenk/repo/service.go:22`). For remote SSH VS Code-family URIs without an explicit line, default to `:1` because VS Code's `vscode-remote` protocol handler classifies remote paths without a trailing `:<line>` suffix as folder workspaces rather than files.
  - **VS Code family (`vscode`, `vscode-insiders`, `cursor`, `windsurf`, `antigravity`, `vscodium`):**
    - Local: `${scheme}://file${pathPart}${isDir ? '?windowId=_blank' : ''}`
    - Remote SSH: `${scheme}://vscode-remote/ssh-remote+${sshHost}${pathPart}${isDir ? '?windowId=_blank' : ''}`
  - **Zed (`zed`):**
    - Local: `zed://file${pathPart}`
    - Remote SSH: `zed://ssh/${sshHost}${pathPart}`
- **Automatic connection resolution & override:**
  - In `mode === "auto"`: loopback `window.location.hostname` resolves to `local`; non-loopback resolves to `ssh` with `${hostUser}@${hostname}` (wrapping bare IPv6 literals in `[...]` if needed, or omitting `<user>@` if `hostUser` is unavailable).
  - In `mode === "local"`: always resolves to `local` (covers opening a LAN IP directly on the daemon host itself).
  - In `mode === "ssh"`: uses the user-supplied trimmed `sshHost` (e.g., `devbox`, `user@host`, or `user@host:2222`); empty input falls back to `auto`.
  - Switching editor in any dropdown or context submenu updates `subfleet.externalEditor.id` in `localStorage` and broadcasts through `ExternalEditorProvider` (plus a `storage` listener for multi-tab sync) so every open button and menu item updates immediately.
- **Placement and menu ordering (aligned with `RM55` Project Workspace and `RM58` Unified Center Review):**
  - `TaskHeader`: `OpenInEditorButton` placed in `tools` (left of `|` divider, beside `Stop` when active). Disabled with explanatory tooltip when `task.worktree?.removed` is true; omitted when `task.physical_cwd || task.cwd` is empty.
  - `ProjectWorkspace` Project Header: `OpenInEditorButton` placed in `tools` (left of `|` divider before `+ New chat` and `Project settings`). Targets the currently selected checkout (`main` or selected linked/external worktree); disabled with explanatory tooltip when the selected checkout is missing on disk.
  - `FileViewerHeader`: a compact `OpenInEditorButton` opens the file and can pass the start of the selected source range or a valid active source locator. The shared `FileViewer` supplies the inspected file's `host_user` in both center-stage and standalone views.
  - `DiffView`: a compact `OpenInEditorButton` opens the checkout file without a source line. The diff branch pill stays in the metadata bar. For standalone tabs, `DiffViewerPage` supplies `changes.host_user`. Both viewer headers keep `PathCopyMenu` copy-only.
  - `ProjectLifecycleMenu`: inserts `Open in <Editor> ▸` alongside `Copy path` (only when `project.path` is present).
  - `TaskLifecycleMenu`: inserts `Open in <Editor> ▸` alongside `Copy path` when `path` is present and `!task.worktree?.removed`.
  - `ReferenceActions`: prepends `Open in <Editor> ▸` + divider inside `useReferenceActions` before `Copy relative path` / `Copy absolute path` when `absPath` is present, automatically covering `FileRowMenu` (Project tree including root folder + Host browser), `ChangesTree` (folders and files), and `FileViewer` highlighted-line context menus (passing `lineRange?.start`) while keeping `RM58`'s `useCopyReferenceItems` / `PathCopyMenu` copy-only.
- **CSP, browser prompts, and connection safety:**
  - Existing `cspValue` in `internal/controller/web/service.go` does not restrict custom URI navigation and requires no relaxation.
  - Opening via a detached `<a href={uri}>` click keeps SSE streams and terminal WebSockets uninterrupted.
  - Literal `@` in `ssh-remote+<user>@<host>` and `:<line>` file navigation are verified on macOS VS Code.
  - On plain `http://` non-loopback origins (such as LAN or Tailscale hostnames), Chromium-based browsers omit the "Always allow" checkbox in the external protocol confirmation dialog due to secure-context rules; operators can suppress the prompt per origin via the browser's `AutoLaunchProtocolsFromOrigins` policy or by serving Web Workbench over HTTPS.

## Performance and Resource Considerations
No material impact on performance, memory, storage, or startup transfer size:
- `host_user` adds ~15–30 bytes to existing JSON responses already carrying `home_path`.
- All new UI code consists of a tiny pure URI helper, compact inline SVGs, and one lightweight split-button/menu module (< 3 KiB compressed), keeping well within `web/build/startupPolicy.ts` budgets.

## Rollout and Data Migration
- Project Workspace (`RM55`) is already implemented on `master`. Recommended sequence: implement directly after [Web Workbench Unified Center Stage and Diff Review](../web-workbench-unified-center-review/solution.md) (`RM58`) and before [Live Workspace Monitoring](../web-workbench-live-workspace-monitoring/solution.md) (`RM60`), so `DiffView.tsx`, `DiffViewerPage.tsx`, `FileViewerHeader.tsx`, `ReferenceActions.tsx`, `MonitorShell.tsx`, and `api/operator/main.tsp` are updated once cleanly without rework.
- No database migration, daemon config migration, or special rollout steps are required.
- Regenerate OpenAPI types via `task generate` and rebuild embedded UI assets via `task build-web`.

## Security Considerations
- Subfleet operates within a single-owner local/LAN trust boundary.
- Exposing `host_user` on existing Operator Web API responses that already expose `home_path` (which typically contains the username) introduces no new trust boundary exposure.
- Only allow-listed built-in editor URI schemes (`vscode`, `vscode-insiders`, `cursor`, `windsurf`, `antigravity`, `vscodium`, `zed`) are ever constructed; arbitrary `javascript:` or untrusted schemes cannot be generated.
- Custom SSH host overrides sanitize/reject whitespace, `/`, `?`, and `#` characters to prevent malformed URI injection into path or query segments.

## Overengineering and Overspecification Considerations
- **Complexity:**
  - *Exposing `host_user` from the daemon* (instead of omitting username from auto-SSH URIs): justified because desktop/laptop OS usernames frequently differ from Linux dev-server usernames (for example, `rvnikulenk@10.222.2.21`), and adding one optional field alongside existing `home_path` is ~20 lines across Go/TypeSpec while making LAN/VPN Remote-SSH truly zero-config.
  - *Inline SSH connection footer inside the split-button dropdown* (instead of adding a Settings modal tab or omitting override entirely): justified because `ssh -L` loopback tunnels and custom `~/.ssh/config` aliases cannot be auto-detected by the browser; placing the collapsed single-line status/override inside the dropdown footer avoids Settings bloat while keeping recovery one click away from the control where a mismatch appears.
  - *Omitting JetBrains Gateway and custom URI templates*: explicitly excluded by proportionality because JetBrains Gateway requires remote IDE product/version paths and arbitrary URI templates add configuration UI complexity for marginal benefit.
- **Overall assessment:** The entire feature adds one additive metadata field on the backend and one cohesive frontend module reused across all six Workbench surfaces, keeping complexity tightly proportional to daily operator value.
- **Implementation discretion:** Exact CSS class names, inline SVG paths for preset glyphs, AntD `Dropdown` vs. `Popover` composition for the inline SSH override panel, and exact unit-test fixture layout remain at the implementer's discretion within existing project coding rules and UI guidelines.

## Open Questions
None.

## References
- [problem.md](problem.md) - Problem statement and user scenarios.
- [terms.md](terms.md) - Feature terminology.
- [prd.md](prd.md) - Functional/non-functional requirements and critical scenarios.
- [mockup.html](mockup.html) - Interactive visual mockup covering Chat View, Project View, File Viewer, Removed Worktree, and Dark/Light themes.
- [Project Workspace Solution](../web-workbench-project-workspace/solution.md) - Implemented Project Workspace baseline (`RM55`).
- [Unified Center Review Solution](../web-workbench-unified-center-review/solution.md) - Recommended preceding feature (`RM58`) introducing center-stage `DiffView.tsx`, standalone `DiffViewerPage.tsx`, `PathCopyMenu`, and `useCopyReferenceItems`.
- [Live Workspace Monitoring Solution](../web-workbench-live-workspace-monitoring/solution.md) - Recommended following feature (`RM60`).
- [`docs/guidelines/ui-controls-and-navigation.md`](../../../guidelines/ui-controls-and-navigation.md) - Quiet-chrome header anatomy, button hierarchy, and row context menus.
- [`api/operator/main.tsp`](../../../../api/operator/main.tsp) - Operator HTTP API TypeSpec contract.
