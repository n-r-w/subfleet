# Test scenarios for RM12 Web Workbench

[Requirements](prd.md) · [Terminology](terms.md) · [Conceptual mockup](mockup.html)

Each heading identifies the primary requirement. Related IDs identify additional coverage. The examples describe observable outcomes, not required wording. Use the running product, not the mockup, for acceptance. Use controlled assistants for repeatable waits, failures and capability changes. Check what the assistant receives as well as what the browser shows. Repeat common actions across supported integrations; do not assume capability support from an assistant's name.

## FRQ.03.1: Choose an orchestrator by configured name

Also covers FRQ.01, FRQ.02, FRQ.10 and FRQ.19.

### Scenario

**Actor:** Operator.

**Pre-conditions:** Two configurations use one CLI. Two other assistants use the same protocol. Their available models, thinking levels, commands, image and steering support differ.

**Triggers:** Reload configuration, launch chats concurrently, switch between them while capabilities are being reported, then change settings during a reply.

**Shall:**
- Show the configured choices separately. Never manufacture a protocol choice, merge configurations or transfer options between chats. Keep common controls in the same relative order. Omit unknown or unsupported functions. Disable supported actions blocked by current state.
- Show the effective settings and distinguish pending changes from them. Apply a confirmed change to the next turn only. On rejection explain why and retain the actual setting.

### How to test

- Start with no launch choices. Add the four configurations and reload. Compare the picker, sidebar and headers. Delay one capability report until another chat has focus. Accept one setting change and reject another. Compare the current and subsequent replies' settings with the assistant's observations.

### Examples

`Review` and `Build` use the same CLI. `North` and `South` both use ACP. All four run independently. `South` lacks images; its composer contains neither an image control nor a list of unsupported features.

## FRQ.03: Launch the intended task or report why it could not start

Also covers FRQ.04, NRQ.02 and NRQ.04.

### Scenario

**Actor:** Operator starting from an empty Workbench or an existing chat.

**Pre-conditions:** The host has directories under the operator's home directory, with or without previously used workspaces. A permitted workflow delegates its first task.

**Triggers:** Open `New chat` from an empty Workbench (and again from an existing chat), browse host directories (and test manual path entry), select an orchestrator and optional workflow, and click `Start chat` once. Repeat with a missing directory, unavailable assistant and a workflow that fails to start.

**Shall:**
- Allow browsing host directories even with zero previous chats (starting at host home, with optional hidden-folder display and manual path entry). Launch in one `Start chat` click without a mandatory separate workspace-review click. Apply the selected workflow before task execution and reset workflow selection on Cancel. Allow permitted delegation and clarification through chat without a separate CLI setup or approval screen.
- During startup show a clear startup status and `Cancel` (not `Stop`) without raw `launch bound` rows. On failure show one status in the header, replace `Stop` with `Retry launch` in the header lifecycle slot (when no active descendants remain), explain the failure once with expandable technical details, preserve the draft and correct choices, highlight the affected field or action in red, and do not silently substitute another workspace, assistant or free-form execution.

### How to test

- Start from a fresh state directory with zero historical workspaces, browse folders to a target directory, and launch in one click; repeat with a typed custom path. Observe startup and the first delegated task. Make each failure occur separately, work in another chat while launch is pending, then correct the problem and retry.

### Examples

The selected checkout disappears. The operator fixes the path without retyping the prompt. A rejected initial review workflow produces no unreviewed task execution.

## FRQ.05: Follow live work and inspect evidence

Also covers FRQ.16, FRQ.16.5 and NRQ.02.

### Scenario

**Actor:** Operator reading an active conversation.

**Pre-conditions:** The assistant produces several partial outputs, tool activity and a formatted reply with a file link.

**Triggers:** Submit a message, expand an action, scroll up, open the file, return to the conversation and observe the outcome.

**Shall:**
- Show the accepted instruction, incremental output, activity and outcome in order. Keep the distinction between an unfinished reply and the final result. Follow the end when appropriate without moving someone reading earlier content.
- Render the reply and file safely. Preserve the draft and reading position. Remain responsive to typing and navigation.

### How to test

- Pause between outputs, inspect the intermediate state and then complete. Repeat with failure and manual interruption after partial output. Include markup that would execute a script if treated as trusted page content.

### Examples

An assistant emits a draft report and then fails. The draft remains readable, no embedded script executes and the task is not marked completed.

## FRQ.05.1: Copy one message without losing the reading position

### Scenario

**Actor:** Operator reading a chat or a subagent session.

