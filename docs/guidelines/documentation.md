# Documentation Guidelines

Conventions for writing and organizing project documentation, roadmap entries, issue tracking, and specifications.

## Audience Separation and Reuse

Write for the reader's task:

- **User documentation** helps the reader use Subfleet. Keep implementation details and links to development documents out of user-facing material, including `README.md`.
- **Development documentation** helps the reader work on Subfleet itself.
- Do not duplicate information across documents; link to the authoritative document instead.

## Documentation Layout

- `docs/terms.md`: domain glossary
- `docs/arch.md`: high-level architecture overview
- `docs/artefacts/`: external research and supporting artefacts
- `docs/roadmap.md`: planned and implemented features and structural refactorings (keep up to date)
- `docs/specs/features/`: feature specifications
- `docs/specs/issues/`: defects and UI or behavioral inconsistencies (`docs/specs/issues/issues.md` lists all issues with status; keep up to date)
- `docs/guidelines/`: component and topic development guidelines

## Specification Structure

For regular features and issues (`docs/specs/{features|issues}/<name>/`):

- `problem.md`: problem statement and user story
- `terms.md`: feature- or issue-specific terminology
- `prd.md`: feature- or issue-specific requirements
- `solution.md`: technical solution

For complex features (`docs/specs/features/<name>/`):

- `problem.md`: problem statement and user story
- `terms.md`: feature-specific terminology
- `prd.md`: feature-specific requirements
- `delivery-plan.md`: phase order and dependencies
- `phases/<phase>/ticket.md`: phase requirements and completion criteria
- `phases/<phase>/solution.md`: phase technical solution
