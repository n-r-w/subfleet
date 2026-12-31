package codex

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	domaintextgen "github.com/n-r-w/subfleet/internal/domain/textgen"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/launch"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	textgenuc "github.com/n-r-w/subfleet/internal/usecase/textgen"
)

// Codex text generation runs read-only without user config or project context.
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
func (s *Service) GenerateText(ctx context.Context, req textgenuc.Request) (string, error) {
	draft, err := s.OpenShadow(ctx, req)
	if err != nil {
		return "", err
	}
	defer draft.Close()
	return draft.Generate(ctx, req.Prompt)
}

// OpenShadow keeps a stable working directory but never resumes a Codex thread.
func (*Service) OpenShadow(_ context.Context, req textgenuc.Request) (textgenuc.Shadow, error) {
	overrides, err := launch.Env(req.Backend)
	if err != nil {
		return textgenuc.Shadow{}, err
	}
	binary, err := proc.LookPath(req.Backend.Bin, overrides)
	if err != nil {
		return textgenuc.Shadow{}, err
	}
	binary, err = filepath.Abs(binary)
	if err != nil {
		return textgenuc.Shadow{}, fmt.Errorf("resolve Codex draft executable: %w", err)
	}
	dir, err := os.MkdirTemp("", draftTempPrefix)
	if err != nil {
		return textgenuc.Shadow{}, fmt.Errorf("prepare Codex draft directory: %w", err)
	}

	cleanup := func() {
		if rmErr := os.RemoveAll(dir); rmErr != nil {
			slog.Warn("remove isolated text generation directory", "error", rmErr)
		}
	}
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

	env := proc.LaunchEnvironment(nil, overrides, nil)
	outFile := filepath.Join(dir, draftOutputFile)
	args = append(args, draftOutput, outFile, draftStdin)
	generate := func(ctx context.Context, input string) (string, error) {
		// A missing output file must never return the previous suggestion.
		if removeErr := os.Remove(outFile); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			return "", fmt.Errorf("clear Codex draft output: %w", removeErr)
		}
		stdout, stderr, runErr := proc.RunWithStdinStdout(
			ctx, draftName, binary, dir, args, env, req.SystemPrompt+draftPromptSeparator+input, draftStdoutLimit,
		)
		if runErr != nil {
			return "", &domaintextgen.CommandError{
				Cause:      runErr,
				Diagnostic: "",
				Stderr:     stderr,
			}
		}
		output, readErr := readBoundedOutput(outFile, draftStdoutLimit)
		if readErr != nil {
			return "", fmt.Errorf("read Codex draft output: %w", readErr)
		}
		if text := strings.TrimSpace(string(output)); text != "" {
			return text, nil
		}
		return strings.TrimSpace(stdout), nil
	}
	return textgenuc.Shadow{
		Generate: generate,
		Close:    cleanup,
	}, nil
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