**Pre-conditions:** A reply contains a Markdown link and indented code. The history includes operator messages with and without text, attachments and activity events. A draft is open while work continues.

**Triggers:** Hover over a message or focus its copy action with the keyboard. Copy it, then paste into a plain text editor. Repeat on a touchscreen.

**Shall:**
- Reveal the action at the upper right in the existing timestamp area without reserving extra space, rewrapping or covering text. Keep it visible on touchscreens. Allow ordinary text selection and omit the action for image-only messages.
- Copy the original text of just that message, including formatting, line breaks and indentation. Exclude timestamps, statuses, adjacent activity and attachments. Briefly confirm success on the message.
- If automatic copying fails, offer the exact text already selected for manual copying. Preserve the draft, reading position and ongoing work in either case.

### How to test

- Compare pasted text with the original operator and assistant messages in both views. Check line wrapping before and during hover, move the pointer to the button and activate it. Repeat using the keyboard and touch.
- Repeat over the LAN with automatic copying unavailable. Copy the selection manually, dismiss the prompt and check the pasted text and the original conversation.

### Examples

A rendered link labeled `report` pastes as `[report](report.md)`, with no timestamp or tool output.

## FRQ.06: Return to the same conversation and delegated work

Also covers FRQ.04 and FRQ.19.

### Scenario

**Actor:** Operator returning after leaving the browser.

**Pre-conditions:** A chat has a workflow, a working subagent and pending messages. An unrelated chat has its own delegation.

**Triggers:** Close all browser tabs, let work progress, reopen the chat, then continue after context reduction or assistant resumption.

**Shall:**
- Recover the conversation, workflow stage, delegation tree and current queue without stopping or repeating work on tab closure. Continue the same owned sessions without exposing the unrelated chat's work to the assistant.
- If continuation is impossible, retain inspectable history, results and files and explain the need for a fresh chat. Do not silently start one.

### How to test

- Observe progress with the browser closed. Ask the returning assistant to follow up with the original subagent. Repeat after loss of the assistant's ability to resume.

### Examples

A review finishes while the browser is closed. Returning shows its result once. A follow-up reaches the original reviewer rather than creating a second review.

## FRQ.07: Deliver queued messages in order and respect a pause

Also covers FRQ.07.2 and FRQ.09.

### Scenario

**Actor:** Operator writing while a reply is running.

**Pre-conditions:** The current reply can be held, completed, failed or stopped independently.

**Triggers:** Queue several messages, edit one, remove another and settle the active reply. During a pause, send a direct correction and later resume the queue.

**Shall:**
- Show pending items separately from accepted work. Preserve order and allow one active turn at a time. Editing keeps the rest visible; Escape cancels the edit, Shift+Enter adds a line and Enter saves it.
- Normal completion advances an unpaused queue. Failure, interruption or stop holds remaining items. A direct Send while paused runs immediately without lifting the pause. Resume starts with the oldest retained item. Removing the last item clears the pause.

### How to test

- Compare the order in the browser with the instructions actually received. Repeat with a rejected submission and verify that it is not shown as accepted. Append while paused during the corrective reply.

### Examples

While `A` runs, queue `B`, `C`, `D`, edit `B` to `B2` and remove `C`. Stop `A`, send `Fix`, queue `E`. After `Fix` finishes nothing else starts until Resume. The subsequent order is `B2`, `D`, `E`.

## FRQ.08: Steer only the current reply

Also covers FRQ.01, FRQ.02 and FRQ.07.1.

### Scenario

**Actor:** Operator correcting work in progress.

**Pre-conditions:** One chat supports steering and another does not.

**Triggers:** Start a reply, submit guidance, then repeat with rejection or with completion just before delivery.

**Shall:**
- When idle, offer `Send`. While working, show one trailing submission button (`Queue` by default, or `Steer` when chosen in the header settings menu and supported by the active session, automatically falling back to `Queue` when steering is unsupported). Indicate the Enter action on that button. A state change does not put `Stop` under the pointer or silently convert a failed Steer into Queue.
- Apply successful guidance to the current reply. If it cannot be delivered, report that fact, preserve the text and do not start or queue another turn.

### How to test

- Observe the recipient and active task at delivery in `Queue` mode, switch the header setting to `Steer` and repeat. Switch to the non-steering chat and verify the button stays `Queue`. Test a late Steer when the turn finishes first.

### Examples

`Ignore generated files` reaches the current review via Steer. With Queue it waits for a new turn. A late Steer does neither.

## FRQ.13: Keep images attached to the right instruction

Also covers FRQ.07 and FRQ.16.

