# Technical Solution: Compact Tool Call Expansion and Bounded Scrollable Tool Outputs in Web Workbench

## Problem Statement

See [problem.md](problem.md) and [prd.md](prd.md).

Expanding long tool calls currently unwraps flattened `tool_subject` strings into multi-line headers in `History.tsx`, duplicates long `entry.detail` paragraphs above arguments in `TranscriptEntryBody.tsx`, forces multi-line arguments into the narrow value column of `ToolArgumentsList.tsx`, styles Main Chat tool outputs as unframed plain text, and leaves all tool inputs/outputs outside `WaitResultsList.tsx` vertically unbounded.

## Proposed Solution

Generalize the bounded framed-block primitive introduced for `subagent_wait` responses in `RM19` (`web/src/components/WaitResultsList.tsx` and `.sf-wait-result.sf-block` in `web/src/styles.css`) into one shared `FramedCodeBlock` component, partition compact scalar arguments from full-width long argument blocks in `ToolArgumentsList.tsx`, and unify single-line name-only expanded tool headers (`Q1-O2`) with lossless subject fallback across both Main Chat Timeline (`History.tsx`) and Subagent Transcript (`TranscriptView.tsx` / `TranscriptEntryBody.tsx`). No backend, Operator API, or SQLite changes are needed.

```text
Shared primitive:
  FramedCodeBlock (web/src/components/FramedCodeBlock.tsx + un-scoped .sf-block in styles.css)
    ├── WaitResultsList.tsx      (wait response cards via custom header slot)
    ├── ToolArgumentsList.tsx    (compact scalar <dl> + full-width long argument blocks)
    ├── History.tsx              (tool Result, Error, and fallback subject when uncovered by args)
    ├── TranscriptEntryBody.tsx  (tool Result, Error, uncovered detail, unknown_event/result blocks)
    ├── SubagentCallBody.tsx     (Prompt, Message, Error, Raw result)
    ├── WorkflowCallBody.tsx     (Error, raw fallback)
    └── WaitDetails.tsx          (wait diagnostic block)
```

### 1. Shared Framed Scrollable Primitive (`web/src/components/FramedCodeBlock.tsx`)

Extract and generalize the measurement, overflow fade, height toggle, and copy behavior already verified in `WaitResultsList.tsx` (`WaitResultCard`) so there is a single owner for bounded monospace blocks across the entire Web SPA:

```ts
export interface FramedCodeBlockProps {
  /** Simple header label (argument key or section label) when `header` is omitted. */
  title?: string;
  /** Visual role of `title`: monospace argument key or uppercase section label. */
  titleKind?: 'arg' | 'section';
  /** Optional custom header-left content (used by WaitResultCard for role/outcome tags). */
  header?: ReactNode;
  /** Rendered body inside `<pre>`, supporting interactive file links as ReactNode. */
  children?: ReactNode;
  /** Optional italicized placeholder rendered when content is explicitly empty (e.g. wait response). */
  emptyFallback?: ReactNode;
  /** Complete original plain text copied by the header CopyButton; omits Copy when empty/undefined. */
  copyText?: string;
  /** Visual tone controlling border and text accent (`error` uses `--sf-err-border`). */
  tone?: 'default' | 'error';
  /** Optional ARIA role applied to the content container (for example, `alert` on tool errors). */
  role?: string;
  /** Additional className for caller-specific adjustments (for example, `sf-wait-result`). */
  className?: string;
}
```

#### Overflow detection and height-cap mechanics

