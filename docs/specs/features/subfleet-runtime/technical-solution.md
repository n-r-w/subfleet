# Technical solution: local Subfleet runtime

## Problem statement

See the [problem statement](problem.md), [requirements and critical scenarios](requirements.md), and [delivery boundary](target-picture.md). The [architecture](../../../arch.md) defines the permanent package and protocol contracts. This document maps those contracts to this delivery.

## Proposed solution

### Delegation and turns (FRQ.01, FRQ.02; SCN.01, SCN.02)

The durable units are the orchestrator, its sessions and their numbered turns. A bearer token resolves to one orchestrator through its persisted verifier; the pair of orchestrator ID and local session ID resolves to one global session. The caller bound to the MCP connection determines discovery and launch policy, not ownership. The stdio bridge forwards to the same loopback MCP handler as direct clients. Concurrent forwarding keeps a wait from blocking a cancellation. A successful start or send reports acceptance rather than waiting for the answer. Wait observes committed results; its timeout never cancels the turn.

The catalog selects the launch configuration from one active snapshot. A session retains the selected settings, backend conversation identity and handler binding. The session actor serializes state transitions; its command worker performs blocking driver operations. The actor accepts events only for the active handle generation. A driver waits for a successful commit before it performs an external action that depends on that change. A known refusal is distinct from an ambiguous submission: neither prompts an automatic replay. On explicit stop the actor records any drained events and retains a prior settled result rather than overwriting it as stopped.

Each driver interprets the actual backend acknowledgment. Pi correlates the command reply and uses `agent_settled` for completion. Codex validates the turn ID from `turn/start` or `turn/steer` and waits for `turn/completed` for the same thread and turn; a progress notification is not a result. Antigravity needs both its terminal and native conversation state: paste is not acceptance, and an idle prompt alone is not a completed answer. Its tmux profile recognizes explicit transcript input and reads conversation status and transcript progress from the saved checkpoint. Before paste the actor persists the pending submission with its attempted turn identity. This is not acceptance. Once the driver observes the explicit input acknowledgment, the actor commits turn acceptance, its checkpoint and the cleared pending marker atomically. Only the tmux driver owns cleanup of the pane and its process group. Protocol errors retain the original cause and whether submission may have occurred.

### Durable state and recovery (FRQ.02, FRQ.03, FRQ.04; SCN.02, SCN.04)

SQLite transactions commit turn results, session transitions and history at the same boundary. Immutable launch settings stay separate from the current handle binding and driver checkpoint. A session storage failure detaches its handle and reports the cause through the manager's live state, including to operator reads, instead of continuing irreversible input. Restoration validates saved driver data as saved, not as fresh YAML configuration. A surviving, identified tmux pane is observed using its saved binding and the checkpoint of the accepted turn. If the pending marker survived the crash, the attempted submission is reported as failed with uncertain delivery, independently of any earlier settled result. The driver releases the pane without typing into it, even if its conversation ID is known. A pending turn that cannot be observed is failed explicitly. Only an explicit follow-up can relaunch a resumable conversation; that launch probes the installed CLI again.

### Observation and configuration (FRQ.04, FRQ.05; SCN.03)

The operator use case queries committed sessions and history and merges active state from the session manager. Filtering by physical worktree roots and caller precedes the inactive-session window and limit. A snapshot has a fixed upper event sequence. A live reader replays committed events and follows later ones; notifications are wakeups to read, not a second event store. It rechecks visibility after policy changes. Short database reads and network writes outside the actor let a slow monitor lag without blocking backend progress. The Bubble Tea client gets JSON summaries and one selected history stream from the versioned Operator API; it never opens daemon storage.

Initial load and reload use the same configuration loader. A role references a configured instance by its key under `backends`; the loader translates that instance's `type` into typed driver and profile values. The name is not a driver selector. Saved-state validation uses persisted runtime identities directly. A reload validates the entire candidate and materializes its managed definitions before publishing it. Publication makes that configuration active. If pruning fails afterwards, the daemon returns an applied reload with the full cleanup warning in the success response and logs that warning; it neither rejects nor rolls back the configuration. A launch under selection and a reference sweep cannot race to prune a needed definition. Changed policy applies to the bound caller without silently choosing another caller. Existing sessions retain their settings; startup-only settings retain their active values. Shutdown closes admission before draining clients, finishing admitted reloads and releasing session resources. The database and log stay open until that work has ended.

### Personal installation (NRQ.01; SCN.05)

The same executable dispatches serve, stdio and watch. Only serve owns writable daemon state. The listener binds to loopback; the token is not an operator login. No component rewrites arbitrary user session text. The architecture's explicit omissions of credentials and raw pane snapshots from designated output channels do not change the stored prompt, response or original error text. Test installations own their endpoint, state, managed files, native CLI directories and tmux socket. Selecting another daemon port alone does not isolate native CLI state.

## Overengineering and overspecification considerations

Use the existing architecture decisions for the session worker, SQLite pools and split streaming controller. Each addresses a specific conflict: waiting on a commit during driver I/O, reading history during a write, or streaming without buffering a response. Do not introduce a broker, a driver registry framework, a second state journal or a user authentication service. Internal batching, buffer sizes and terminal layout remain implementation details. Local files, subprocesses and a long-lived daemon are intentional constraints of this personal tool, not a stateless hosted service deployment.

## Open questions

None that change the design. SDK session binding, SQLite connection settings and actual CLI compatibility require executable checks. The acceptance report must distinguish real CLI and platform evidence from simulations. In particular, do not claim a native Antigravity run is isolated merely because the observer reads a temporary data directory.