### Scenario

**Actor:** Operator adding an image to a prompt or follow-up.

**Pre-conditions:** A chat accepts images. A second chat has a separate draft.

**Triggers:** Attach or paste an image, queue the message, pause work, edit the text and resume. Repeat with removal and rejection of the image.

**Shall:**
- Preview the correct image, preserve it across edits and pauses, and show it with the accepted message after reopening. Do not transfer it to another chat or silently send text alone after rejection.
- Allow explicit image removal. An empty result requires content or removal of the queued item.

### How to test

- Use distinct screenshots in two chats. Compare submitted content, queue edits, recipient observations and reopened history. Reject an attachment before submission.

### Examples

Editing `Review the screenshot` to `Check the totals` retains the screenshot. Removing the only image from an otherwise empty item cannot submit an empty message.

## FRQ.11: Select commands without accidental submission

Also covers FRQ.07.1, FRQ.11.1 and FRQ.12.

### Scenario

**Actor:** Operator using keyboard or toolbar suggestions.

**Pre-conditions:** A managed chat has an image draft, an active workflow and additional assistant commands, including a name conflicting with a Subfleet command.

**Triggers:** Open suggestions from the toolbar or type a trigger. Filter, navigate with arrows and select with Enter. Submit a local command while busy or idle.

**Shall:**
- Insert the trigger at the caret and keep input focus. Selection fills the draft without executing it. Distinguish command sources and retain Subfleet semantics for reserved names.
- Never enqueue a local command or send its draft image. New chat opens in the current workspace. Stop uses the header's availability rule, showing `Stop` for a leaf and `Review stop…` when active descendants require confirmation. Workflow selection is disabled while working. When idle, permit only allowed choices and confirm replacement.

### How to test

- Try each command with and without an image. Cancel each dialog, then complete each action separately. Verify workflow ownership and that the image stays in the source draft. Repeat Stop when only descendants remain active.

### Examples

`+` then Commands then `ne` filters `/ne`. Enter selects `/new`. Submitting opens New chat, not Queue. Cancelling workflow replacement leaves the original workflow intact.

## FRQ.16.1: Distinguish historical actions, current sessions and waits

Also covers FRQ.05, FRQ.16 and FRQ.16.2.

### Scenario

**Actor:** Operator supervising concurrent and repeated delegation.

**Pre-conditions:** The orchestrator uses multiple agents, including two with the same role and a nested delegation.

**Triggers:** Complete one request, send another to the same session, wait for a subset, return a partial result and let another wait expire.

**Shall:**
- Show each action once in chronological context with links to the right sessions. Preserve previous replies and outcomes. Do not infer a wait from running work or a failure from an expired wait.
- List each current session once, including its role, state, elapsed time and worktree. Keep the list scrollable and the composer height independent of fleet size. Distinguish the wait targets from all active descendants.

### How to test

- Compare the action history, activity list and selected session after each event. Inspect a compact entry's status, text and time. Repeat with ten live agents.

### Examples

Eight direct sessions and two nested sessions are active. A wait for the eight expires. Ten sessions are still working. A coder's completed first request remains completed while its second request runs.

## FRQ.09: Stop a managed chat and its active descendants

Also covers FRQ.07, FRQ.11 and NRQ.04.

### Scenario

**Actor:** Operator halting an entire task.

**Pre-conditions:** The chat owns nested work, a starting agent, an already completed agent and a queue. Another chat is working independently.

**Triggers:** Request Stop from the chat header, cancel once and then confirm. Repeat through `/stop` and with a descendant that cannot stop immediately.

**Shall:**
- Keep the header lifecycle slot away from submission controls: `Cancel` during pre-input startup, `Stop` while stoppable work exists, and `Retry launch` / `Resume chat` on recoverable failure when no active descendants remain. Identify the target and active descendant count before cascading. Cancellation changes nothing.
- Distinguish stopping from stopped. Stop the selected chat and its active descendants, including work starting during the request. Preserve prior and concurrent completions. Identify any work that could not be stopped. Leave unrelated work untouched and queued messages paused.

### How to test

- Hold a descendant in startup and another in active work. Allow a third to finish during cancellation. Compare actual activity and reported outcomes. Check for retries and queue dispatch after the stop.

### Examples

A chat with ten active descendants needs confirmation. One finishes before interruption. Its success is retained, no task is restarted and the other chat keeps running.

## FRQ.17: Stop only a delegated branch

Also covers FRQ.09 and FRQ.16.2.

### Scenario

**Actor:** Operator intervening in one branch while its parent is waiting.

