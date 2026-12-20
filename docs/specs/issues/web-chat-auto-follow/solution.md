# ISS.34: Preserve follow mode across message submission

[Problem and evidence](problem.md) · Status: Implemented

## Implemented solution

Preserved auto-follow across footer pending/progress transitions when the operator is already at the bottom of the chat, while keeping the reading position unchanged on direct `Send` when scrolled up (`web/src/components/History.tsx`).

## Verification

Covered by `web/src/components/Workbench.test.tsx`.
