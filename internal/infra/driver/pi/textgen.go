package pi

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/uuid"

	domaintextgen "github.com/n-r-w/subfleet/internal/domain/textgen"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/launch"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	textgenuc "github.com/n-r-w/subfleet/internal/usecase/textgen"
)

// Pi text generation excludes local context, tools and extensions; only shadows keep sessions.
const (
	shadowSessionDir = "--session-dir"
	draftName        = "Pi draft"
	draftTempPrefix  = "subfleet-pi-draft-"
	// JSON events include the input, deltas and repeated snapshots of the answer.
	draftStdoutLimit  = 16 << 20
	draftMode         = "--mode"
	draftJSON         = "json"
	draftText         = "text"
	draftFinal        = "final_answer"
	draftCommentary   = "commentary"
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
	return draft.Generate(ctx, req.Prompt)
}

// OpenShadow reserves an isolated working directory for a stable prompt cache identity.
func (*Service) OpenShadow(_ context.Context, req textgenuc.Request) (textgenuc.Shadow, error) {
	return openTextSession(req, true)
}

// openTextSession keeps launch options stable without resuming prior replies.
func openTextSession(req textgenuc.Request, cacheable bool) (textgenuc.Shadow, error) {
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
		draftPrint, draftMode, draftJSON, draftNoTools, draftNoMCP, draftNoExtensions, draftNoSkills,
		draftNoTemplates, draftNoContext, draftNoApprove, draftSystemPrompt, req.SystemPrompt,
	}
	if model := req.Model.OrEmpty(); model != "" {
		args = append(args, launch.ArgModel, model)
	}
	if thinking := req.Thinking.OrEmpty(); thinking != "" {
		args = append(args, launch.ArgThinking, thinking)
	}

	env := proc.LaunchEnvironment(nil, req.Backend.Env, nil)
	if cacheable {
		id, idErr := uuid.NewRandom()
		if idErr != nil {
			cleanup()
			return textgenuc.Shadow{}, idErr
		}
		// An explicit empty source suppresses Pi's independent APPEND_SYSTEM.md discovery.
		args = append(args, launch.ArgAppendPrompt, "", launch.ArgSessionID, id.String())
	} else {
		args = slices.Insert(args, 1, draftNoSession)
	}
	generate := func(ctx context.Context, input string) (string, error) {
		turnArgs := args
		if cacheable {
			// Keep Pi's cache key but isolate session discovery from every previous reply.
			store, storeErr := os.MkdirTemp(dir, "turn-")
			if storeErr != nil {
				return "", fmt.Errorf("prepare Pi draft storage: %w", storeErr)
			}
			defer func() {
				if rmErr := os.RemoveAll(store); rmErr != nil {
					slog.Warn("remove Pi draft storage", "error", rmErr)
				}
			}()
			turnArgs = append(slices.Clone(args), shadowSessionDir, store)
		}
		stdout, stderr, runErr := proc.RunWithStdinStdout(
			ctx, draftName, binary, dir, turnArgs, env, input, draftStdoutLimit+1,
		)
		var answer string
		if runErr == nil {
			answer, runErr = draftAnswer(stdout)
		}
		if runErr != nil {
			return "", &domaintextgen.CommandError{
				Cause:      runErr,
				Diagnostic: "",
				Stderr:     stderr,
			}
		}
		return answer, nil
	}

	return textgenuc.Shadow{
		Generate: generate,
		Close:    cleanup,
	}, nil
}

// draftAnswer uses the last completed assistant message, not deltas or earlier attempts.
func draftAnswer(stdout string) (string, error) {
	if len(stdout) > draftStdoutLimit {
		return "", errors.New("output exceeded Pi draft event stream capture limit")
	}
	var last jsontext.Value
	for line := range strings.Lines(stdout) {
		event, ok := framing.DecodeEnvelope([]byte(line))
		if !ok || event.Type != framing.EventMessageEnd {
			continue
		}
		var header struct {
			Role string `json:"role"` // Native message author.
		}
		if err := json.Unmarshal(event.Message, &header); err != nil {
			return "", fmt.Errorf("decode Pi draft message: %w", err)
		}
		if header.Role == framing.RoleAssistant {
			last = event.Message
		}
	}
	if last == nil {
		return "", errors.New("missing Pi draft assistant message")
	}
	return draftMessageText(last)
}

// draftMessageText prefers explicit final blocks and preserves unphased providers' multiline output.
func draftMessageText(last jsontext.Value) (string, error) {
	var message struct {
		StopReason   string `json:"stopReason"`   // Native completion status.
		ErrorMessage string `json:"errorMessage"` // Provider diagnostic.
		// Content preserves the order of the model's output blocks.
		Content []struct {
			Type      string `json:"type"`          // Native block kind.
			Text      string `json:"text"`          // Visible prose.
			Signature string `json:"textSignature"` // Optional provider metadata.
		} `json:"content"`
	}
	if err := json.Unmarshal(last, &message); err != nil {
		return "", fmt.Errorf("decode Pi draft assistant: %w", err)
	}
	if framing.FailedAssistant(message.StopReason) {
		return "", fmt.Errorf("failed Pi draft (%s): %s", message.StopReason, message.ErrorMessage)
	}
	var final, plain []string
	for _, block := range message.Content {
		if block.Type != draftText {
			continue
		}
		// Only some providers encode a phase in the otherwise opaque signature.
		var signature struct {
			Phase string `json:"phase"` // Distinguishes interim prose from the final reply.
		}
		if err := json.Unmarshal([]byte(block.Signature), &signature); err == nil {
			switch signature.Phase {
			case draftCommentary:
				continue
			case draftFinal:
				final = append(final, block.Text)
				continue
			}
		}
		plain = append(plain, block.Text)
	}
	if len(final) == 0 {
		final = plain
	}
	answer := strings.TrimSpace(strings.Join(final, "\n"))
	if answer == "" {
		return "", errors.New("missing Pi draft answer")
	}
	return answer, nil
}
