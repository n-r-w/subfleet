package gitworktree

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// Setup execution limits and environment names.
const (
	defaultSetupTimeout = 5 * time.Minute
	setupPreviewLimit   = 4096
	setupDirectoryMode  = 0o700
	setupOutputMode     = 0o600
	setupShell          = "/bin/sh"
	shellCommandFlag    = "-c"
	setupRootEnv        = "SUBFLEET_ROOT_PATH="
	setupWorktreeEnv    = "SUBFLEET_WORKTREE_PATH=" //nolint:gosec // G101: environment key, not a credential.
	setupBranchEnv      = "SUBFLEET_BRANCH="
	setupProjectEnv     = "SUBFLEET_PROJECT_NAME="
)

// SetupScriptParams describes a shell setup script and its output file.
type SetupScriptParams struct {
	// Script is the multiline shell body.
	Script string
	// RootPath is the main checkout directory.
	RootPath string
	// WorktreePath is the new checkout and script working directory.
	WorktreePath string
	// Branch is the checked-out branch.
	Branch string
	// ProjectName is the registered project name.
	ProjectName string
	// OutputPath is the private new output file for the operation.
	OutputPath string
}

// SetupScriptResult summarizes the full output stored on disk.
type SetupScriptResult struct {
	// OutputBytes counts bytes written to the output file.
	OutputBytes int64
	// OutputPreview contains a bounded prefix of the output.
	OutputPreview string
}

// RunSetupScript runs the operator's shell script in its own process group and retains complete output.
func (s *Service) RunSetupScript(ctx context.Context, params SetupScriptParams) (_ SetupScriptResult, err error) {
	ctx, cancel := context.WithTimeout(ctx, s.setupTimeout)
	defer cancel()
	if ctxErr := ctx.Err(); ctxErr != nil {
		return SetupScriptResult{}, ctxErr
	}
	if mkdirErr := os.MkdirAll(filepath.Dir(params.OutputPath), setupDirectoryMode); mkdirErr != nil {
		return SetupScriptResult{}, fmt.Errorf("create setup output directory: %w", mkdirErr)
	}
	file, err := os.OpenFile(params.OutputPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, setupOutputMode)
	if err != nil {
		return SetupScriptResult{}, fmt.Errorf("open setup output: %w", err)
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	writer := &setupOutput{
		file:    file,
		bytes:   0,
		preview: nil,
	}
	//nolint:gosec // G204: setup scripts are explicitly authored by the local operator and run unchanged.
	cmd := exec.CommandContext(ctx, setupShell, shellCommandFlag, params.Script)
	cmd.Dir = params.WorktreePath
	cmd.Env = sanitizedEnv(cmd.Environ(), []string{
		setupRootEnv + params.RootPath, setupWorktreeEnv + params.WorktreePath,
		setupBranchEnv + params.Branch, setupProjectEnv + params.ProjectName,
	})
	killProcessGroupOnCancel(cmd)
	// A shared writer makes os/exec combine both streams without concurrent writes.
	cmd.Stdout, cmd.Stderr = writer, writer
	err = cmd.Run()
	if err = errors.Join(err, ctx.Err()); err != nil {
		err = fmt.Errorf("run setup script: %w", err)
	}
	return SetupScriptResult{
		OutputBytes:   writer.bytes,
		OutputPreview: string(writer.preview),
	}, err
}

// setupOutput writes all output to disk while retaining only a bounded prefix in memory.
type setupOutput struct {
	// file holds the full byte stream.
	file *os.File
	// bytes counts bytes successfully written to disk.
	bytes int64
	// preview holds the initial bytes for the operation summary.
	preview []byte
}

// Write records the bytes successfully written to the output file.
func (w *setupOutput) Write(p []byte) (int, error) {
	n, err := w.file.Write(p)
	w.bytes += int64(n)
	w.preview = append(w.preview, p[:min(n, setupPreviewLimit-len(w.preview))]...)
	return n, err
}
