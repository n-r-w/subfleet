# Web Workbench UI Guidelines

Conventions for designing, implementing, testing, building, and mocking Subfleet's Web Workbench (`web/`).

## Detailed UI Guidelines

Apply when designing or changing the corresponding UI surface:

- Buttons, asynchronous loading and continuation controls, headers, Top Bar, navigation transitions, overflow and row context menus, stream scroll controls, queue editing, and file/change trees: `docs/guidelines/ui-controls-and-navigation.md`
- Dates, times, durations, entity icons, lifecycle statuses, disclosure rows, entity cards, metadata strips, and horizontal truncation priority: `docs/guidelines/ui-time-and-metadata.md`

## Information Visibility and Error Messages

- Display only information that helps the user understand state or take action. Omit internal technical mechanics that the user cannot filter, search, or act on (for example, opaque internal identifiers such as workflow run IDs, optimistic-concurrency revision counters, or raw protocol wrappers) in both collapsed summaries and expanded detail views; keep them in durable storage, logs, and diagnostics instead.
- Preserve verbatim diagnostics originating from external tools, providers, remote services, or the OS (for example, CLI `stderr`, upstream HTTP responses, authentication refusals, or Git output) rather than replacing them with generic placeholders.
- Translate Subfleet's own runtime or transport error strings (for example, Go context deadline or cancellation errors, timeout-induced process kill signals, or internal RPC wrapper prefixes) into a plain statement of the failed action and condition (for example, `"Git fetch timed out after 30s"`), appending any captured external diagnostic when present while logging the raw error chain.

## Static Assets and Transfer Budgets

Bound initial network transfers for direct remote access over constrained links without a compressing reverse proxy:

- Serve pre-compressed static assets (`br`/`gzip`) via content negotiation.
- Group heavy stable third-party libraries into coarse vendor chunks in `web/vite.config.ts` separately from volatile application entry chunks so application edits preserve vendor cache hashes.
- Defer heavy views or dependencies not required for initial render or primary input (for example, embedded terminals or standalone preview panels) behind lazy loading with inline chunk-failure recovery (`ChunkErrorBoundary`).

## Build, Stack, and Verification

- Frontend stack: React 19, TypeScript, Ant Design, TanStack Query, Vite, Biome, and Vitest under `web/`.
- `internal/controller/web/dist/` is a gitignored build output embedded via `//go:embed dist`. Run `task build-web` after changing files under `web/` (it regenerates TypeScript API types, typechecks, rebuilds `dist/`, and enforces the startup bundle budget and lazy-load boundaries in `web/vite.config.ts`) or before direct `go build`/`go test` on a fresh checkout. `task lint`, `task test`, `task itest`, `task check`, and `task check-race` populate `dist/` only when it is missing; they do not rebuild an existing stale `dist/`.
- Run `task generate-web-api` after Operator OpenAPI changes when updating TypeScript API types alone, and run `npm --prefix web test` for frontend unit tests.

## Mockups

- Show every state in both dark and light themes, including in temporary mockups.
- Open interactive mockups in dark mode regardless of the device theme and let reviewers switch themes without changing the selected state; present dark mode first in static previews.
- Include desktop (`>= 920px`), narrow (`< 920px`, overlay sidebars), and mobile (`390px` or `320px`) viewport checks for every responsive Workbench mockup, and visually inspect each state across themes and viewports before presenting.
