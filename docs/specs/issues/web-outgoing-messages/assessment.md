# ISS.51: Assessment of outgoing messages in Subfleet Workbench

[Problem](problem.md) · [Approved decisions](prd.md#approved-scope-decisions) · [Technical solution](solution.md)

This assessment describes the behavior before implementation. The approved requirements take precedence over the alternatives discussed here.

Existing local `master` at `96d381a`, two commits ahead of `origin/master` (`c6f29af`). No diff baseline. Excludes the local roadmap edit. Reviewed the layered Go daemon, Operator contract and React Workbench for managed Send, Steer and Queue, including recovery. Paths and lines refer to that revision. The question is whether each accepted instruction can be accounted for once, without confusing admission, targeting, delivery or execution.

## Key definitions and abbreviations

- **Admission:** Subfleet has recorded an operation. Neither HTTP 202 nor a completed queue insertion means that a model received anything.
- **Claim:** a set of queue entries becomes the input of one ordinary attempt. Members retain their own identities. Preparation precedes `input_sent`, the durable boundary before a native write.
- **Steer:** guidance for one already running attempt. Native queue insertion and confirmed delivery to that attempt are different facts.
- **Snapshot and stream:** a task read supplies current state and a history window. Server-Sent Events (SSE) can add history before a refreshed snapshot arrives.

## Summary

Counts: **5 strongly recommended (1 rare condition), 2 recommended (1 rare condition), 0 optional, 1 limitation**. One of the five is already tracked as ISS.49.

- **FND.01–02, FND.06–07:** the writer already knows the instructions. The task read and browser do not jointly guarantee a continuous transition from the draft to pending state, history or recovery. A special case for Steer alone would leave other gaps.
- **FND.03–04:** a visible Steer action can actually submit Queue. Separately, the Antigravity profile can signal delivery without proof tied to the guidance.
- **FND.05:** one Steer and a settings change produced two native Codex requests in a controlled run. This is separate from showing two copies on screen. Prioritize this execution risk independently of the presentation work.

## Issues Overview

- 🔴 **Strongly recommended FND.01:** the first correction disappears during a long tool call, even on reload.
- 🔴 **Strongly recommended FND.02:** messages disappear while moving from Queue to execution. A fresh browser also cannot see a direct Send being prepared.
- 🔴 **Strongly recommended FND.03:** the next correction under the same Steer label can start later work instead of affecting the current reply.
- 🔴 **Strongly recommended FND.04:** Antigravity may report guidance as delivered while the original answer is still arriving. Known ISS.49.
- 🔴 **Strongly recommended FND.05 (rare condition):** changing next-turn settings while guidance awaits confirmation can send it again.
- 🟠 **Recommended FND.06:** the same message can be both in history and still shown as queued.
- 🟠 **Recommended FND.07 (rare condition):** Stop before dispatch can leave the original direct message inaccessible in the chat.

## Findings

### Strongly recommended

#### 🔴 FND.01: No pending representation for admitted guidance

- **Location:** `web/src/state/useWorkbench.ts:287–329,453`, `web/src/state/workbenchJournal.ts:103–111`, `web/src/components/task/TaskActivity.tsx:58–90`, `internal/controller/web/controls.go:54–68`, `internal/usecase/execution/chat_commands.go:175–195`, `internal/infra/driver/pi/submission/managed_steer.go:137–197`.
- **Issue:** admission clears the matching draft and ends HTTP blocking. The journal keeps polling, but the only provisional chat bubble selects direct Send. The history entry `turn_steered` correctly requires delivery evidence. The active action ID is available; Workbench does not use it to recover the pending body.
- **Impact:** the operator cannot check the text or attachments, and may resend. This does not establish a lost native message.
- **Case:** send a correction during a tool call. Pi reports queue insertion; consumption can wait until the tool finishes. The parent attempt is already acknowledged, which says nothing about the correction.
- **Evidence:** the real daemon returned `202 steer admitted` with the text. After the test peer acknowledged insertion, the task had an active operation but no guidance row. Chromium showed no correction after polling or reload. Releasing only the matching removal and user-message events made one row appear, before the tool or response ended. [Pending](evidence/pending.png), [reload](evidence/reloaded.png), [delivered](evidence/delivered.png). The original live incident was not instrumented.
- **Recommendation:** give one Workbench projection responsibility for the visible representation, separate from whether another HTTP request is allowed. Use the existing operation receipt and target; on reopen the active ID can locate the receipt. Hand off to history by operation identity, not text, elapsed time or the parent turn's state. Keep unsuccessful guidance reachable without labelling it delivered. A fresh reader after failure has no active ID; use bounded task recovery data if that reader must recover it.
- **Verification:** hold delivery through unrelated events and reconnect, then release, refuse, lose the session or end the turn first. Check each outcome with repeated identical content and image-only guidance. No automatic resend.

#### 🔴 FND.02: Preparation is durable but missing from task reads

- **Location:** `internal/domain/chat/controls.go:453–473`, `internal/usecase/execution/chat_commands.go:136–155`, `internal/repository/execution/chat.go:259–265,309–364,376–384`, `internal/repository/inspection/tasks.go:138–158`, `internal/repository/inspection/task_activity.go:151–180`, `api/operator/main.tsp:1428–1447,1496–1527`.
- **Issue:** claim removes pending entries. Subfleet persists the ordered members, but the chat snapshot does not expose preparing members and history only gets their content at `input_sent`. Direct Send can borrow its draft from the originating journal, not from an independent task read. A Queue receipt marks insertion complete, so its original local operation is no longer a bridge.
- **Impact:** even a perfectly fresh task read cannot explain which text is being sent. This is a read-contract gap, not just stale browser state.
- **Case:** complete a turn with pending work and hold Pi's next preflight. Alternatively submit a direct Send and open the same chat in another browser context during preparation.
- **Evidence:** Chromium showed the queue entry [before claim](evidence/delivered.png). With preflight held, the refreshed [chat](evidence/claimed.png) had an empty queue, sending progress and no second message. [After dispatch](evidence/dispatched.png) the message appeared once. For direct Send the originating context showed the body; a [fresh context](evidence/direct-fresh.png) showed only progress. Group membership was checked in source, not a multi-item browser run.
- **Recommendation:** expose current preparing members, in order, through the existing bounded task read using stored message identities, text and attachment references. Cover direct, automatic and resumed claims. Leave queued members editable only while genuinely pending. Do not write a fictitious `input_sent` at admission: it affects Stop, restart and safe return to the queue.
- **Verification:** hold preflight around a multi-member claim, including two identical texts. Refresh from a clean browser and resume after failure. Verify one representation per member, order and attachments on dispatch or return to the held queue.

#### 🔴 FND.03: The displayed action and submitted route disagree

- **Location:** `web/src/components/composer/Composer.tsx:96–115,222–232`, `internal/domain/chat/controls.go:294–300`, `docs/operation.md:414–415`. See also commit `a4124ea` and `docs/specs/issues/web-starting-composer-and-images/solution.md:127`.
- **Issue:** the label follows session support and preference; the actual request follows current availability and target. While another action is active the button remains Steer, but Enter or click selects Queue. This is an intentional stable-label fallback applied before admission, **not** a failed Steer converted by the daemon. It conflicts with the documented meaning of Steer.
- **Impact:** a correction can instead start a later turn, possibly grouped with other work. Repeating an apparently lost message can change its meaning.
- **Case:** submit another valid instruction while the first Steer is still pending. No manual Queue selection is necessary.
- **Evidence:** [Steer before Enter](evidence/before-second.png), [Queue after Enter](evidence/second.png), [later dispatch](evidence/dispatched.png). The first request had `kind=steer`; the second hit `/queue` and actually ran in a new turn.
- **Recommendation:** derive the label, Enter action and POST from one effective intent. Prefer preserving the chosen target and explicitly offering Queue when Steer is temporarily unavailable. Resolve the intentional fallback policy before changing it, see QST.01.
- **Verification:** cover supported-but-busy, preparing, unsupported and available states. Check clicks and Enter, including changes between pointer-down and activation. No rejected Steer should become an ordinary turn.

#### 🔴 FND.04: Delivery proof is weaker than the stated contract for Antigravity

- **Location:** `internal/usecase/execution/interfaces.go:37–41`, `internal/infra/driver/acp/submission/submission.go:353–379,399–429`, `internal/infra/driver/acp/updates/updates.go:359–363`, `internal/infra/driver/acp/protocol.go:523–525`, `docs/specs/issues/acp-antigravity-steering-delivery/problem.md:28–58`.
- **Issue:** the original prompt's clean end or a session-wide usage update can promote pending guidance and emit `SteeringDelivered`. Neither by itself identifies consumption of that correction.
- **Impact:** even perfect UI reconciliation can show a stronger result than the underlying evidence supports.
- **Case:** a concurrent Antigravity prompt is outstanding when the first request ends and original output continues. Generic ACP does not advertise Steer.
- **Evidence:** the current code still promotes on these boundaries. Recorded ISS.49 trials include nine original chunks after the original request ended. No new Antigravity calls were made; the observation does not establish that the correction was never processed.
- **Recommendation:** handle under existing ISS.49, not as a Pi or browser workaround. Require attributable evidence or retain uncertainty. Treat any reduction in advertised support as a separate product decision.
- **Verification:** replay the recorded frame order; original completion and usage alone must not establish delivery. Check output attribution and later rejection.

#### 🔴 FND.05: A pending action can be dispatched again (rare condition)

- **Location:** `internal/usecase/execution/chat.go:210–224`, `chat_actor.go:256–290,338–370` and `chat_commands.go:227–252` in that package; `internal/domain/chat/controls.go:316–329`; `internal/infra/driver/codex/submission/managed_steer.go:30–93`.
- **Issue:** a settings update wakes the actor. A driver may have returned success from its write while awaiting the event that proves delivery. The worker is free, but the action remains active. Dispatch treats that action as new work. Idempotency at HTTP admission does not protect this second internal call.
- **Impact:** a driver can submit the same guidance twice with distinct native identities or reject re-entry and incorrectly fail the original operation. Two requests are proven for Codex, not two model executions.
- **Case:** one Codex Steer; after its successful native response but before the matching user item, change next-turn model settings. The narrow timing window is required. Pi instead waits inside its submission call, so this is not the proposed cause of the original Pi symptom.
- **Evidence:** in an isolated daemon run, the peer returned the turn ID, withheld the user echo and signalled receipt via progress. After a successful settings POST it observed a second `turn/steer` for the same guidance and turn with a different client ID. No second user submission. ACP's pending guard rejects re-entry (`internal/infra/driver/acp/submission/managed.go:69–99`); that consequence is source-based only.
- **Recommendation:** make the existing execution owner distinguish an action needing its first dispatch from one awaiting proof. Do not let unrelated wakes replay it. Preserve legitimate next-turn settings and do not implement separate suppression in each driver or disable settings in Workbench.
- **Verification:** synchronize the peer at response-before-echo, change settings, observe the native write count through completion and verify exactly one delivery. Also test a wake buffered during the write and Stop before proof.

### Recommended

#### 🟠 FND.06: Independent updates can show two copies

- **Location:** `web/src/state/taskHistory.ts:108–132,290–332`, `web/src/state/useWebStream.ts:189–219`, `web/src/components/composer/Queue.tsx:249–263`, `web/src/components/task/TaskActivity.tsx:58–90`.
- **Issue:** history can advance while controls still hold the previous queue. Direct Send also uses a last-20-row `input_sent` test even though projection can fold it into `turn_accepted`.
- **Impact:** a dispatched item can still look pending and editable. This is a display duplicate, unlike FND.05.
- **Case:** SSE arrives normally while a task refresh is slow. No reordered stream is required.
- **Evidence:** delaying only browser task reads yielded [two visible copies](evidence/delayedRead.png) while the daemon had an empty queue. Releasing the read left one. Direct Send's analogous race is from source, not independently rendered.
- **Recommendation:** reuse the representation owner in FND.01 and existing message IDs, item keys and revisions. Reconcile both arrival orders, accounting for restored claims. Do not suppress matching text or assume the latest 20 rows cover an attempt.
- **Verification:** independently delay task reads, receipts and activity; assert one accessible representation per submitted identity throughout, including two intentionally identical messages.

#### 🟠 FND.07: Stop before dispatch removes direct-message recovery (rare condition)

- **Location:** `internal/usecase/execution/stop.go:340–364`, `internal/usecase/execution/chat_events.go:303–310`, `internal/repository/execution/receipts.go:154–158`, `internal/repository/execution/viewrow/receipt.go:12–22`, `web/src/state/useWorkbench.ts:290–316`.
- **Issue:** Stop in working/preparing can end the attempt before any prompt row. The terminal receipt is stopped/canceled, not failed. The receipt query and browser recovery path do not retain accessible direct input in that case.
- **Impact:** the operator cannot retrieve the original through the chat. This is not a claim that SQLite erased it.
- **Case:** submit direct Send on an open chat and stop it during slow preflight, before the write barrier. A preparing queued claim instead returns to the held queue.
- **Evidence:** the direct Send run showed text in the originating browser before Stop, no text on the stopped receipt and [no original after reload](evidence/direct-stopped.png).
- **Recommendation:** retain one recoverable canceled instruction where no historical input exists, using the existing member and recovery mechanisms. Never restore it over newer typing or replay automatically.
- **Verification:** Stop on each side of the write boundary, refresh and check original text/images, canceled status and no duplicate recovery entry.

### Optional

None.

## Limitations and rare risks

- `web/src/state/useReceiptPolling.ts:56–85`: a lost POST response during disconnection cannot immediately establish acceptance. Preserve uncertainty and reconcile by the original ID, not a second send.

## Assumptions

- Continuity means the operator can locate one truthful representation in the chat, not that the viewport must jump to the bottom. Deliberate withdrawal, dismissal and deletion are excluded.
- A fresh browser context has no submitting journal. Its behavior is distinguished from reloading the same tab. Test peers controlled event order, not real provider latency or occurrence rates.

## Decisions after assessment

- QST.01: Temporarily unavailable Steer is accepted for the current reply only. See [FRQ.04–05](prd.md#functional-requirements).
- QST.02: Accepted content is recoverable on another device. Unsent drafts stay local. See [FRQ.01 and FRQ.08.1](prd.md#functional-requirements).

## Outside the scope of the check

No additional unrelated defect confirmed. Delegated MCP sends, terminal-only profiles, standalone native commands, removed worktrees, visual polish and general code quality were not assessed. No real model, live account, private conversation or Antigravity credentials used. Provider/version permutations, abrupt daemon crash, network partition, grouped attachment rendering and the original incident timing were not reproduced.

## Next Steps

- Separate **executing once** (FND.05) and **truthful targeting/proof** (FND.03–04) from **showing once** (FND.01–02, FND.06–07). A new global message engine, broker, parallel client queue or early delivery event is not justified.
- Keep execution authoritative for admission, claims, dispatch and recovery; drivers supply provider evidence. Extend the existing bounded read model only where facts are missing. Let a single browser projection reconcile the journal, queue, current inputs and history. Preserve mode-specific actions and ordering.
- Use the held-boundary scenarios above as cross-layer acceptance checks, not just final-state assertions.

## References

- `docs/arch.md:5–10,35–44`, `internal/app/service.go:153–178,207–249`, `go list` import inspection: one shared execution service, separate read projections and transport adapters. The split between driver evidence and common execution is justified.
- `docs/specs/features/web-workbench/prd.md:39–49`, `solution.md:109–116`, `docs/specs/issues/web-cold-send-progress/problem.md`, `docs/specs/issues/pi-managed-steering/solution.md`: product behavior, earlier direct-send fix and Pi evidence boundary.
- `internal/usecase/execution/chat.go:283–389`, `chat_actor.go:394–415`, `chat_events.go:312–343`: startup can reopen eligible preparation, not blindly replay a dispatched input. Interrupted work is reconciled; unresolved guidance can become uncertain. Restart cannot create missing read projections. Source review, not a crash experiment.
- `internal/infra/driver/{pi/managed.go:29,codex/launch.go:119,acp/managed.go:46}`, `acp/{generic/profile.go:175–177,antigravity/profile.go:213–216}` under that driver tree: managed routes. Pi and Codex support targeted Steer, generic ACP does not; Antigravity ACP opts in. Terminal-only drivers are not managed Workbench routes.
- Verification used an isolated export of the revision, production Vite build, real HTTP, SQLite, SSE, a real daemon per scenario and Chromium at 1280×800. Only temporary test orchestration and scripted external peers were adapted. 56 frontend tests, 10 selected peer cases and the original Pi steering case passed. This was not a full suite run or a verification of the fix.
