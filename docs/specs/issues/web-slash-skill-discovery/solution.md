# ISS.32: The slash menu omits skills available in the active assistant

[Problem and evidence](problem.md) · Status: Implemented

## Implemented solution

Decoded skill descriptions in the Pi RPC catalog (`internal/infra/driver/pi/submission/managed_catalog.go`), validated skill file availability before submission, made managed Pi preflight source-aware, and added expansion-aware steering correlation without altering delegated `hasCommand`. Exposed generic command/skill descriptions and prompt-bound kind via `WebControls`, persisted prompt-bound pending message metadata (migration `019_prompt_binding.sql`), and enforced catalog freshness across `Send`, `Queue`, `Edit`, and `Steer`. Prompt-bound items are isolated in strict FIFO order (`A → S → B`) and stale/removed skills or standalone command executions are blocked. Updated the web slash palette (`web/src/components/commands.ts`, `DraftEditor.tsx`, `Composer.tsx`) to show unified `Skills` and `Commands` sections with descriptions, prompt-bound token insertion, task text, and image attachments.

## Constraints and alternatives

For Pi, preserve `/skill:<name>` and following text as a model-bound prompt. Selection should allow completion of the draft before sending. Refresh the catalog on session changes and avoid stale suggestions or collisions with local commands.

## Verification

Covered by Pi driver tests, `chat`/`execution` unit and integration tests, web tests (`commands.test.ts`, `Composer.test.tsx`), and E2E test `tests/cases/drivers/pi/managed_skills.jsonc`.
