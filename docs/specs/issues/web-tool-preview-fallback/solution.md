# ISS.30: Collapsed tool rows show only a name despite available content

[Problem and evidence](problem.md) · Proposed solution · Not approved

## Recommended approach

Choose preview content independently of the tool label: nonblank subject first, then a short argument excerpt, then the first meaningful result text. Preserve a readable serialized excerpt for structured arguments. Join the name and excerpt only after selection.

## Constraints and alternatives

Collapse whitespace only in the preview. Truncate to the available width with an ellipsis, keeping state, copy and timestamp visible. Retain the call subject across result updates. Avoid formatting an entire large result just to show its beginning.

## Verification scenarios

- SCN.01: Compare a Bash command, a read with a path, codemode with code only and a nested read with only result text. Expand each and verify full data and copy behavior are unchanged.
- SCN.02: Start with no content, stream a result and replay history. Verify the preview appears without duplicate rows. Also check a genuinely empty result and a failed tool.

## Open questions

QST.01: When both arguments and a result are present but no subject exists, should the call excerpt remain stable after completion?
