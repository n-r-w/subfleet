//go:build integration

// Package acp provides the controlled standard ACP CLI peer and fixture helpers for E2E tests.
package acp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/n-r-w/subfleet/tests/internal/harness"
)

const (
	// PeerDispatchEnv enables the ACP peer subprocess entry point inside the test binary.
	PeerDispatchEnv = "ACP_FIXTURE_PEER"
	// ChildDispatchEnv enables the detached child subprocess entry point inside the test binary.
	ChildDispatchEnv = "ACP_FIXTURE_CHILD"

	requestsFile  = "acp-requests"
	pidsFile      = "acp-pids"
	childPidsFile = "acp-child-pids"
	scenarioFile  = "scenario"
	metaFile      = "acp-meta"
)

// Fixture owns the ACP fixture executable and project directories for one E2E case.
type Fixture struct {
	dir string
}

// New prepares fixture state for one test case without installing the executable yet.
func New(dir string) *Fixture {
	return &Fixture{dir: dir}
}

// Install writes the executable wrapper that launches TestACPFixturePeer as an ACP CLI.
func (f *Fixture) Install(_ context.Context, _ struct{}) (any, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }
	const wrapper = `#!/bin/sh
set -eu
if [ "$#" -ge 1 ] && [ "$1" = "--version" ]; then
  echo "custom-acp-cli build 99"
  exit 0
fi
[ -n "${SUBFLEET_CALLER:-}" ] && [ -n "${SUBFLEET_DEPTH:-}" ] && [ -n "${SUBFLEET_SESSION_ID:-}" ]
printf '%%s\n' "$$" >> acp-pids
GORACE=atexit_sleep_ms=0 ACP_FIXTURE_PEER=1 ACP_FIXTURE_EXE=%s exec %s -test.run='^TestACPFixturePeer$'
`
	content := fmt.Appendf(nil, wrapper, quote(exe), quote(exe))
	return nil, os.WriteFile(filepath.Join(f.dir, "acp-fixture"), content, 0o700)
}

// Workdir creates an isolated project directory configured with one ACP peer scenario.
func (f *Fixture) Workdir(_ context.Context, in struct {
	Scenario string `json:"scenario"`
},
) (any, error) {
	cwd, err := os.MkdirTemp(f.dir, "acp-project-")
	if err != nil {
		return nil, err
	}
	if err = os.WriteFile(filepath.Join(cwd, scenarioFile), []byte(in.Scenario), 0o600); err != nil {
		return nil, err
	}
	return map[string]string{"cwd": cwd}, nil
}

// Observe returns recorded JSON-RPC methods, metadata markers, and whether peer/child PIDs exited.
func (*Fixture) Observe(_ context.Context, in struct {
	CWD           string `json:"cwd"`
	AwaitMethod   string `json:"await_method"`
	AwaitRelease  bool   `json:"await_release"`
	CheckChildren bool   `json:"check_children"`
},
) (any, error) {
	reqsRaw, _ := os.ReadFile(filepath.Join(in.CWD, requestsFile))
	reqs := strings.Fields(string(reqsRaw))
	if in.AwaitMethod != "" && !strings.Contains(" "+strings.Join(reqs, " ")+" ", " "+in.AwaitMethod+" ") {
		return nil, fmt.Errorf("ACP fixture peer has not received %q yet", in.AwaitMethod)
	}
	metaRaw, _ := os.ReadFile(filepath.Join(in.CWD, metaFile))
	pidsRaw, err := os.ReadFile(filepath.Join(in.CWD, pidsFile))
	if err != nil {
		return nil, err
	}
	gone, err := harness.ProcessesGone(string(pidsRaw))
	if err != nil {
		return nil, err
	}
	childrenGone := true
	if in.CheckChildren {
		childRaw, childErr := os.ReadFile(filepath.Join(in.CWD, childPidsFile))
		if childErr != nil {
			return nil, childErr
		}
		childrenGone, err = harness.ProcessesGone(string(childRaw))
		if err != nil {
			return nil, err
		}
	}
	if in.AwaitRelease && (!gone || !childrenGone) {
		return nil, errors.New("ACP fixture peer or child process has not been released")
	}
	return map[string]any{
		"requests":      reqs,
		"meta":          strings.Fields(string(metaRaw)),
		"gone":          gone,
		"children_gone": childrenGone,
	}, nil
}