**Pre-conditions:** One delegated session has children, a sibling is active and the parent can ask for results.

**Triggers:** Open the session from a historical action or Activity. Stop the current branch from its header. Repeat on a leaf and compare with a parent-requested stop.

**Shall:**
- Confirm the affected descendants for a branch. Do not offer a historical stop action. Stop only the selected branch, not its parent or siblings.
- Distinguish the operator's decision from failure or parent cancellation in both the user view and the parent's wait and status results. Do not automatically retry the stopped work.

### How to test

- Observe the parent's wait result and a subsequent status query. Check the completed history and remaining active set. Close the session without stopping it in a separate run.

### Examples

Stopping a lead and two testers out of ten active sessions leaves seven active. Closing the lead's window with × leaves all ten active.

## FRQ.14: Find a chat and notice background outcomes

Also covers FRQ.14.1 and FRQ.16.

### Scenario

**Actor:** Operator moving among projects, managed chats and external activity.

**Pre-conditions:** Several workspaces have similarly named tasks and different statuses.

**Triggers:** Rename a chat, change groupings, search, combine filters and hide the list. Let background chats complete, fail or time out while drafting.

**Shall:**
- Start with a readable title derived from the first instruction. Preserve renames, draft isolation and the selected chat. Show status, last activity, active count, workflow stage and available workspace information in the relevant views.
- List each project once in project grouping. Distinguish an empty installation from no matches. Indicate applied filters and support reset. Surface background outcomes without stealing focus. Separate failed work from finished work; a wait timeout alone is not failure.

### How to test

- Compare chronological, activity and project groupings. Combine project, external visibility and active-workflow filters. Check the closed-list indicator, then inspect the affected chats individually.

### Examples

While drafting in `Store`, a `Ledger` check fails. The chat-list control marks unseen activity; opening the failed chat clears its marker without clearing other unseen outcomes.

## FRQ.15: Observe an external workflow before delegation

Also covers FRQ.19.

### Scenario

**Actor:** Operator observing work begun in an external client.

**Pre-conditions:** An external orchestrator reports a standalone workflow with no delegated session yet.

**Triggers:** Advance the workflow, delegate a task, settle it and finish the workflow. Hide the inspector and revisit the task after the client exits.

**Shall:**
- Show known origin, workflow history, current stage, outcome and delegated work as they become available. Do not infer client state from delegation count.
- Keep the view read-only, including delegated sessions. Do not expose a private conversation or allow sending, steering or stopping work through this view.

### How to test

- Compare browser activity with the external client's reported actions before and after the first delegation. Inspect the saved result and linked files with no running process.

### Examples

An external planning workflow is visible during requirements gathering with zero subagents. Finishing the only subagent does not mark the workflow completed.

## FRQ.18: Review the correct checkout

Also covers FRQ.12, FRQ.16 and NRQ.02.

### Scenario

**Actor:** Operator mentioning a file and reviewing changes across checkouts.

**Pre-conditions:** Two worktrees share a repository and contain different edits to the same relative path. One subagent shares the main checkout and another uses the second. A separate workspace is not a repository.

**Triggers:** Type a file mention, inspect Changes in each context and open a diff. Repeat with clean, unreadable, unknown and non-Git locations and with Git unavailable.

**Shall:**
- Suggest files from the selected workspace only, honor ignore rules and support non-Git directories. Insert the path without submitting the message.
- Identify the actual path and branch, distinguish shared worktrees from separate ones and avoid claims of authorship. Show compact folder groups, file counts, status, available line totals and readable diffs. Distinguish unsupported previews and unavailable data from an empty change set. Do not alter the worktrees.

### How to test

- Use staged, unstaged, untracked, ignored and binary files. Compare displayed content with each checkout independently. Switch chats while a search or diff is still loading.

### Examples

`invoice.ts` has different edits on `main` and `fix/tax`. Each view opens its own edit. A file unique to `fix/tax` never appears in `main` suggestions. A non-Git folder offers file mentions without claiming a clean checkout.

## FRQ.16.3: Predictable independent panel visibility

Also covers NRQ.03 and NRQ.04.

### Scenario

**Actor:** Operator using the same workspace at different window widths.

**Pre-conditions:** Both side panels are open on desktop.

**Triggers:** Toggle left (`Chats`) and right (`Activity` / `Changes`) panels from their respective top-bar corners, reload, narrow the window to single-column and mobile widths, open/close overlays via toggle, `×`, backdrop and `Escape`, and press browser `Back` after closing the right panel.

