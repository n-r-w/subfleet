# ISS.31: A separate failure or stop cannot reliably identify the interrupted answer

[Problem and evidence](problem.md) · Status: Implemented

## Implemented solution

Emitted `InterruptedAnswerID` in managed Codex only when the provider reports an unfinished `final_answer` item (excluding `commentary`, unphased fallback, and completed answers). Propagated it through failure settlement and Stop drain, persisted it in migration `018_interrupted_answer.sql`, and exposed `interrupted_answer_id` on `WebChatItem`. Reconciled `Partial` attribution in the web client across live updates, reloads, and paginated history without letting empty terminal events erase streamed text.

## Constraints and alternatives

If the provider cannot establish identity, keep the turn-level failure or stop visible without guessing. Preserve the same semantics on replay and when older pages load. Avoid duplicating the interrupted body in a second row.

## Verification

Covered by unit, integration, and E2E Codex tests for commentary → Stop, interrupted delta → Stop, snapshot → diagnostic → failure, and completed answer → unrelated failure.