- **Default cap:** Un-scope `.sf-wait-result.sf-block` rules in `web/src/styles.css` (lines 1798-1865) to `.sf-block`, preserving `max-height: 220px` when `data-expanded="false"`, `border: 1px solid var(--sf-border)`, `background: var(--sf-code-bg)`, and theme-aware sticky fade `linear-gradient(transparent, var(--sf-code-bg))`.
- **Error variant:** Add `.sf-block[data-tone="error"]` reusing `--sf-err-border` for border styling and `--sf-hl-keyword` for error text/header tint (unifying with `.sf-code-error`).
- **Scroll-bottom clearance:** When `data-expanded="false"` and overflowing, give `<pre>` slightly extra bottom padding (`padding-bottom: 22px`) so scrolling to the end of a capped block keeps the last line readable above the sticky fade gradient.
- **Real layout overflow measurement:** Reuse the exact `ResizeObserver` pattern from `WaitResultsList.tsx`:
  - Observe both the scroll wrapper (`previewRef`) and `<pre>` (`textRef`) whenever `!expanded`.
  - Compute `scrollHeight > clientHeight + 1`; fall back to `lines > previewLineLimit` (`previewLineLimit = 10`) only when `scrollHeight === 0 && clientHeight === 0` (non-layout test environments such as `jsdom`, or while inside a closed native `<details>` in `History.tsx`).
  - When a closed `<details>` in `History.tsx` is opened, the observed element transitions from `0x0` to visible dimensions and triggers `ResizeObserver` automatically, immediately correcting `overflowing` to the real rendered height—including wrapped single-line payloads (such as minified JSON with `lines === 1`).
- **Toggle labeling:** Reuse existing copy constants (`Show all`, `Show all (${lines} lines)` when `lines > 1`, `Show less`) with `aria-expanded={expanded}` and `aria-controls={scrollId}` on the toggle button. Compute `lines` from `copyText` when available (or `textRef.current?.textContent`) so `ReactNode` bodies with embedded `<a>` file links report accurate line counts.
- **Clipboard copy:** Reuse existing `<CopyButton text={copyText} showLabel />` (`web/src/components/CopyButton.tsx`), preserving the manual-copy fallback modal (`useCopyText`) and ensuring `Copy` always copies the complete original text even while the block is capped.

### 2. Partitioned Structured Tool Arguments (`web/src/components/ToolArgumentsList.tsx`)

Split tool arguments strictly by content shape rather than hardcoding tool or provider parameter names (preserving backend-agnostic shared UI layers):

```ts
// Arguments with embedded newlines or exceeding compact inline width move to full-width blocks.
const INLINE_ARG_MAX_LENGTH = 100;

function isBlockArgument(rawValue: string): boolean {
  return rawValue.includes('\n') || rawValue.length > INLINE_ARG_MAX_LENGTH;
}
```

- **Normalized argument entry:** Retain both `rawValue: string` (the exact plain-text value for `isBlockArgument`, line counting, and `copyText`) and `rendered: ReactNode` (for transcript entries with `file_links`, built via `renderTextWithFileLinks(arg.value, arg.file_links, props.entryIndex, props.onOpenFile, index)` preserving original `toolArgIndex`; for managed timeline `Record<string, unknown>`, `formatToolArgument(value)`).
- **Deterministic rendering order:**
  1. Sort arguments lexically by `key` (preserving existing deterministic order).
  2. Render all compact scalar arguments (`!isBlockArgument(rawValue)`) in `<dl className="sf-args-list">` so `WaitMsBeforeAsync: 10000`, `Path`, `StartLine`, and `EndLine` stay compact and scannable.
  3. Render all long/multi-line arguments (`isBlockArgument(rawValue)`) beneath the scalar grid inside a vertical flex container (`.sf-args-blocks`) using `<FramedCodeBlock title={key} titleKind="arg" copyText={rawValue}>{rendered}</FramedCodeBlock>`.
- **Nested JSON objects/arrays:** Because `formatToolArgument` pretty-prints objects/arrays with 2-space indentation (`\n`), nested JSON arguments automatically classify as block arguments and render cleanly at full width with `Copy` and height cap.

### 3. Unified Single-Line Tool Headers and Lossless Subject Fallback

#### Shared redundancy helper (`web/src/utils/format.ts`)

Add a small pure helper `isToolSubjectCovered(subject, args)` used by both `History.tsx` and `TranscriptEntryBody.tsx`:

