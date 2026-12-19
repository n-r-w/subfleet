//go:build integration

// Package catalog provides controlled version probes and their private cancellation gates.
package catalog

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/n-r-w/subfleet/internal/testutil/testfs"
	"github.com/n-r-w/subfleet/tests/internal/harness"
)

// Fixture keeps the blocking probe's private descriptors for the case.
type Fixture struct {
	// dir is the physical case directory where probe executables and FIFOs live.
	dir string
	// t registers cleanup callbacks for opened FIFO descriptors.
	t *testing.T
	// probe holds the active blocking probe pipes once installed.
	probe *probePipe
}

// New prepares catalog fixture state for one case.
func New(t *testing.T, dir string) *Fixture {
	return &Fixture{
		dir:   dir,
		t:     t,
		probe: nil,
	}
}

// Install installs local version probes, including a tmux prerequisite that is never executed.
func Install(dir string) error {
	if err := os.Mkdir(filepath.Join(dir, "cli"), 0o700); err != nil {
		return err
	}
	for name, script := range map[string]string{
		"pi":        `test "$#:$1" = '1:--version' || exit 99; : > "$MARKERS/$RELEASE"; printf '%s\n' "$RELEASE"`,
		"codex":     `test "$CODEX_HOME" = "$EXPECTED_HOME" || exit 99; printf 'codex-cli %s\n' "$RELEASE"`,
		"agy":       `printf 'Antigravity CLI version 1.5.22\n'`,
		"agy-colon": `printf 'Antigravity CLI version: 1.5.22\n'`,
		"tmux":      `exit 99`,
		"broken":    `printf 'original failure: (detail)!\nsecond line\n' >&2; exit 23`,
		"malformed": `printf 'no version here\n'; printf 'diagnostic!\n' >&2`,
	} {
		const prelude = "#!/bin/sh\n" + `: > "${0%/*}/probe-started"` + "\n"
		if err := testfs.WriteExecutable(filepath.Join(dir, name), []byte(prelude+script+"\n")); err != nil {
			return err
		}
	}
	return nil
}

// Markers reports whether the specified test-owned probes ran.
func (h *Fixture) Markers(_ context.Context, in struct {
	Names []string `json:"names"`
},
) (any, error) {
	seen := make(map[string]any, len(in.Names))
	for _, name := range in.Names {
		_, err := os.Stat(filepath.Join(h.dir, name))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		seen[name] = err == nil
	}
	return seen, nil
}

// blockedProbe holds a descendant and its signal writer until cancellation or fixture cleanup.
const blockedProbe = `#!/bin/sh
cd "${0%/*}" || exit
(
  exec 3>./started
  exec 4<./blocked
  printf 'started\n' >&3
  IFS= read -r line <&4
) &
wait
`

// probePipe observes the descendant independently of the daemon and MCP connection.
type probePipe struct {
	// reader reads line-delimited startup markers from the probe FIFO.
	reader *bufio.Reader
	// signal is the read end of the started FIFO.
	signal *os.File
	// keepOpen prevents EOF until the fixture releases its writer handle.
	keepOpen *os.File
}

// InstallBlockingProbe installs the executable and opens its test-owned gates before any request can start it.
func (h *Fixture) InstallBlockingProbe() error {
	signalPath := filepath.Join(h.dir, "started")
	blockPath := filepath.Join(h.dir, "blocked")
	for _, path := range []string{signalPath, blockPath} {
		if err := syscall.Mkfifo(path, 0o600); err != nil {
			return err
		}
	}
	signal, err := os.OpenFile(signalPath, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	h.t.Cleanup(func() { _ = signal.Close() })
	keepOpen, err := os.OpenFile(signalPath, os.O_WRONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	h.t.Cleanup(func() { _ = keepOpen.Close() })
	block, err := os.OpenFile(blockPath, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	h.t.Cleanup(func() { _ = block.Close() })
	h.probe = &probePipe{
		reader:   bufio.NewReader(signal),
		signal:   signal,
		keepOpen: keepOpen,
	}
	return testfs.WriteExecutable(filepath.Join(h.dir, "probe"), []byte(blockedProbe))
}

// Signal reads a line or EOF from the original child-held descriptor.
func (h *Fixture) Signal(shutdownAt time.Time) (any, error) {
	if h.probe == nil {
		return nil, errors.New("no blocking probe prepared")
	}
	p := h.probe
	deadline := time.Now().Add(harness.Timeout)
	if !shutdownAt.IsZero() {
		deadline = shutdownAt.Add(harness.Timeout)
	}
	if err := p.signal.SetReadDeadline(deadline); err != nil {
		return nil, err
	}
	line, err := p.reader.ReadString('\n')
	if !time.Now().Before(deadline) {
		return nil, errors.New("probe signal did not arrive within its observation window")
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if p.keepOpen != nil {
		if closeErr := p.keepOpen.Close(); closeErr != nil {
			return nil, closeErr
		}
		p.keepOpen = nil
	}
	return map[string]any{"line": line, "eof": errors.Is(err, io.EOF)}, nil
}
