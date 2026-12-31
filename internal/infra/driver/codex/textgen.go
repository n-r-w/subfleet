package codex

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	domaintextgen "github.com/n-r-w/subfleet/internal/domain/textgen"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/launch"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	textgenuc "github.com/n-r-w/subfleet/internal/usecase/textgen"
)

// Codex's one-shot flags select an ephemeral read-only run with no user or project context.
const (
	draftName            = "Codex draft"
	draftTempPrefix      = "subfleet-codex-draft-"
	draftOutputFile      = "out.txt"
	draftStdoutLimit     = 64 << 10
	draftExec            = "exec"
	draftEphemeral       = "--ephemeral"
	draftSandbox         = "--sandbox"
	draftIgnoreUser      = "--ignore-user-config"
	draftIgnoreRules     = "--ignore-rules"
	draftNoSubagents     = "--no-subagents"
	draftSkipRepo        = "--skip-git-repo-check"
	draftColor           = "--color"
	draftColorNever      = "never"
	draftConfig          = "-c"
	draftNoProjectDoc    = "project_doc_max_bytes=0"
	draftWorkdir         = "-C"
	draftModel           = "-m"
	draftOutput          = "-o"
	draftStdin           = "-"
	draftPromptSeparator = "\n\n"
)

// GenerateText runs a one-shot draft without opening a coding session.
func (*Service) GenerateText(ctx context.Context, req textgenuc.Request) (string, error) {
	overrides, err := launch.Env(req.Backend)
	if err != nil {
		return "", err
	}
	binary, err := proc.LookPath(req.Backend.Bin, overrides)
	if err != nil {
		return "", err
	}
	binary, err = filepath.Abs(binary)
	if err != nil {
		return "", fmt.Errorf("resolve Codex draft executable: %w", err)
	}
	dir, err := os.MkdirTemp("", draftTempPrefix)
	if err != nil {
		return "", fmt.Errorf("prepare Codex draft directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()

	outFile := filepath.Join(dir, draftOutputFile)
	args := []string{
		draftExec, draftEphemeral, draftSandbox, launch.ReadOnly, draftIgnoreUser, draftIgnoreRules,
		draftNoSubagents, draftSkipRepo, draftColor, draftColorNever, draftConfig, draftNoProjectDoc, draftWorkdir, dir,
	}
	if model := req.Model.OrEmpty(); model != "" {
		args = append(args, draftModel, model)
	}
	if thinking := req.Thinking.OrEmpty(); thinking != "" {
		args = append(args, draftConfig, launch.EffortKey+"="+thinking)
	}
	args = append(args, draftOutput, outFile, draftStdin)
	env := proc.LaunchEnvironment(nil, overrides, nil)
	input := req.SystemPrompt + draftPromptSeparator + req.Prompt
	stdout, stderr, err := proc.RunWithStdinStdout(ctx, draftName, binary, dir, args, env, input, draftStdoutLimit)
	if err != nil {
		return "", &domaintextgen.CommandError{
			Cause:      err,
			Diagnostic: "",
			Stderr:     stderr,
		}
	}
	output, err := readBoundedOutput(outFile, draftStdoutLimit)
	if err != nil {
		return "", fmt.Errorf("read Codex draft output: %w", err)
	}
	if text := strings.TrimSpace(string(output)); text != "" {
		return text, nil
	}
	return strings.TrimSpace(stdout), nil
}

// readBoundedOutput reads up to limit bytes from path, returning nil when the file does not exist.
func readBoundedOutput(path string, limit int64) ([]byte, error) {
	//nolint:gosec // The file path is fixed within the private draft directory.
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer func() { _ = file.Close() }()
	return io.ReadAll(io.LimitReader(file, limit))
}
