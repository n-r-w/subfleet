package codex

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	domaintextgen "github.com/n-r-w/subfleet/internal/domain/textgen"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/launch"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	textgenuc "github.com/n-r-w/subfleet/internal/usecase/textgen"
)

// Codex text generation runs read-only without user config or project context.
const (
	shadowJSON           = "--json"
	shadowResume         = "resume"
	shadowStarted        = "thread.started"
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
	draft, err := openTextSession(req, false)
	if err != nil {
		return "", err
	}
	defer draft.Close()
	return draft.Append(ctx, req.Prompt)
}

// OpenShadow reserves an isolated working directory for a resumable conversation.
func (*Service) OpenShadow(_ context.Context, req textgenuc.Request) (textgenuc.Shadow, error) {
	return openTextSession(req, true)
}

// openTextSession freezes launch options and keeps native history only for shadow epochs.
func openTextSession(req textgenuc.Request, persistent bool) (textgenuc.Shadow, error) {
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
		draftExec, draftSandbox, launch.ReadOnly, draftIgnoreUser, draftIgnoreRules,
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
	if persistent {
		args = append(args, shadowJSON)
	} else {
		args = slices.Insert(args, 1, draftEphemeral)
	}
	args = append(args, draftOutput, outFile)
	return textgenuc.Shadow{
		Append: textTurn(binary, dir, outFile, req.SystemPrompt, args, env, persistent),
		Close:  cleanup,
	}, nil
}

// textTurn binds each resumed request to the exact thread reported on the first turn.
func textTurn(
	binary, dir, outFile, system string,
	args, env []string,
	persistent bool,
) func(context.Context, string) (string, error) {
	thread := ""
	return func(ctx context.Context, delta string) (string, error) {
		turnArgs := slices.Clone(args)
		input := delta
		if thread == "" {
			input = system + draftPromptSeparator + delta
		} else {
			turnArgs = append(turnArgs, shadowResume, thread)
			// A failed or empty turn must never return the previous suggestion.
			if err := os.Remove(outFile); err != nil {
				return "", err
			}
		}
		turnArgs = append(turnArgs, draftStdin)
		stdout, stderr, err := proc.RunWithStdinStdout(
			ctx,
			draftName,
			binary,
			dir,
			turnArgs,
			env,
			input,
			draftStdoutLimit,
		)
		if err != nil {
			return "", &domaintextgen.CommandError{
				Cause:      err,
				Diagnostic: "",
				Stderr:     stderr,
			}
		}

		if persistent {
			id, parseErr := shadowThread(stdout)
			if parseErr != nil || thread != "" && thread != id {
				return "", &domaintextgen.CommandError{
					Cause:      errors.Join(errors.New("invalid Codex shadow thread"), parseErr),
					Diagnostic: "",
					Stderr:     stderr,
				}
			}
			thread = id
		}
		output, err := readBoundedOutput(outFile, draftStdoutLimit)
		if err != nil {
			return "", fmt.Errorf("read Codex draft output: %w", err)
		}
		if text := strings.TrimSpace(string(output)); text != "" {
			return text, nil
		}
		if persistent {
			return "", errors.New("missing Codex shadow reply")
		}
		return strings.TrimSpace(stdout), nil
	}
}

// shadowThread reads the initial thread event rather than guessing the latest session.
func shadowThread(stdout string) (string, error) {
	for line := range strings.SplitSeq(stdout, "\n") {
		var event struct {
			Type   string `json:"type"`      // Event discriminator.
			Thread string `json:"thread_id"` // Native resume identifier.
		}
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			return "", err
		}
		if event.Type == shadowStarted && event.Thread != "" {
			return event.Thread, nil
		}
	}
	return "", errors.New("missing Codex thread identifier")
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