- Return `false` if `subject?.trim()` is empty (nothing to fall back to) or `args` has no entries.
- Normalize `subject` via `singleLine(subject)`.
- Return `true` if `args` (either `TranscriptToolArgument[]` or `Record<string, unknown>`) contains any formatted string value whose `singleLine(value)` equals the normalized subject, OR if the normalized subject equals `singleLine(summarizeArgs)` (matching `internal/usecase/transcript/tool.go`'s `summarizeToolArgs` fallback).
- When `subject` is non-empty and `!isToolSubjectCovered(subject, args)`, the expanded tool body renders `subject` (inside `FramedCodeBlock` when multi-line or `> 100` chars, or a compact muted line when short) so hiding the preview in the expanded header never drops information.

#### Main Chat Timeline (`web/src/components/History.tsx` and `web/src/workbench.css`)

- **Header (`Q1-O2`):**
  - Remove the `expanded` / `setExpanded` state in `ActivityItem` (`History.tsx:73, 205, 209`), which existed only to toggle tool header context.
  - Compute `context = tool ? toolContext(chat?.tool_subject, chat?.tool_args, text) : undefined`.
  - Render tool summary as:
    ```tsx
    <span className="sf-tool-heading">
      <span>{toolName}</span>
      {context && (
        <span className="sf-step-preview" title={context}>
          {toolName && ' · '}
          {context}
        </span>
      )}
    </span>
    ```
  - Existing `.sf-step[open] summary .sf-step-preview { display: none; }` immediately hides `context` when `<details className="sf-step">` opens, matching `thinking`, `subagent`, `workflow`, and `workflow_call` rows with zero extra React renders on toggle.
- **Unconditional single-line disclosure summaries (`NRQ.01`):**
  - Change `.sf-step:not([open]) > summary > :is(span, .sf-action-link)` in `workbench.css:556` to `.sf-step > summary > :is(span, .sf-action-link)` (and ensure `.sf-tool-heading` clips with `min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap;`) so even unusually long `server/tool` names or `Delegation` summaries never wrap onto multiple lines and shift chevrons/timestamps when open.
- **Unified tool body:**
  - Wrap expanded tool children inside `<div className="sf-structured-body">` (giving consistent `gap: 10px` spacing matching `TranscriptEntryBody`).
  - Render in order: `sessionButton` (if any), fallback subject (if `!isToolSubjectCovered(chat?.tool_subject, chat?.tool_args)`), `<ToolArgumentsList args={chat.tool_args} />`, tool `text` output inside `<FramedCodeBlock title={chat?.tool_failed ? 'Error' : 'Result'} titleKind="section" tone={chat?.tool_failed ? 'error' : 'default'} copyText={text}>{renderTextWithFileLinks(text, links, row.cursor, open)}</FramedCodeBlock>`, and `chat.error` inside `<FramedCodeBlock title="Error" titleKind="section" tone="error" role="alert" copyText={chat.error}>{chat.error}</FramedCodeBlock>`.
  - Keep `thinking` entries rendering `<pre className="sf-plain-text">` without height caps (`NRQ.02`).

#### Subagent Transcript (`web/src/components/TranscriptView.tsx`, `TranscriptEntryBody.tsx`, `web/src/styles.css`)

- **Header (`Q1-O2`):**
  - In `TranscriptView.tsx`, handle `entry.kind === 'tool'` alongside `workflowCall` and `wait`: render `<EntityIcon kind="tool" ... />` followed by a structured `<span className="sf-tool-heading">` displaying `${name}${state}` and a preview `<span className="sf-step-preview">` with ` — ${detail}` hidden when expanded (`!active.has(key)` or `.ant-collapse-header[aria-expanded="true"] .sf-step-preview { display: none; }`).
  - Exclude `entry.kind === 'tool'` from header `<CopyButton>` (matching `workflowCall` and `wait` on lines 284-289 of `TranscriptView.tsx`), because expanded tools now expose explicit per-block `Copy` controls next to every framed argument, `Result`, and `Error` block. Header `<CopyButton>` remains unchanged for `Prompt`, `Answer`, `Thinking`, and non-tool entries.
- **Body (`TranscriptEntryBody.tsx`):**
  - Replace `showFullDetail` (`lines 106-114`) with `!isToolSubjectCovered(entry.detail, entry.tool_args)` so long `entry.detail` strings that duplicate `tool_args` no longer appear in `.sf-tool-meta`, while uncovered `entry.detail` strings still render losslessly.
  - Replace `<div className="sf-section"><div className="sf-section-label">Result</div><pre className="sf-code-block">...</pre></div>` with `<FramedCodeBlock title={entry.tool_state === 'failed' ? 'Error' : 'Result'} titleKind="section" tone={entry.tool_state === 'failed' ? 'error' : 'default'} copyText={output}>{output}</FramedCodeBlock>`.
  - Replace fallback `<pre className="sf-code-block">{entry.result}</pre>` (line 164, non-`thinking`) with `<FramedCodeBlock title="Result" titleKind="section" copyText={entry.result}>{entry.result}</FramedCodeBlock>`.

### 4. Structured Subfleet Call Adoption

Migrate all remaining potentially large tool call blocks onto `FramedCodeBlock` so no tool surface bypasses bounded scrolling:

- **`web/src/components/WaitResultsList.tsx`:** Refactor `WaitResultCard` to render `<FramedCodeBlock className="sf-wait-result" header={...} copyText={response || undefined} emptyFallback={response === '' ? <em className="sf-wait-empty-response">{emptyResponse}</em> : undefined}>{response ? response : undefined}</FramedCodeBlock>`. All existing wait-result UX, ARIA attributes, tags, role links, and tests remain identical with zero duplicated observer/toggle logic.
- **`web/src/components/SubagentCallBody.tsx`:** Replace raw `<pre className="sf-code-block">` for `Prompt`, `Message`, `error_text` (`title="Error"`, `tone="error"`), and `Raw result` with `FramedCodeBlock`.
- **`web/src/components/WorkflowCallBody.tsx`:** Replace raw `<pre className="sf-code-block">` for `error_text` (`title="Error"`, `tone="error"`) and `raw` fallback (`title="Result"`) with `FramedCodeBlock`.
- **`web/src/components/WaitDetails.tsx`:** Replace raw `<pre className="sf-code-block sf-code-error">` for `diagnostic.text` (`title={diagnostic.label}`, `tone="error"`) with `FramedCodeBlock`.

### 5. Compatibility with Planned Features (`RM21`, `RM22`, `RM17`)

- **`RM22` (Collapsible intermediate steps):** `RM22` folds consecutive steps at the timeline projection layer and renders surface-native child items inside `.sf-step-group-children`. Because `RM23` operates strictly inside individual tool rows and their expanded bodies, both features compose cleanly in either implementation order.
- **`RM21` (Unified controls, headers, and stream navigation):** Touches panel header chrome and floating stream navigation and does not overlap with per-entry tool disclosure.
- **`RM17` (Frontend structure):** Adding one focused reusable primitive (`FramedCodeBlock.tsx`) and unifying duplicated `.sf-block` / tool-output rendering across `History`, `TranscriptEntryBody`, and `WaitResultsList` directly reduces cross-view divergence.

### 6. Testing and Visual Verification Strategy

- **Unit and component tests:**
  - `web/src/components/FramedCodeBlock.test.tsx`: short content (no toggle/fade), tall multiline content (`Show all (N lines)` -> `Show less`, `aria-expanded`, `aria-controls`), wrapped single-line layout overflow (`Show all` without `(1 lines)`), `Copy` while capped, error tone, `ReactNode` children with links, and custom `header` / `emptyFallback` slots.
  - `web/src/components/ToolArgumentsList.test.tsx`: scalar-only grid, mixed scalar + multi-line/long block partitioning, lexical ordering, nested JSON formatting, and transcript file-link grant preservation (`toolArgIndex`).
  - `web/src/components/History.test.tsx`: `SCN.01`, `SCN.02`, `SCN.04`, `SCN.06`, `SCN.07`, `SCN.08` (single-line name-only header on open, no duplicate flattened subject, fallback when `tool_args` is absent, framed `Result`/`Error` with file links and copy, unbounded `thinking`).
  - `web/src/components/TranscriptEntryBody.test.tsx` and `web/src/components/TranscriptView.test.tsx`: `SCN.03`, `SCN.04`, `SCN.06`, `SCN.07` (name-only open header in Transcript, no duplicate `.sf-tool-meta`, framed `SubagentCallBody` / `WorkflowCallBody` / `WaitDetails` / `WaitResultsList` outputs, preserved file links).
- **Visual verification:**
  - Build with `task build-web` and inspect real rendered views in Chromium in both dark and light themes at desktop and narrow viewports, verifying chevron/timestamp alignment across collapsed/expanded toggles, overflow fade contrast in light theme, scroll behavior, and Virtuoso height recalculation when clicking `Show all` / `Show less`.

## Performance and Resource Considerations

- **DOM and observer cost:** In `TranscriptView`, Ant Design `<Collapse destroyOnHidden>` unmounts collapsed tool bodies, so `ResizeObserver` runs only for expanded framed blocks. In `History`, `Virtuoso` mounts only visible rows in the viewport; closed `<details>` blocks remain `0x0` with idle observers until opened, and `ResizeObserver` fires once on open and on pane resize.
- **Improved scroll ergonomics:** Capping expanded tool inputs and outputs to `220px` substantially reduces layout height spikes in `Virtuoso` (`History`) and long `TranscriptView` sessions, avoiding huge multi-thousand-pixel DOM expansions when inspecting multiple verbose tool calls.

## Rollout and Data Migration

No database migrations, backend changes, or API contract changes are required. The change ships inside the embedded SPA bundle built via `task build-web` and applies immediately upon reload.

## Security Considerations

No impact on authentication, access control, trust boundaries, or secret handling:
- `FramedCodeBlock` renders `ReactNode` children directly without `dangerouslySetInnerHTML`, preserving existing `renderTextWithFileLinks` session-scoped file grant filtering.
- `CopyButton` reuses existing safe clipboard and manual-copy modal handling.
- Structured Subfleet call bodies retain existing omission of internal tokens and metadata (`orchestrator_token`, `run_id`, `revision`).

## Overengineering and Overspecification Considerations

- **Justified generalization (`FramedCodeBlock`):** Extracting `WaitResultCard`'s existing `.sf-block` implementation into a shared component avoids duplicating `ResizeObserver` overflow detection, ARIA toggle wiring, fade styling, and `CopyButton` layout across 6+ tool surfaces while eliminating drift between Main Chat Timeline and Subagent Transcript.
- **Deliberately omitted complexity:**
  - No syntax highlighting or language detection inside tool arguments/outputs (avoids bundle bloat and fragile heuristics for arbitrary stdout/logs).
  - No hardcoded provider/tool argument key lists for deciding block layout (pure content-shape threshold `\n` or length > `100` works across all native and MCP tools).
  - No configurable height-cap preferences or server-side truncation (full payloads stay intact for scrolling, `Show all`, and `Copy`).
- **Left to implementer judgment:** Exact `INLINE_ARG_MAX_LENGTH` tuning (around `80`–`120` chars), exact height cap (`220px`–`240px`, defaulting to `220px` to match existing `.sf-wait-result`), whether `History.tsx` skips mounting `FramedCodeBlock` observers inside closed `<details>` via lazy mount or relies on `ResizeObserver` firing on open, and exact CSS class naming for `.sf-tool-heading` and `.sf-args-blocks`.

## Open Questions

None.

## References

- [Problem Statement](problem.md) - observed header wrapping, duplication, and unbounded tool output issues
- [PRD](prd.md) - functional/non-functional requirements and critical scenarios
- [Glossary](terms.md) - feature-specific terminology
- [Interactive UI Mockup](mockup.html) - standalone dark/light conceptual mockup covering Main Chat and Subagent Transcript
- `web/src/components/WaitResultsList.tsx` - existing bounded `.sf-block` implementation to generalize
- `web/src/components/CopyButton.tsx` and `web/src/components/useCopyText.tsx` - existing clipboard copy and manual fallback dialog
- `web/src/components/ToolArgumentsList.tsx` - shared structured tool argument renderer
- `web/src/components/History.tsx` and `web/src/workbench.css` - Main Chat Timeline disclosure rows and tool body
- `web/src/components/TranscriptView.tsx`, `web/src/components/TranscriptEntryBody.tsx`, and `web/src/styles.css` - Subagent Transcript disclosure rows, tool body, and `.sf-block` styles
- `web/src/components/SubagentCallBody.tsx`, `web/src/components/WorkflowCallBody.tsx`, and `web/src/components/WaitDetails.tsx` - structured Subfleet tool output renderers
- `web/src/utils/format.ts` - `toolContext`, `toolDisplayName`, `buildEntryPreview`, and `singleLine`
- `docs/roadmap.md` (`RM19`, `RM21`, `RM22`, `RM23`) - related Web Workbench roadmap items
