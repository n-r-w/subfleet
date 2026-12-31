//go:build integration

// Package codex provides the controlled Codex app-server peer and its project files.
package codex

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/n-r-w/subfleet/internal/testutil/testfs"
	"github.com/n-r-w/subfleet/tests/internal/harness"
)

// Fixture owns the Codex executable and project paths for a case.
type Fixture struct {
	// t allows skipping cases when the test volume lacks required case semantics.
	t *testing.T
	// dir is the physical case directory holding native state and project folders.
	dir string
	// catalogGate holds the FIFO open so a release can arrive before the peer reads it.
	catalogGate *os.File
}

// New prepares the paths without installing the peer.
func New(t *testing.T, dir string) *Fixture {
	return &Fixture{
		t:           t,
		dir:         dir,
		catalogGate: nil,
	}
}

// Install installs an executable that can only run the test-owned app-server peer.
func (h *Fixture) Install(_ context.Context, _ struct{}) (any, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	native := filepath.Join(h.dir, "native")
	if err := os.Mkdir(native, 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(native, "version"), []byte("codex-cli 0.179.0\n"), 0o600); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(h.dir, codexInstructionFile), nil, 0o600); err != nil {
		return nil, err
	}
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }
	const wrapper = `#!/bin/sh
set -eu
[ "$CODEX_HOME" = %s ]
if [ "$#" = 1 ] && [ "$1" = --version ]; then
  if [ -f scenario ] && [ "$(/bin/cat scenario)" = workspace ]; then
    /bin/pwd -P >> codex-version-workspaces
  fi
  exec /bin/cat "$CODEX_HOME/version"
fi
fixture_dir=$(cd -- "$(dirname -- "$0")" && /bin/pwd -P)
work_dir=$(/bin/pwd -P)
case "$work_dir" in
  "$fixture_dir"/*) [ -f scenario ] || exit 1 ;;
  *) exit 1 ;;
esac
[ "$#" = 4 ] && [ "$3" = app-server ] && [ "$4" = --stdio ] || exit 1
if [ -f scenario ] && [ "$(/bin/cat scenario)" = cli-model ]; then
  [ "$1" = --config ]
  [ "$2" = 'model=01-ai/yi-large' ]
else
  [ "$1" = -c ]
  [ "$2" = fixture=true ]
fi
[ "$SUBFLEET_CALLER" = worker ] && [ "$SUBFLEET_DEPTH" = 1 ] && [ -n "$SUBFLEET_SESSION_ID" ]
printf '%%s\n' "$$" >> codex-pids
GORACE=atexit_sleep_ms=0 CODEX_FIXTURE_PEER=1 exec %s -test.run='^TestCodexFixturePeer$'
`
	return nil, testfs.WriteExecutable(filepath.Join(h.dir, "codex-fixture"),
		fmt.Appendf(nil, wrapper, quote(native), quote(exe)))
}

// WorkdirRequest configures a private project for the peer.
type WorkdirRequest struct {
	// Scenario selects the peer behavior.
	Scenario string `json:"scenario"`
	// Files are initial project contents indexed by relative path.
	Files map[string]string `json:"files"`
}

// Workdir creates a project directory with optional files referenced by the peer.
func (h *Fixture) Workdir(_ context.Context, in WorkdirRequest) (any, error) {
	cwd, err := os.MkdirTemp(h.dir, "codex-project-")
	if err != nil {
		return nil, err
	}
	for name, content := range in.Files {
		if !filepath.IsLocal(name) {
			return nil, fmt.Errorf("invalid fixture path %q", name)
		}
		if err = os.MkdirAll(filepath.Dir(filepath.Join(cwd, name)), 0o700); err != nil {
			return nil, err
		}
		if err = harness.WriteFile(cwd, name, content); err != nil {
			return nil, err
		}
	}
	return map[string]string{"cwd": cwd}, os.WriteFile(filepath.Join(cwd, "scenario"), []byte(in.Scenario), 0o600)
}

// Version changes the private executable's reported version before a cold launch.
func (h *Fixture) Version(_ context.Context, in struct {
	Version string `json:"version"`
},
) (any, error) {
	return nil, os.WriteFile(filepath.Join(h.dir, "native", "version"), []byte(in.Version+"\n"), 0o600)
}

// Observe reports native requests and whether all recorded leaders were released.
func (*Fixture) Observe(_ context.Context, in struct {
	CWD           string `json:"cwd"`
	AwaitSteerAck bool   `json:"await_steer_ack"`
	AwaitRelease  bool   `json:"await_release"`
},
) (any, error) {
	if in.AwaitSteerAck {
		_, err := os.Stat(filepath.Join(in.CWD, codexSteerAck))
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(in.CWD, "codex-requests"))
	if err != nil {
		return nil, err
	}
	pids, err := os.ReadFile(filepath.Join(in.CWD, "codex-pids"))
	if err != nil {
		return nil, err
	}
	gone, err := harness.ProcessesGone(string(pids))
	if err != nil {
		return nil, err
	}
	if in.AwaitRelease && !gone {
		return nil, errors.New("Codex fixture process has not been released")
	}
	return map[string]any{"requests": strings.Fields(string(data)), "gone": gone}, nil
}
