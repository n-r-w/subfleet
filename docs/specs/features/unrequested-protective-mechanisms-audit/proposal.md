# RM72 Proposal: Audit of Unrequested Runtime Protective Mechanisms

## Problem

Subfleet is a personal local tool for a single developer (`AGENTS.md`), yet runtime protective mechanisms that were never requested as product requirements have appeared in the daemon.

A concrete example already present in the codebase is `antigravity.NewAuthPathDenier` wired into `hostfile.New(...)` (`internal/app/service.go`), together with `PathDenier`/`IsDenied` checks and `Restricted` flags propagated across file browsing, file viewing, and Git changes. That appears to have originated from translating the developer/agent rule in `AGENTS.md` (which forbids coding agents from accessing or handling the Antigravity authentication token) into runtime restrictions enforced by the daemon itself.

## Planned Scope

- Audit the Go backend, Operator API contracts, and Web Workbench UI for runtime protective mechanisms, path or access deniers, defensive guards, and related restriction flags that lack an explicit product requirement or conflict with Subfleet's single-owner local-tool model.
- For each mechanism found, separate genuine operational safety (for example, preventing accidental `.git` corruption or hangs on non-regular files such as FIFOs) from unrequested defensive restrictions and complexity.
- Produce a concise inventory with concrete recommendations (keep, simplify, or remove) so removal or simplification can be decided before changing runtime behavior.

## Constraints

- Inspect only Subfleet source code, specifications, configuration examples, and tests; do not access or inspect actual Antigravity authentication token files on the host.

## Open Questions

- Which runtime protective mechanisms besides `antigravity.NewAuthPathDenier` and `Restricted` flags currently exist across the codebase?
- Which identified mechanisms should be removed completely versus simplified?
