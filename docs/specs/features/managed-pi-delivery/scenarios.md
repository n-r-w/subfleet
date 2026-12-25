# Test scenarios for automatic subagent results in managed Pi chats

Sources: [approved requirements](prd.md) and [progress mockup](progress.html). Availability means receipt by Pi, not completion at the source. Input boundaries below mean opportunities to persist results in order, not changes to an input already being prepared. Unless noted, use a managed Pi chat. Send one user message, never call `subagent_wait` from the model, and check the model inputs, final answer and Subfleet history. Give each subagent an answer marker unknown to the orchestrator until delivery. Count new deliveries, not earlier messages retained in context.

## FRQ.01: Scope follows the caller

Only the managed Pi orchestrator switches to automatic delivery.

### Scenario

**Actor:** Subfleet.

**Pre-conditions:** Each caller has delegation rights.

**Triggers:** Each caller discovers tools and delegates a task.

**Shall:** The managed Pi orchestrator receives the answer without access to `subagent_wait`. Other callers retain explicit retrieval.

### How to test

Compare managed Pi, external Pi, a managed non-Pi client and a Pi subagent allowed to delegate. Check tool availability and obtain a real answer through the applicable path.

### Examples

Managed Pi delegates to a Pi subagent, which delegates again. The subagent reads the inner result with `subagent_wait`; the orchestrator receives the outer answer automatically.

## FRQ.02: Independent work ends before delegation

Finishing a model turn must not end the request prematurely.

### Scenario

**Actor:** Managed Pi orchestrator.

**Pre-conditions:** A subagent is working.

**Triggers:** The model completes independent work and ends its turn before the answer is ready.

**Shall:** The request stays open without idle model calls. The result triggers continuation and informs the final answer without another user message.

### How to test

Hold the subagent until the orchestrator has performed an unrelated operation and ended its turn. Release it and check the answer uses both outputs. Repeat with two pending tasks: release only the first and verify the model resumes with its answer while the second is still running. This distinguishes timely continuation from waiting for all tasks together.

### Examples

Local lookup returns `west`; the subagent later returns `42`. Final answer includes `west` and `42`.

## FRQ.03: Early results and failures

Faster tasks do not wait for slower siblings.

### Scenario

**Actor:** Managed Pi orchestrator.

**Pre-conditions:** Several subagents run alongside independent work.

**Triggers:** One success and one failure reach Pi before the next safe history insertion point; a third is still working.

**Shall:** The next model input includes both available outcomes with their respective session identities. The remaining result arrives when ready.

### How to test

Hold the last task until the model has acted on both earlier outcomes. Verify the final answer distinguishes failure from success. Include an independent background Bash result to check coexistence.

### Examples

A returns `north`, B fails, Bash returns `7`, C later returns `south`. All four observations remain distinguishable.

## FRQ.04: Reusing a session

A new task produces a new result; steering alone does not.

### Scenario

**Actor:** Managed Pi orchestrator.

**Pre-conditions:** A subagent can receive further instructions.

**Triggers:** The orchestrator steers a running task, then sends a new task after receiving the answer. In a separate run, a send is rejected because the prior answer is unread.

**Shall:** Each accepted task delivers its own result once. Neither steering nor rejection causes an extra wait for a nonexistent answer. Rejection preserves the original result.

### How to test

Check the sequence of accepted instructions, model inputs and completed tasks for the same session. For rejection, arrange completion just before the send is processed.

### Examples

The steered task returns `revised`; the new task returns `second`. In the rejected case only `revised` is due.

## FRQ.05: Stopping one subagent

The expected outcome depends on who initiated the stop and whether the task already finished.

### Scenario

**Actor:** Subfleet and the managed Pi orchestrator.

**Pre-conditions:** A delegated result has not reached the model.

**Triggers:** The user stops the subagent, the orchestrator stops it, or completion wins the race with an orchestrator stop.

**Shall:** Report a user stop without automatic retry. Do not wait again for a stopped or failed outcome consumed by the orchestrator's stop. Deliver an unread completed answer once.

### How to test

Exercise the three orderings separately. Check stop attribution, delivery, task count and eventual request completion.

### Examples

A user stop yields a user-attributed stop. A parent stop returning `completed` still leaves the answer `done` due.

## FRQ.06: Stopping the orchestrator

An interrupted request stays stopped.

### Scenario

**Actor:** Subfleet.

**Pre-conditions:** The model has ended its turn with outstanding delegated work.

**Triggers:** The user stops the orchestrator while it waits.

**Shall:** End waiting, respect the selected stop scope and start no further model turn for this request.

### How to test

Stop during waiting. Compare affected tasks to the selected scope and check that late outcomes cannot restart the request.

### Examples

A late stop report from a child does not produce a new assistant response.

## FRQ.07: The first ready source resumes the model

Background commands and subagents must not block each other.

### Scenario

**Actor:** Managed Pi orchestrator with background Bash enabled.

**Pre-conditions:** A command and a subagent are pending after the model ends its turn.

