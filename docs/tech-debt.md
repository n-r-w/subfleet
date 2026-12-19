# Technical Debt

Format each entry as `## TD.NN: <short title>` with bullets `**Location:**` (relative link), `**Observation:**`, `**Impact:**`, and optional `**Note:**`. Remove resolved entries instead of marking them closed.

## TD.01: File references with line ranges (including Unicode dashes) are not consistently linkified and positioned in preview

- **Location:** [internal/pkg/fileref/reference.go](../internal/pkg/fileref/reference.go#L29-L30), [web/src/utils/fileTokens.ts](../web/src/utils/fileTokens.ts#L4-L21), [web/src/components/fileviewer/CodeViewer.tsx](../web/src/components/fileviewer/CodeViewer.tsx#L25-L41)
- **Observation:** Line-locator parsing in `suffixLine` and `fragmentLine` only accepts an ASCII hyphen (`-`) for line ranges, so references using Unicode dashes such as `internal/infra/driver/codex/session/controls.go:154–175` (en-dash) are not recognized as file links. References with line locators (for example, `/tmp/eval-rm12-20261219/cq/repo/internal/infra/driver/codex/session/controls.go:154`) also need consistent linkification across UI surfaces and reliable positioning to the start of the target line/range when opened in preview.
- **Impact:** Operators cannot click line-ranged file citations produced by agents to jump straight to the referenced lines in the file viewer and must navigate to the file and line manually.
- **Note:** `CodeViewer` already supports `lineStart`/`lineEnd` highlighting and scrolling once parsed locators reach it; verify end-to-end locator extraction, linkification, and scroll positioning for both single-line (`:154`) and ranged (`:154–175` / `:154-175`) references.

## TD.02: Display home-relative paths with `~/` in the web UI

- **Location:** [web/src/components/SessionsPane.tsx](../web/src/components/SessionsPane.tsx#L363-L364), [web/src/components/SessionHeader.tsx](../web/src/components/SessionHeader.tsx#L112-L114), [web/src/components/Chats.tsx](../web/src/components/Chats.tsx#L21), [web/src/components/Changes.tsx](../web/src/components/Changes.tsx#L153-L154)
- **Observation:** UI components render full absolute workspace and session paths (such as `/home/<user>/dev/nrw/agent-rules-improvement`) verbatim instead of abbreviating the user's home directory prefix to `~/` (for example, `~/dev/nrw/agent-rules-improvement`).
- **Impact:** Full absolute home paths consume limited horizontal space across lists, headers, and metadata chips, causing earlier truncation and harder visual scanning.
- **Note:** The browser does not know the daemon host's home directory on its own, so shortening paths consistently across UI surfaces (while keeping full paths available in tooltips/copy actions as needed) will require exposing the home directory prefix or a display helper from the daemon API.
