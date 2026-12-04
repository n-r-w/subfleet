# Requirements: local Subfleet runtime

## Definitions and context

See the [glossary](../../../terms.md) and [problem statement](problem.md). The [target picture](target-picture.md) sets the scope, exclusions and verification boundary. The goal is to delegate work and inspect its progress using the Go edition, without involving the existing daemon.

A checked box records agreement on a requirement, not implementation status or a test pass. See the [delivery units](plan.md#plan-units) for implementation and the [final runtime evidence](plan.md#final-runtime-evidence) for verification.

## Functional requirements

- [x] FRQ.01: A host agent can connect through local MCP HTTP or stdio, initialize its own orchestrator, discover available subagents allowed by its caller policy, and start work in the selected working directory using Pi RPC stdio, Codex app-server stdio, or Antigravity through tmux. Both transports require a valid orchestrator token for every tool except `init` and enforce the same caller policy and nesting limit.
  - Origin: PRM.01; target scenario 1 and the architecture's MCP contract.
  - Goal: Start the intended subagent with its configured role and get a session ID without waiting for the answer.
  - Feasibility: Confirmed. The reference clients and backend protocols support these operations.
- [x] FRQ.02: With its original token, an orchestrator can send follow-ups, query status, wait for results or stop a session by its own local ID, including after reconnecting. Identical local IDs under other orchestrators never redirect a command. Waiting can time out without stopping work. The [MCP result](../../../mcp-contract.md) distinguishes completion, failure and stop and preserves the subagent's answer. The operator can inspect the original failure cause. Uncertain submission must not cause automatic prompt replay.
  - Origin: PRM.01; target scenarios 1 and 3.
  - Goal: Collect the correct result and continue or stop the intended conversation.
  - Feasibility: Confirmed. All three protocols identify conversations and expose turn outcomes.
- [x] FRQ.03: After daemon restart, committed results and history remain readable. A surviving backend is observed without resubmission if the daemon can identify the accepted turn. If submission remained uncertain, the daemon neither replays the prompt nor claims the turn was accepted; it reports the uncertainty as a failure. Explicit continuation of a resumable session uses its saved conversation and launch settings.
  - Origin: PRM.01, PRM.02; target scenario 3.
  - Goal: Keep completed work and give a definite account of interrupted work.
  - Feasibility: Confirmed. The reference distinguishes observation of an existing tmux session from continuation by backend conversation ID.
- [x] FRQ.04: The local operator can check daemon and agent health, list sessions and read their recorded and live events. The terminal monitor shows work for the current project and its Git worktrees. It distinguishes orchestrators, shows new events for the selected session in order, and respects caller visibility when a caller is selected. A developer can read and navigate the list and formatted history in wide and narrow terminals with the [donor's screen and controls](decisions.md#watch-screen-and-controls).
  - Origin: PRM.02; target scenario 2 and the Operator contract.
  - Goal: Inspect the relevant work without opening the database or backend terminal.
  - Feasibility: Confirmed. The recorded session identity, project path and ordered events supply the displayed information.
- [x] FRQ.05: A valid reload updates discovery, caller policy and settings for new launches without restarting the daemon. Open history readers respond to visibility changes; existing sessions retain their launch settings. A rejected candidate returns the original error and leaves the active configuration in effect. If cleanup fails after a valid candidate becomes active, the operator sees that the reload applied and receives the cleanup error. Removal of a bound caller never grants that connection the default caller's permissions.
  - Origin: PRM.01, PRM.02; target scenario 2.
  - Goal: Change which work can be launched or inspected without interrupting unrelated work.
  - Feasibility: Confirmed. Each reload can be validated independently of the active configuration.

## Non-functional requirements

- [x] NRQ.01: One Go binary supplies all three local modes on Linux and macOS. The daemon listens only on loopback, without a human sign-in. Session text and errors are not subject to general-purpose redaction. Working on or checking this edition must not stop or change the running TypeScript daemon or its resources.
  - Origin: PRM.01, PRM.02; target boundaries.
  - Goal: Operate a personal tool alongside the existing installation.
  - Feasibility: Confirmed for separate daemon resources. A native CLI run whose own resources cannot be isolated is reported as unverified, as specified in the target picture.

## Justification of requirements

| What does not work now | Requirements that fix it |
|---|---|
| PRM.01: No Go daemon accepts a delegation or returns its outcome. | FRQ.01 (both transports and all three backends), FRQ.02 (owner-scoped commands and results), FRQ.03 (restart), FRQ.05 (launch policy), NRQ.01 (local operation on both platforms). |
| PRM.02: No Go monitor can inspect work in the project. | FRQ.03 (committed history), FRQ.04 (snapshot, live inspection and watch), FRQ.05 (visibility on reload), NRQ.01 (local operation on both platforms). |

Sufficiency: Both affected scenarios have a usable local entry point and an observable result. Necessity: Each requirement and its variants serve at least one of the two scenarios.

## Critical scenarios

- SCN.01: Delegate and continue an identified conversation.
  - Requirements: FRQ.01 (HTTP and stdio, Pi, Codex and Antigravity), FRQ.02 (owner-local IDs, status, wait and follow-up).
  - Level: external.
  - Area: Host agents, daemon, backend CLIs.
  - Flow: Two orchestrators start work under the same caller in the selected directory. Each can wait for and continue only its own conversation, even with identical local session numbers or after reconnecting. Over either transport, missing and invalid tokens fail on every non-init tool, including discovery. Authorized discovery lists available permitted roles; disallowed roles and excess nesting cannot start work. Pi and Codex launch over their respective stdio protocols without tmux; Antigravity launches in a dedicated tmux session. A follow-up receives a response in the original conversation.
- SCN.02: Distinguish waiting, stopping and failure.
  - Requirements: FRQ.02 (timeout, stop, failures and ambiguous input), NRQ.01 (session content).
  - Level: external.
  - Area: Host agent, daemon, each backend CLI.
  - Flow: A wait times out while the backend is busy; the host can still inspect or stop the work. A stopped turn has a different result from one that fails. On backend failure the host sees that the task failed; the operator can inspect the original cause, including punctuation and multiline details. If submission may already have succeeded, the daemon does not send the prompt again.
- SCN.03: Follow project activity and change caller policy.
  - Requirements: FRQ.04 (health, listing, snapshot, live events and project watch), FRQ.05 (publication, reader visibility, invalid reload and saved settings).
  - Level: external.
  - Area: Developer terminal, Operator API, daemon, MCP client.
  - Flow: The developer checks health and agent availability, opens the monitor in a project and follows recorded and new events for its worktrees without seeing unrelated projects. With the keyboard or mouse, the developer selects a session and expands a tool call. New events leave an older passage in view until the developer returns to the bottom and follows live output again. An invalid reload reports why it failed without changing the catalog. A valid policy change updates discovery and a previously open history reader loses visibility when appropriate. Removing a bound caller denies discovery and launch on existing HTTP and stdio connections, even when the default caller is permissive. Two configured instances of the same backend type retain distinct launch options. New launches use the changed settings; an existing conversation retains its original ones even if a backend instance is renamed. If obsolete managed files cannot be pruned after publication, the response confirms the new configuration is active and includes the original cleanup error.
- SCN.04: Recover after daemon interruption.
  - Requirements: FRQ.02 (reconnection), FRQ.03 (surviving, unrecoverable and already settled work), FRQ.04 (recorded history).
  - Level: external.
  - Area: Restarted daemon, backend processes, host and operator clients.
  - Flow: After abrupt daemon exit, the original token still identifies committed answers and ordered events. A surviving tmux conversation with a committed acknowledgment for its active turn completes without a second prompt. If the pane survives but input remained pending when the daemon exited, the operator sees an explicit submission failure and no input is typed again. A previously active turn that cannot otherwise be recovered also reports failure. A later explicit follow-up uses the saved conversation if it can be resumed.
- SCN.05: Run the Go edition independently.
  - Requirements: NRQ.01 (Linux and macOS, one binary, loopback only, no user sign-in, coexistence).
  - Level: external.
  - Area: CLI processes, local network and test-owned directories and processes.
  - Flow: A developer starts an isolated Go daemon and uses the same binary for MCP and watch without a user login. The service is not bound to an external interface. Starting and stopping this installation leaves the existing TypeScript listener, processes, tmux sessions and files alone. Results identify the platforms and real backends actually exercised.

## Open questions

None about required behavior.
