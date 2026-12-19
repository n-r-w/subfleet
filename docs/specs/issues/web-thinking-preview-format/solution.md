# ISS.29: Thinking previews expose Markdown delimiters and flatten line boundaries

[Problem and evidence](problem.md) · Proposed solution · Not approved

## Recommended approach

Use the existing safe Markdown rendering conventions for inline emphasis and code. For a one-line summary, join nonempty lines with a visible separator or show the first meaningful line with a continuation indicator. Preserve ordinary file links.

## Constraints and alternatives

Keep expanded content readable without changing copied text. Avoid removing Markdown characters with a blanket replacement: filenames, code and literal asterisks must survive. Do not introduce nested interactive controls in disclosure triggers.

## Verification scenarios

- SCN.01: Display bold headings, inline code, a path containing underscores, literal asterisks and a two-line thought. Confirm emphasis renders, the preview stays compact and expansion retains both lines.
- SCN.02: Compare main history and subagent transcript. Check keyboard disclosure, file links, long lines and whitespace-only input.

## Open questions

QST.01: Should expanded thoughts support full block Markdown or only inline formatting?