**Triggers:** One result reaches Pi while the other task remains blocked.

**Shall:** Resume with that result before the other task finishes. Keep the remaining task active across the continuation. Include all results already received at each input boundary, once each. Finish the request only after the model can use all results.

### How to test

Release the subagent first, then reverse the order in a separate run. Hold the slower task until the next model input is observed. Repeat with two commands and no subagents. For a shared boundary, release both during independent work and ensure both have reached Pi before the input boundary. Deliver one just after that boundary in a separate run: it can miss the input being prepared but must appear once at the next safe opportunity. Interrupt generation with a recoverable truncation or transient error. Verify Pi recovers first, the answer survives recovery, and reopened history preserves input before response without re-delivery. Also stop while both sources are pending: verify shell cancellation, the selected subagent stop scope and no later activation.

### Examples

The model sees `shell-A` while the subagent is still running, then uses `agent-B` in its final answer. A result in transit does not delay `shell-A`.

## FRQ.08: Standalone installation

Delegation does not depend on Pi harness.

### Scenario

**Actor:** Managed Pi orchestrator.

**Pre-conditions:** Pi and Subfleet are available without Pi harness installed or its extensions loaded.

**Triggers:** The orchestrator delegates and ends its model turn.

**Shall:** The chat starts normally, omits model-facing wait and continues automatically on the reply.

### How to test

Run the late-result case of FRQ.02 in this installation, not merely with no Bash command in use.

### Examples

The final answer includes the subagent's `standalone` marker without another prompt.

## FRQ.09: Chat progress follows actual work

A background task is not evidence that the orchestrator is idle.

### Scenario

**Actor:** Workbench user viewing the latest chat activity.

**Pre-conditions:** The chat is working with pending tasks. Keep each phase observable beyond the normal display delay.

**Triggers:** The orchestrator works independently, waits, resumes with a partial result, waits again and finishes.

**Shall:** Show one progress row matching the current phase and pending counts. Omit empty categories. Never show waiting solely because a task is running. Remove the row on completion, failure or stop.

### How to test

Observe both mixed completion orders from FRQ.07 and the standalone case. Compare against the mockup in both themes at narrow and desktop widths. Check the terminal state also during cancellation and delivery failure.

### Examples

Working with two subagents and one command → waiting for both categories → working with one subagent and one command → waiting for one command → working without counts → no progress row.

## FRQ.10: Steer while waiting

The user can redirect the orchestrator before any background work finishes.

### Scenario

**Actor:** Workbench user in a managed Pi chat.

**Pre-conditions:** A command and a subagent are pending. The chat shows waiting.

**Triggers:** The user sends an instruction through Steer, which Pi accepts.

**Shall:** Resume with that instruction immediately, without cancelling either task or waiting for either result. Show active work with both counts. Ordinary queued messages must not act as Steer.

### How to test

Hold both tasks. Confirm the next model input contains the instruction before releasing either task. Then release both and check that each result arrives once. Repeat with a result arriving alongside Steer.

### Examples

“Check the config first” reaches the model while the build and review are still running.

## FRQ.11: Terminal model failure with a running command

Only a final model failure triggers failure-related cancellation.

### Scenario

**Actor:** Managed Pi chat.

**Pre-conditions:** A background command is running when model generation fails.

**Triggers:** Pi retries and recovers in one run. In a separate run it ends the request with an error after exhausting retries.

**Shall:** Preserve the command through recovery. On terminal failure cancel the unfinished command, show the failure and never resume the failed request for a late result. Do not expand subagent stop scope.

### How to test

Use a command whose lifetime can be observed independently. Verify it survives a retry and can deliver its result after recovery. In the terminal case verify process exit without releasing the command normally, removal of progress and no carryover into the next request.

### Examples

A background build continues during a transient provider outage but stops if Pi gives up and fails the request.

## NRQ.01: Timeouts and simultaneous completion

A wait timeout is not a task outcome.

### Scenario

**Actor:** Managed Pi orchestrator.

**Pre-conditions:** Two outstanding tasks are the only remaining work.

**Triggers:** A wait interval expires, then both tasks finish together.

**Shall:** No model invocation or request completion occurs solely on timeout. Both results reach the model once.

### How to test

Keep both tasks pending across a configured wait limit. Compare model activity before and after releasing both together, then count distinct deliveries.

### Examples

No new model input on timeout; one delivery each for `alpha` and `beta`.

## NRQ.02: Delivery interruption

A delivery failure must not look like successful completion.

### Scenario

**Actor:** Subfleet.

**Pre-conditions:** A delegated answer is due.

**Triggers:** Delivery becomes impossible, or Pi exits after Subfleet records delivery but before the model receives the answer.

**Shall:** Surface the interruption instead of hanging or reporting success. Preserve the recorded result in history without promising replay.

### How to test

Interrupt delivery in a controlled run. Separately terminate Pi in the recorded-delivery window. Check request outcome, retained answer and absence of duplicate delivery after reconnecting.

### Examples

History retains `east` after the crash. The model may have received it zero times; automatic recovery is not required.
