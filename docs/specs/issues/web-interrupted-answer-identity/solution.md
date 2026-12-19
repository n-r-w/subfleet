# ISS.31: A separate failure or stop cannot reliably identify the interrupted answer

[Problem and evidence](problem.md) · Proposed solution · Not approved

## Recommended approach

Preserve a reliable answer item reference or content role when the provider supplies one. Carry that fact through settlement, stored history and live updates. Correlate by attempt and item, never by position, timestamp or delivery format alone.

## Constraints and alternatives

If the provider cannot establish identity, keep the turn-level failure or stop visible without guessing. Preserve the same semantics on replay and when older pages load. Avoid duplicating the interrupted body in a second row.

## Verification scenarios

- SCN.01: Compare commentary then Stop, an identified answer then Stop, and an identified answer snapshot followed by a diagnostic then failure. Only the two identified answers receive Partial.
- SCN.02: Replay the same events, retry the turn and complete successfully. Check that the retry does not acquire an old badge and historical text remains intact.

## Open questions

QST.01: Which drivers can provide a trustworthy answer identity before termination?
