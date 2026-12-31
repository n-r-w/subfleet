package pi

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/uuid"

	domaintextgen "github.com/n-r-w/subfleet/internal/domain/textgen"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/launch"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	textgenuc "github.com/n-r-w/subfleet/internal/usecase/textgen"
)

// Pi text generation excludes local context, tools and extensions; only shadows keep sessions.
const (
	shadowSessionDir  = "--session-dir"
	draftName         = "Pi draft"
	draftTempPrefix   = "subfleet-pi-draft-"
	draftStdoutLimit  = 64 << 10
	draftPrint        = "--print"
	draftNoSession    = "--no-session"
	draftNoTools      = "--no-tools"
	draftNoMCP        = "--no-mcp"
	draftNoExtensions = "--no-extensions"
	draftNoSkills     = "--no-skills"
	draftNoTemplates  = "--no-prompt-templates"
	draftNoContext    = "--no-context-files"
	draftNoApprove    = "--no-approve"
	draftSystemPrompt = "--system-prompt"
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
	binary, err := proc.LookPath(req.Backend.Bin, req.Backend.Env)
	if err != nil {
		return textgenuc.Shadow{}, err
	}
	binary, err = filepath.Abs(binary)
	if err != nil {
		return textgenuc.Shadow{}, fmt.Errorf("resolve Pi draft executable: %w", err)
	}
	dir, err := os.MkdirTemp("", draftTempPrefix)
	if err != nil {
		return textgenuc.Shadow{}, fmt.Errorf("prepare Pi draft directory: %w", err)
	}

	cleanup := func() {
		if rmErr := os.RemoveAll(dir); rmErr != nil {
			slog.Warn("remove isolated text generation directory", "error", rmErr)
		}
	}
	args := []string{
		draftPrint, draftNoTools, draftNoMCP, draftNoExtensions, draftNoSkills,
		draftNoTemplates, draftNoContext, draftNoApprove, draftSystemPrompt, req.SystemPrompt,
	}
	if model := req.Model.OrEmpty(); model != "" {
		args = append(args, launch.ArgModel, model)
	}
	if thinking := req.Thinking.OrEmpty(); thinking != "" {
		args = append(args, launch.ArgThinking, thinking)
	}

	env := proc.LaunchEnvironment(nil, req.Backend.Env, nil)
	if persistent {
		id, idErr := uuid.NewRandom()
		if idErr != nil {
			cleanup()
			return textgenuc.Shadow{}, idErr
		}
		// An explicit empty source suppresses Pi's independent APPEND_SYSTEM.md discovery.
		args = append(args, launch.ArgAppendPrompt, "", shadowSessionDir, dir, launch.ArgSessionID, id.String())
	} else {
		args = slices.Insert(args, 1, draftNoSession)
	}
	appendTurn := func(ctx context.Context, delta string) (string, error) {
		stdout, stderr, runErr := proc.RunWithStdinStdout(
			ctx, draftName, binary, dir, args, env, delta, draftStdoutLimit,
		)
		if runErr != nil {
			return "", &domaintextgen.CommandError{
				Cause:      runErr,
				Diagnostic: "",
				Stderr:     stderr,
			}
		}
		return strings.TrimSpace(stdout), nil
	}

	return textgenuc.Shadow{
		Append: appendTurn,
		Close:  cleanup,
	}, nil
}