**Shall:**
- Show familiar directional sidebar toggles in the left and right corners of the top bar with clear open/closed state and no separate `Pin` controls. Persist desktop open/closed state per panel across tasks and reloads. Do not reserve space for hidden panels.
- Closing one panel must never automatically open the opposite panel. Browser `Back` navigation must never reopen an explicitly closed panel or block docking when space returns. Preserve compact controls, accessible names, theme choices and a single composer toolbar. Keep all views reachable on narrow screens.

### How to test

- Test toggles at wide, medium and narrow widths. Close the visible panel at medium width and verify the opposite panel stays closed. Open Changes in narrow overlay, close it, press `Back` and widen to desktop, verifying it stays closed and can reopen cleanly. Close the inspector while a review remains open.

### Examples

- At wide width, clicking the left sidebar toggle hides `Chats` without affecting `Activity`/`Changes`. At narrow width, closing `Changes` and pressing `Back` does not bring `Changes` back onto the screen. Closing the right inspector does not close an open diff.

## FRQ.16.4: Navigate through a review without replaying work

Also covers FRQ.16.5 and FRQ.16.

### Scenario

**Actor:** Operator reviewing multiple sessions and files while a response streams.

**Pre-conditions:** The operator is reading earlier output with an unsent draft. Several sessions and changed files are available.

**Triggers:** Open a session, its Changes and a file. Page through files, use visible Back, browser or mouse Back and Forward, then dismiss the review. Repeat with a nested subagent.

**Shall:**
- Keep the source list accessible on desktop, indicate the current item, support sequential review on a narrow screen and move focus into and out of the review. Dismiss only the intended surface. Backdrop clicks do not activate controls underneath.
- Treat paging within the worktree as one diff location. Restore the last reviewed file on Forward. Preserve chat position and draft, show current outcomes and never replay a send or stop. Typing, toggling panel visibility and live activity add no navigation steps.

### How to test

- Review several files and agents without closing after each one. Repeat after a task settles in the background. Traverse beyond the first Workbench location in a browser with a known preceding page.

### Examples

`Session → Changes → first file → last file → Back` returns to Changes. Forward opens the last file. At the history boundary the browser can leave Workbench normally.

## NRQ.02: Reconcile interrupted submissions without duplicates

Also covers FRQ.05, FRQ.06, FRQ.19 and NRQ.02.1.

### Scenario

**Actor:** Operator losing the connection during submission or streaming.

**Pre-conditions:** A managed chat and another independent task are active.

**Triggers:** Disconnect before acceptance, after acceptance but before acknowledgement, and midway through a reply in separate runs. Continue drafting and reconnect.

**Shall:**
- Replace Live with Reconnect in the same header position and restore Live on recovery. Neither transition adds a banner, shifts the workspace or resets the reading position.
- Indicate stale state or uncertainty. Keep local drafts usable. Disable daemon-dependent actions, including reload and queue mutation. Do not report unconfirmed success or silently replay the request.
- On recovery show the actual accepted history and pending work exactly once. Make an unaccepted draft recoverable. Keep problems in one task from blocking others.

### How to test

- Scroll to an earlier message, disconnect and use Reconnect. Check that the same passage stays in view on both narrow and wide screens.
- Compare the browser, delivered instructions and reopened histories after each interruption. Inspect the other chat after reconnect. Verify that controls recover with the connection.

### Examples

A message accepted before the connection drops appears once after reconnect. A message never accepted is not shown as delivered. No second task starts automatically.

## NRQ.01: Operate through the configured trusted LAN

Also covers FRQ.03, FRQ.09 and FRQ.19.

### Scenario

**Actor:** Operator using a browser on a different device on the trusted network.

**Pre-conditions:** LAN access is enabled. A workspace exists on the Subfleet host but not the browser device.

**Triggers:** Open Workbench, reload configuration, launch a chat, inspect files, stop work and return to it from the host.

**Shall:**
- Show the Subfleet logo to the left of the product name and the connection status in the header. Omit the network mode, bind address and port.
- Provide Workbench actions without an additional login or LAN-specific restrictions. Use the host workspace and show consistent task state from both devices.
- Do not expose unrelated daemon services on the Workbench listener as a side effect.

### How to test

- Exercise the managed workflow remotely, compare results locally and check the existing boundary for non-Workbench services. With LAN access disabled, verify that the local browser can still use Workbench and the remote device cannot reach it.

### Examples

A browser on a laptop can stop a task running on the workstation. The workstation shows the same stop outcome. The dedicated web address does not become an MCP endpoint.
