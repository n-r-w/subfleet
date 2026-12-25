# Technical Solution: Plain-text thinking (ISS.29)

## Problem Statement

[Problem and evidence](problem.md)

## Proposed Solution

Normalize thinking in [execution](../../../../internal/usecase/execution/chat_stream.go) before persistence. Streamed deltas, complete snapshots and [batch observations](../../../../internal/usecase/execution/transitions.go) share the same whitespace and [inline emphasis rules](../../../../internal/usecase/execution/thinking.go). Remove paired runs of one to three stars or underscores at prose boundaries within a line. Preserve code spans, escapes, unpaired markers, globs such as `**/*.go` and identifier interiors. Do not process answers or tool payloads this way.

The Web Workbench uses single-line plain text for group and individual previews. Expanded bodies preserve line breaks. The renderer honors supplied file links, but the API does not issue file grants for thoughts. Disclosure triggers contain no nested links.

## Performance and Resource Considerations

Display deadlines publish resolved text and retain up to 4 KiB of undecided inline text for the next chunk. Item changes and durability barriers drain unmatched text literally. No whole-turn buffering is required.

## Rollout and Data Migration

No migration. Existing records display as stored, including any literal markers.

## Security Considerations

No change to file grants or access control. Thinking text is not interpreted as HTML.

## Overengineering and Overspecification Considerations

Pairing is deliberately narrower than Markdown parsing. A blanket replacement would corrupt developer text; parsing per driver or per view would make the result depend on the source or disclosure state.

## Open Questions

None.
