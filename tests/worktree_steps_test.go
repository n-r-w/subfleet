//go:build integration

package tests

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"

	"github.com/n-r-w/subfleet/tests/internal/harness"
	"github.com/n-r-w/subfleet/tests/internal/operator"
)

// awaitWorktree polls the public operation resource until it reaches the requested state.
func awaitWorktree(ctx context.Context, h *runtimeCase, in struct {
	// OperationID identifies the provision admitted by a prior API step.
	OperationID string `json:"operation_id"`
	// Status is the terminal value expected by the scenario.
	Status string `json:"status"`
},
) (any, error) {
	const path = "/api/v1/web/worktree-operations/"
	out, err := callHTTP(ctx, h, operator.Request{
		Method:     http.MethodGet,
		Path:       path + url.PathEscape(in.OperationID),
		Project:    "",
		Task:       "",
		Worktree:   "",
		Part:       "",
		Item:       "",
		Token:      "",
		RawQuery:   "",
		Query:      nil,
		Host:       "",
		Headers:    nil,
		Images:     nil,
		ImageWidth: 0,
		Body:       nil,
	})
	if err != nil {
		return nil, err
	}
	response, ok := out.(map[string]any)
	if !ok {
		return nil, errors.New("invalid worktree operation response")
	}
	body, ok := response["body"].(map[string]any)
	if !ok || body["status"] != in.Status {
		return nil, fmt.Errorf("waiting for worktree operation %q to reach %q: %v", in.OperationID, in.Status, response)
	}
	return response, nil
}

// worktreeGit manipulates or observes test-owned repositories using local file transport only.
func worktreeGit(ctx context.Context, h *runtimeCase, in struct {
	// CWD is the test-owned working directory for Git.
	CWD string `json:"cwd"`
	// Args supply the exact fixture operation or observation.
	Args []string `json:"args"`
	// AllowFailure returns a Git failure as data for fixture assertions.
	AllowFailure bool `json:"allow_failure"`
},
) (any, error) {
	if err := requireFixturePath(h, in.CWD); err != nil {
		return nil, err
	}
	const configFlag, deny, fileOnly = "-c", "protocol.allow=never", "protocol.file.allow=always"
	args := append([]string{configFlag, deny, configFlag, fileOnly}, in.Args...)
	output, err := harness.GitOutput(ctx, in.CWD, args...)
	if err != nil && !in.AllowFailure {
		return nil, err
	}
	return map[string]any{"output": output, "succeeded": err == nil}, nil
}

// worktreeFile verifies fixture content and can simulate an external filesystem deletion.
func worktreeFile(ctx context.Context, h *runtimeCase, in struct {
	// Path locates the file or directory under the case fixture.
	Path string `json:"path"`
	// Name optionally identifies a file inside Path.
	Name string `json:"name"`
	// Remove simulates deletion outside Subfleet.
	Remove bool `json:"remove"`
},
) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	full := filepath.Join(in.Path, in.Name)
	if err := requireFixturePath(h, full); err != nil {
		return nil, err
	}
	if in.Remove {
		return struct{}{}, os.RemoveAll(full)
	}
	info, err := os.Stat(full)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]any{"exists": false}, nil
	}
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return map[string]any{"exists": true, "directory": true}, nil
	}
	data, err := os.ReadFile(full)
	return map[string]any{"exists": true, "directory": false, "content": string(data)}, err
}

// worktreeAlias simulates an externally replaced checkout without altering the parked directory.
func worktreeAlias(ctx context.Context, h *runtimeCase, in struct {
	// Path is the registered fixture checkout being redirected.
	Path string `json:"path"`
	// Target is the other fixture location reached through the symlink.
	Target string `json:"target"`
	// Undo restores the original checkout after the refusal.
	Undo bool `json:"undo"`
},
) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := requireFixturePath(h, in.Path); err != nil {
		return nil, err
	}
	if err := requireFixturePath(h, in.Target); err != nil {
		return nil, err
	}
	const parkedSuffix = ".parked"
	parked := in.Path + parkedSuffix
	if in.Undo {
		if err := os.Remove(in.Path); err != nil {
			return nil, err
		}
		return struct{}{}, os.Rename(parked, in.Path)
	}
	if err := os.Rename(in.Path, parked); err != nil {
		return nil, err
	}
	if err := os.Symlink(in.Target, in.Path); err != nil {
		return nil, errors.Join(err, os.Rename(parked, in.Path))
	}
	return struct{}{}, nil
}

// requireFixturePath prevents local Git and file probes from targeting the user's workspace.
func requireFixturePath(h *runtimeCase, path string) error {
	root := filepath.Dir(h.daemon.StateDir())
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return err
	}
	if !filepath.IsLocal(rel) || rel == "." {
		return errors.New("worktree fixture path must be inside the test directory")
	}
	return nil
}
