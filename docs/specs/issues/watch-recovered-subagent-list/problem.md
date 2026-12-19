# Problem Statement

**ISS.06 — Fixed.**

## Key definitions and abbreviations

- **Recovered turn:** An accepted turn that the daemon adopts after a restart.
- **Expanded watch:** The journal view opened by pressing `p` to see call details.

## Context

The [recovery case](../../../../tests/cases/recovery/active.jsonc) kills the daemon with SIGKILL during an accepted tmux turn. After recovery it checks the recorded tool exchange in SQLite, through the Operator API and on the watch screen.

## Observed Problem

- PRM.01: An operator expanding a failed `subagent_list` call can read the refusal but cannot inspect the original arguments in watch as the recovery case expects.
  - PRB.01: After the journal is ready, pressing `p` reveals the labeled `Error:` under `◆  subagent_list · failed`. The top-level `orchestrator_token`, `nested[0].orchestrator_token` and `nested[0].detail` fields do not appear. The refusal with its token, `AGY_RECOVERED_ERROR` and the separate result value `sfo_recovered` are visible.

## Affected Audience

Operators inspecting recovered failures and maintainers verifying recovery.

## Evidence

In separate archives of `e5fea87` and `319da47`, with the same existing `internal/controller/web/dist` copied into each, build the binary and run only the recovery case:

```sh
GOPROXY=off go build -buildvcs=false -o subfleet ./cmd/subfleet
GOPROXY=off go test -buildvcs=false -tags=integration ./tests \
  -run '^TestRuntimeCases$/^Recovery_adopts_an_accepted_tmux_turn_after_SIGKILL$' \
  -v -count=1 -args -subfleet-binary="$PWD/subfleet"
```

Both runs on each revision passed the SQLite, Operator API and watch `ready` checks. All four timed out after three seconds at `expanded`. The parent test failed despite the nested subtest printing PASS. Independent tmux pane captures on the second run of each revision confirmed the same three missing fields and three visible result strings. The discrepancy was already present at `e5fea87`.

## Impact

MEDIUM. Operators must consult another source to inspect the arguments. The case stops before the final history and wait assertions. The observed omission does not indicate loss of the recorded arguments.

## Current State

The [expanded list view](../../../../internal/controller/watch/render/subagent_expanded.go) presents list results or an error rather than raw arguments. By contrast with the failed-call expectation, the [successful list test](../../../../internal/usecase/watch/subagent_history_test.go) explicitly expects expanded role descriptions without the token or raw result JSON.

## Desired State

Expanded `watch` keeps its specialized semantic error display for a failed `subagent_list` call (showing the refusal error without dumping raw request JSON or `orchestrator_token`, consistent with other `subagent_*` calls), and the stale expectation in [tests/cases/recovery/active.jsonc](../../../../tests/cases/recovery/active.jsonc) is updated to match.

## Problem Boundary

This discrepancy concerns expanded watch output for a recovered failed `subagent_list` call. The successful list is a comparison, not evidence that both outcomes should share a display policy.

## Assumptions

The specialized error display is the intended behavior for operators inspecting failed `subagent_list` calls in `watch`, so raw request JSON and `orchestrator_token` remain omitted.

## Open Questions

No open questions.
