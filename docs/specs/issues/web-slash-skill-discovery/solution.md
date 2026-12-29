# ISS.32: The slash menu omits skills available in the active assistant

[Problem and evidence](problem.md) · Status: Implemented

## Implemented solution

Decoded skill descriptions in the Pi RPC catalog (`internal/infra/driver/pi/submission/managed_catalog.go`), validated skill file availability before submission, made managed Pi preflight source-aware, and added expansion-aware steering correlation without altering delegated `hasCommand`. Exposed generic command/skill descriptions and prompt-bound kind via `WebControls`, persisted prompt-bound pending message metadata (migration `019_prompt_binding.sql`), and enforced catalog freshness across `Send`, `Queue`, `Edit`, and `Steer`. Prompt-bound items are isolated in strict FIFO order (`A → S → B`) and stale/removed skills or standalone command executions are blocked. Updated the web slash palette (`web/src/components/commands.ts`, `DraftEditor.tsx`, `Composer.tsx`) to show unified `Skills` and `Commands` sections with descriptions, prompt-bound token insertion, task text, and image attachments.

**Reopening a chat** can finish before ACP advertises commands. Send and queue claims with a bound skill stay in preparation until the current session advertises its first inventory. An empty inventory is authoritative. Ordinary messages do not wait. If discovery takes more than 60 seconds, the attempt fails before delivery and queued work remains recoverable. The [managed ACP lifecycle case](../../../../tests/cases/workbench/managed_acp_lifecycle.jsonc) releases the inventory after queue resume.

**Restore draft** selects the original leading skill once against the current session's catalog. If discovery is still in progress, the composer retains the arguments and attachments and keeps submission disabled until the same token is advertised as a skill. A standalone command with the same name does not qualify. Restoration never sends a message. Later catalog changes require normal validation again. The recovery scenarios are covered in `web/src/integration/composerDelivery.test.tsx`.

## Constraints and alternatives

For Pi, preserve `/skill:<name>` and following text as a model-bound prompt. Selection should allow completion of the draft before sending. Refresh the catalog on session changes and avoid stale suggestions or collisions with local commands.

## Verification

Covered by Pi driver tests, `chat`/`execution` unit and integration tests, web tests (`commands.test.ts`, `Composer.test.tsx`), and E2E test `tests/cases/drivers/pi/managed_skills.jsonc`.
