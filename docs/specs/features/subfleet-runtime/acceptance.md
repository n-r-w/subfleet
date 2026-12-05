# Acceptance: Go Subfleet runtime

The Go binary implements `serve`, `mcp` and `watch`. The last runtime change was `0087019`; `9a8defd` includes its documentation corrections. The [delivery plan](plan.md#plan-units) records the unit commits. No release, rollout, migration of an existing installation or push is part of this delivery.

## Acceptance scenarios

The backend tests use controlled CLI processes, not provider accounts or model output. SQLite, the Go daemon, stdio bridge, HTTP sockets, private tmux server and Linux terminal under test are real.

| Target scenario and requirements | Result and boundary |
|---|---|
| 1. Delegate and continue (`SCN.01`, `FRQ.01`–`02`) | Two orchestrators could own `sf-1` independently. Discovery, role/depth denial, start, wait and continuation exercised real MCP entry points. Representative fixtures: `mcp/stdio_runtime.jsonc`, `mcp/stdio_policy.jsonc`, and the Pi, Codex and Antigravity owner-scoped cases in `tests/cases/drivers`. HTTP exercised all three driver protocols. The committed stdio regression case launches the Pi peer. Two additional temporary acceptance probes changed the main connection in the Codex and Antigravity owner-scoped cases to the real stdio bridge, using the final race binary. Both exercised discovery, start, wait and follow-up with the expected answers. These probes are not part of the 135 shipped cases. |
| 1. Wait, stop or fail (`SCN.02`, `FRQ.02`, `NRQ.01`) | Timing out a wait left work running. Stopped, failed and completed turns produced different outcomes. Unconfirmed input was not automatically replayed. The public Codex refusal and Antigravity exit cases kept original operator error details separate from the MCP result and, for the terminal case, separate from the pane capture. |
| 2. Follow work and reload policy (`SCN.03`, `FRQ.04`–`05`) | The real-daemon watch case verified the selected project's recorded prompt and answer, two tool results attributed correctly after arriving in reverse order, a live follow-up answer, exclusion of the other project, and denial after reload. Eleven reload scenarios checked rejection of invalid input, publication and cleanup warnings, permission changes and retention of saved launch settings. The public test established a real 403; the paired controlled terminal test separately verified that denied content disappeared from the current screen. |
| 3. Restart during active work (`SCN.04`, `FRQ.02`–`04`) | The separate race-built daemon passed all 21 recovery cases, including 19 requiring a separate process. Committed results survived restart. A verified accepted turn in a private tmux pane could be observed without repeating the prompt; pending or unrecoverable work produced a failure instead of invented success. A restarted daemon did not redirect input to an unrelated pane. |
| Run the Go edition independently (`SCN.05`, `NRQ.01`) | The same executable served the daemon, connected an MCP host and displayed the project. Checks used private loopback ports and directories; no human login or existing TypeScript service was used. No data migration was attempted. |

The paired monitor check ran the pinned TypeScript **watch client**, not its daemon, against the same controlled events as the Go client. At 138, 76 and 40 columns it verified layout, selection, Markdown/code, tool expansion, keyboard/mouse handling and release of mouse reporting. While a reader was scrolled back, new events did not move the passage; reaching the bottom resumed following. On a still-open Linux PTY both clients exited with status 0 and restored terminal modes on `q`, INT, TERM and HUP. Physical terminal loss and graphical clipboard operation were not tested. Git discovery was exercised with a real main checkout and alias; multiple worktree records were tested in the parser, not with a real linked checkout.

At clean `9a8defd`, `go build -race -mod=readonly` produced a Linux/amd64 executable with `-race=true` and `vcs.modified=false`. A separate `GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build -mod=readonly` produced a Mach-O arm64 executable at the same revision. The additional Codex and Antigravity stdio cases completed in 3.498 s and 4.134 s respectively. The Darwin build was not executed.

## Project checks on the final runtime change

| Command | Result |
|---|---|
| `task fmt`; `task fix_dry_run` | Passed; no proposed fixes. |
| `task lint`; `task vet` | Passed. Both lint configurations, nilness and interface checks passed; the vulnerability scan reported no findings. |
| `task test`; `task itest` | Passed with `-race`; root integration package 16.691 s in `task itest`. |
| `task build` with a temporary `BUILD_ROOT` | Passed. The ordinary executable was not substituted for the race build. |
| `go build -race -o "$binary" ./cmd/subfleet`; `go version -m "$binary"` | Passed on Linux/amd64, Go 1.27.4, `build -race=true`. The unit gate checked the working tree subsequently committed as `0087019`. |
| `go test -json -count=1 -race -tags=integration ./tests/...`, then with `-args -subfleet-binary="$binary"` | 135 distinct public cases in each mode: 115 pass / 20 expected skips with the in-process daemon, 133 pass / 2 expected skips with the separate daemon. No public failure. |
| `python3 -B tests/watch/pty_compare.py --donor ../subfleet --go "$binary"` | Passed against donor `544c5d4`. |
| `task check` twice | Passed the unchanged 80% floor. First run: 82.2%, 24.86 s. Warm: 82.3%, 20.11 s (root integration package 17.529 s). Warm comparison before the typed history change: 19.613 s, root 16.987 s, increases of 2.5% and 3.2%. |

Nineteen in-process skips require a separate daemon for restart. Both modes skip the alternate-case path test on the case-sensitive test volume. The supplied-binary run also skips the Pi input-intent case that requires an in-process SQLite hook. Guarded peer entrypoints are not public cases. Coverage includes the actual watch and MCP client processes without counting overlapping source ranges twice.

The initial checkout had no Go packages or CLI entry point. `task fmt` passed; `task fix_dry_run`, `lint`, `test`, `build` and `check` failed because the packages or command were absent. `vet` and `itest` were not separately run on the initial checkout. No previously passing project check now fails.

## Delivery decisions and limits

- The [decision record](decisions.md) records the authority decisions, declined alternatives and accepted limits. The [per-unit history](plan.md#tests-assessments-and-exit-criteria) retains the checks and timing changes rather than implying the empty baseline ran a comparable test workload. Implementation proceeded without user approval between units as agreed.
- The delivery added prerequisite toolchain/test-discovery fixes, public API fixture migration and reorganization, explicit tool-result contracts and test phases, and verified saved-handler recovery. The coverage runner was corrected to collect counters from tested subprocesses instead of lowering its threshold. One initial SQLite migration produces the same application schema; there is no conversion path for transient development or TypeScript databases.
- Architecture verification found one cross-layer issue after the planned units: the monitor interpreted storage-defined event JSON. `0087019` gave Operator history a typed public payload. The repository translates stored records into neutral facts, HTTP publishes them, and watch consumes the generated type. Eleven seeded before/after records matched as JSON values in JSONL and SSE, including omission, empty string, explicit `false` and original diagnostics; key order changed. The final independent architecture review found no remaining material defect. The final documentation review closed the onboarding and evidence findings; the last stale architecture field name was corrected against its declaration.
- Observation has deliberate limits. A wait deadline does not cancel the underlying work; a disconnected bridge cannot guarantee cancellation of an unadmitted request. Recovery does not adopt or kill an unverified resource. Already transmitted SSE data cannot be recalled. Worktree discovery happens at startup; large selected histories are retained, and an empty live read still reserves a page. No large-journal memory or latency guarantee was established. See [runtime decisions](decisions.md) for the filesystem, cleanup and backend-specific limits.
- Two environment-side effects were reported during delivery: a generator invoked `npm ci` in the ignored `api/operator/node_modules`, and Rust tooling installed `1.99.1` outside the checkout. Neither side effect was reverted; the Rust default was not changed. Later Operator generation used the pinned, already-installed TypeSpec compiler and Go generator directly. These were not acceptance requirements.

No native Pi, Codex or Antigravity model turn, native macOS execution, or user service-manager launch was tested. Provider credentials and the running TypeScript daemon were not used. No open technical decision blocks presentation for acceptance.
