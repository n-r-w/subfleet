package pi

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	domaintextgen "github.com/n-r-w/subfleet/internal/domain/textgen"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/launch"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	textgenuc "github.com/n-r-w/subfleet/internal/usecase/textgen"
)

// Pi's one-shot flags prevent local context, tools, extensions, and sessions from being loaded.
const (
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
	binary, err := proc.LookPath(req.Backend.Bin, req.Backend.Env)
	if err != nil {
		return "", err
	}
	binary, err = filepath.Abs(binary)
	if err != nil {
		return "", fmt.Errorf("resolve Pi draft executable: %w", err)
	}
	dir, err := os.MkdirTemp("", draftTempPrefix)
	if err != nil {
		return "", fmt.Errorf("prepare Pi draft directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()

	args := []string{
		draftPrint, draftNoSession, draftNoTools, draftNoMCP, draftNoExtensions, draftNoSkills,
		draftNoTemplates, draftNoContext, draftNoApprove, draftSystemPrompt, req.SystemPrompt,
	}
	if model := req.Model.OrEmpty(); model != "" {
		args = append(args, launch.ArgModel, model)
	}
	if thinking := req.Thinking.OrEmpty(); thinking != "" {
		args = append(args, launch.ArgThinking, thinking)
	}
	env := proc.LaunchEnvironment(nil, req.Backend.Env, nil)
	stdout, stderr, err := proc.RunWithStdinStdout(
		ctx, draftName, binary, dir, args, env, req.Prompt, draftStdoutLimit,
	)
	if err != nil {
		return "", &domaintextgen.CommandError{
			Cause:      err,
			Diagnostic: "",
			Stderr:     stderr,
		}
	}
	return strings.TrimSpace(stdout), nil
}
