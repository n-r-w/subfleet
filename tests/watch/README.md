# Verify the watch monitor

## Run the same terminal scenario on both clients

Run this opt-in comparison on Linux with Python 3.12+, tmux 3.x, and Git 2.36+ on `PATH`. The Go side needs a Subfleet binary (build with Go 1.27.4+ below). Only the donor side needs Node 26.13.1+ on `PATH` and a donor checkout with object `544c5d4eef99a3cdfa4c1c1787f855adf4a2b070`, matching `dist` artifacts, and the pinned `typescript`, `zod`, and `@earendil-works/pi-tui` packages already installed.

The check opens real PTYs behind private tmux sockets with `/dev/null` configuration. It does not attach to an operator's terminal, reuse a tmux server, start the donor daemon, or access its listener. The fixture binds an ephemeral port on `127.0.0.1` for each run.

From the Go checkout, with the donor at `../subfleet` (or pass its path to `--donor`):

```sh
scratch=$(mktemp -d) &&
go build -mod=readonly -o "$scratch/subfleet" ./cmd/subfleet &&
python3 tests/watch/pty_compare.py --donor ../subfleet --go "$scratch/subfleet" \
  --output "$scratch/frames"
```

The script independently compiles the pinned Git archive in temporary storage using the installed compiler, checks the compiler and watch package versions against the pinned lockfile, and byte-compares the existing watch entry and its relative runtime import graph. It invokes only that verified watch entry on the donor side; on the Go side it invokes `subfleet watch`. To reproduce just one side, pass only `--donor` or `--go`.

Both clients open from a nested directory through a test-owned Git checkout alias; the fixture requires the physical repository root in the collection query. Both clients receive the same session identities, state, descriptions, Markdown and tool transcript, and the same two live events at the same points in the interaction. The fixture translates between the donor and Go wire formats, including the donor's flat SSE records and Go's `payload` envelope. It sends a multiline tool invocation as a donor argument and as Go's committed tool text. It checks same-row panes at 138 columns, stacked panes after a resize to 76 columns, and retention of the selected session in a 40-column view. It verifies selection with arrows and click, focus changes with click and Tab, three distinct status styles, Markdown heading and formatted code, fold/expand, mouse wheel, mouse reporting and selection mode, the same passage staying on the same row while new rows accumulate below the paused viewport, and visibility of the new text after returning to follow mode. It then closes the list connection to provoke a network error, restores it, and revokes the fixture's caller. Finally, on still-open PTYs, it checks that `q` and separate process-directed SIGINT, SIGTERM and SIGHUP runs exit with code zero, restore the original termios state, and release alternate screen, mouse reporting and SGR mouse reporting.

Inspect the paired `.txt` and `.ansi` captures under `$scratch/frames`. In particular, compare `wide-replay`, `history-focus`, `tool-expanded`, `scrolled-before-live`, `scrolled-after-live`, `narrow-scrolled`, `narrow-follow`, `compact-follow`, `text-selection`, `network-error`, and `policy-denied`. The comparison asserts outcomes rather than pixel placement, identical line counts, or exact colors. A denial intentionally differs: Go clears a revoked transcript, whereas the pinned donor displays the list failure over its retained prior view. Passing the mouse-mode check proves the application releases mouse reporting; it does not exercise a graphical emulator's selection or clipboard.

This path exercises the pinned client's actual rendering and input code. It does not exercise the donor daemon, driver launches, or its policy implementation. Donor CLI dispatch and daemon behavior not reached by this test are source evidence only.

## Run against a real Go daemon

Run this independently from the Go checkout on Linux with Git 2.36+ on `PATH` and PTY support. The race build needs Go 1.27.4+ with cgo enabled and a C compiler. No donor checkout, Node, Python, or tmux is needed for this case.

```sh
scratch=$(mktemp -d) &&
go build -mod=readonly -race -o "$scratch/subfleet" ./cmd/subfleet &&
go test -mod=readonly -race -count=1 -tags=integration ./tests \
  -run 'TestRuntimeCases/Watch_follows_a_private' \
  -args -subfleet-binary "$scratch/subfleet"
```

The [itestkit case](../cases/watch/isolated_runtime.jsonc) starts the built daemon with a private configuration and state, uses the same binary as an MCP stdio bridge, and starts watch in a private PTY. It delegates to a controlled Pi protocol peer, not the native Pi CLI or a model. It checks recorded and live assistant answers distinct from their prompts, replay from a physical project opened through an alias, exclusion of a second project, denial after the caller is removed through real reload, and daemon health after quitting watch. Its accumulated PTY output proves denial, not current-frame clearance; the controlled comparison above checks clearance separately. Without `-subfleet-binary`, only the daemon runs inside the test process, on a private loopback listener. The `mcp` and `watch` commands run as separate processes in both modes.

Remove the scratch directory when done. The source and test results do not establish native backend, graphical terminal, or macOS runtime coverage.
