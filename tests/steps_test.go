//go:build integration

package tests

import (
	"context"
	"encoding/json/jsontext"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/n-r-w/itestkit/v2"

	"github.com/n-r-w/subfleet/tests/internal/harness"
)

// prepareGitCheckout creates a nested starting directory and returns its repository's Git common directory.
func prepareGitCheckout(ctx context.Context, _ *runtimeCase, in struct {
	// Root is the pre-existing directory to initialize.
	Root string `json:"root"`
	// Branch sets the initial branch when a case asserts its name.
	Branch string `json:"branch"`
},
) (any, error) {
	if err := harness.InitCheckout(ctx, in.Root, in.Branch); err != nil {
		return nil, err
	}
	const nestedPrefix = "nested-"
	cwd, err := os.MkdirTemp(in.Root, nestedPrefix)
	const gitDirectory = ".git"
	return map[string]string{"cwd": cwd, "git_common_dir": filepath.Join(in.Root, gitDirectory)}, err
}

// stageGitFile copies the selected worktree file into the Git index.
func stageGitFile(ctx context.Context, _ *runtimeCase, in struct {
	// Root is the checkout whose index should be updated.
	Root string `json:"root"`
	// Path is the checkout-relative file to stage.
	Path string `json:"path"`
},
) (any, error) {
	return nil, harness.StageFile(ctx, in.Root, in.Path)
}

// addGitWorktree adds a sibling checkout prepared for the controlled Pi peer.
func addGitWorktree(ctx context.Context, _ *runtimeCase, in struct {
	Root      string `json:"root"`
	BeforeAck string `json:"before_ack"`
},
) (any, error) {
	const linkedSuffix = "-linked"
	cwd := in.Root + linkedSuffix
	if err := harness.AddWorktree(ctx, in.Root, cwd); err != nil {
		return nil, err
	}
	const fixtureMode = "before-ack"
	return map[string]string{"cwd": cwd}, harness.WriteFile(cwd, fixtureMode, in.BeforeAck+"\n")
}

// removeGitWorktree deletes the checkout without touching the parent repository.
func removeGitWorktree(ctx context.Context, _ *runtimeCase, in struct {
	Root string `json:"root"`
	CWD  string `json:"cwd"`
},
) (any, error) {
	return struct{}{}, harness.RemoveWorktree(ctx, in.Root, in.CWD)
}

// verify matches an intermediate response from another step using itestkit's JSON comparison.
func verify(_ context.Context, _ *runtimeCase, in struct {
	Actual      jsontext.Value `json:"actual"`
	Expected    jsontext.Value `json:"expected"`
	Mode        string         `json:"mode"`
	NotContains []string       `json:"not_contains"`
},
) (any, error) {
	for _, forbidden := range in.NotContains {
		if strings.Contains(string(in.Actual), forbidden) {
			return nil, fmt.Errorf("response contains forbidden text %q", forbidden)
		}
	}
	actual, err := itestkit.DecodeExpectedJSON(in.Actual)
	if err != nil {
		return nil, fmt.Errorf("decode actual: %w", err)
	}
	expected, err := itestkit.DecodeExpectedJSON(in.Expected)
	if err != nil {
		return nil, fmt.Errorf("decode expected: %w", err)
	}
	const partial = "partial"
	switch in.Mode {
	case "":
		return nil, itestkit.MatchExpectedJSON(expected, actual, itestkit.MatchModeExact)
	case partial:
		return nil, itestkit.MatchExpectedJSON(expected, actual, itestkit.MatchModePartial)
	default:
		return nil, fmt.Errorf("unsupported comparison mode %q", in.Mode)
	}
}
