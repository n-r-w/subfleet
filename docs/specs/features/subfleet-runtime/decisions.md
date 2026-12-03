# Runtime delivery decisions

## Configuration names at the file boundary

For initial load and reload, a role selects a configured backend instance by name. The loader maps the `type` field of that instance, not its name, to domain driver and profile values. The domain owns the typed values, not the YAML spelling. Saved runtime state does not pass through this mapping. This keeps changes in file vocabulary out of the domain without adding a package, interface or compatibility layer. The accepted configuration and public behavior are unchanged.

## MCP tool descriptions

Copy MCP tool and input-field descriptions verbatim from the TypeScript donor (`src/adapters/mcp/server.ts`), including for `send` and `stop` when implemented. This decision covers wording, not validation rules, output schemas or the Operator HTTP API.

## Discovery is not a launch

Discovery checks a configured CLI's version and, for Antigravity, whether `tmux` resolves to an executable on that backend's PATH. It does not open a socket or pane. A broken executable wrapper can pass lookup and fail later during launch; health is not proof of terminal readiness. The nesting limit applies to starting work, not listing available roles. There is no measured need for a separate concurrency limit on version probes for this local catalog.

## Log rotation

Use `log/slog` for structured records and `gopkg.in/natefinch/lumberjack.v2` for file rotation and archive retention. The size setting uses whole MiB; both the size and archive count must be positive so that zero cannot enable unlimited archive retention. Use the library's archive naming rather than reproducing a separate naming scheme.

## SQLite migrations

Use Goose as a Go library on the existing SQLite writer pool. The only schema history is Goose's own version table; the daemon compares its current version with the embedded migrations and never attempts a downgrade. Adding a numbered SQL file does not require adding a Go branch. There is no conversion path for unreleased development databases. Refusing a newer database preserves the schema, application data and Goose history. A database externally switched out of WAL mode can return to WAL when the connection opens, before the version check. Byte-for-byte preservation is not part of the refusal contract.

## Recovery before acknowledgment

A durable marker written before terminal input records uncertainty, not acceptance. A saved marker after restart rules out adoption of that turn: the daemon reports the failure and releases the owned resource without typing or replay. Previously committed turns are unaffected. When the backend acknowledges input, the actor records acceptance, saves the new observer checkpoint, and clears only the pending-input marker in the same transaction. After a restart, the observer continues from that checkpoint as described in the [technical solution](technical-solution.md#durable-state-and-recovery-frq02-frq03-frq04-scn02-scn04).

## Cleanup after configuration publication

A published candidate remains active even when obsolete managed files cannot be pruned. The reload success response includes the original cleanup warning; validation or materialization failure before publication remains a rejection. This gives the operator the active policy and the cause without a rollback mechanism.

## Wait queries in the local workload

A wait currently selects the requested IDs from an owner-scoped snapshot. A wakeup can therefore reread other sessions belonging to that owner. No measured latency problem or large-history target justifies a new query or notification index for this delivery. The wait deadline limits observation, not the backend's work.

## Interrupted requests during shutdown

If another process holds a SQLite write lock, shutdown can cancel the MCP response before the write returns. The client can observe a disconnect, not a JSON result. The daemon still drains admitted work before closing the database and never returns a token before commit. No additional response-delivery protocol or database-lock override is required for shutdown.

The MCP SDK handles incomplete HTTP bodies before JSON-RPC parsing. An isolated run on the supported SDK v1.9.0 returned HTTP 400 `failed to read body` for a stalled partial body, without the underlying timeout cause. Do not duplicate its HTTP parser to enrich that diagnostic. This does not relax the requirement to preserve original tool and storage errors.

No retention cap or automatic expiry for orchestrator identities is introduced without a demonstrated capacity problem; expiry would invalidate saved tokens. There is also no measured need for an additional timeout for abandoned transport sessions.

## YAML root sections

Keep extra top-level keys available for YAML anchors and merge helpers. This means a misspelling of the entire `server` section, unlike a misspelled field inside `server`, does not produce a validation error: an absent effective `server` selects the documented defaults. Do not start a smoke test with unverified effective port and state settings. A separate root-key allowlist or custom alias parser is not part of this delivery.
