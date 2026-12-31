// Package textgen defines shared domain values and output cleanup for isolated one-shot text generation.
package textgen

import (
	"errors"
	"strings"

	"github.com/samber/mo"
)

// Wrappers and delimiters stripped during one-shot model output normalization.
const (
	markdownFence     = "```"
	thinkOpen         = "<think>"
	thinkClose        = "</think>"
	unicodeThinkOpen  = "◁think▷"
	unicodeThinkClose = "◁/think▷"
)

// ErrNoBackend indicates that no eligible configured backend is available to run one-shot text generation.
var ErrNoBackend = errors.New("no text generation backend is available")

// Backend describes an eligible configured backend and its current availability status.
type Backend struct {
	Name              string            // Configured backend name.
	Available         bool              // The configured installation passed live availability checks.
	Diagnostic        mo.Option[string] // Raw availability failure diagnostic when unavailable.
	DisplayDiagnostic mo.Option[string] // Concise user-facing availability diagnostic when unavailable.
}

// Prompt supplies the selection, instructions, and bounded input for one isolated text generation call.
type Prompt struct {
	Backend      string            // Explicit backend name, or empty for automatic selection.
	Model        mo.Option[string] // Optional model override.
	Thinking     mo.Option[string] // Optional thinking/reasoning tier override.
	SystemPrompt string            // System instructions governing the generated output.
	Input        string            // Bounded user input passed to the backend.
}

// Completion carries generated text and the name of the selected backend installation.
type Completion struct {
	Text    string // Raw text returned by the backend.
	Backend string // Selected backend installation name, preserved on execution failures.
}

// CommandError associates a one-shot CLI failure with its captured diagnostics.
type CommandError struct {
	Cause      error  // Underlying execution or protocol failure usable with errors.Is.
	Diagnostic string // Optional user-facing provider diagnostic distinct from internal Cause wrappers and Stderr.
	Stderr     string // Captured CLI stderr diagnostic, without normalization.
}

// Error reports the underlying failure and any captured stderr diagnostic.
func (e *CommandError) Error() string {
	const separator = ": "
	if e.Cause == nil {
		if e.Stderr != "" {
			return e.Stderr
		}
		return e.Diagnostic
	}
	if e.Stderr == "" {
		return e.Cause.Error()
	}
	return e.Cause.Error() + separator + e.Stderr
}

// Unwrap exposes the underlying failure for errors.Is and errors.As checks.
func (e *CommandError) Unwrap() error { return e.Cause }

// CleanOutput normalizes line endings and removes leading reasoning blocks and outer Markdown fences.
func CleanOutput(text string) string {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	text = stripLeadingReasoning(text)
	text = stripOuterFence(text)
	return stripLeadingReasoning(text)
}

// stripLeadingReasoning removes a leading model reasoning block while preserving the final reply.
func stripLeadingReasoning(text string) string {
	for _, pair := range [2][2]string{
		{thinkOpen, thinkClose},
		{unicodeThinkOpen, unicodeThinkClose},
	} {
		body, ok := strings.CutPrefix(text, pair[0])
		if !ok {
			continue
		}
		_, after, closed := strings.Cut(body, pair[1])
		if closed {
			return strings.TrimSpace(after)
		}
		return text
	}
	return text
}

// stripOuterFence removes a surrounding model-added Markdown fence while retaining embedded Markdown.
func stripOuterFence(text string) string {
	text = strings.TrimSpace(text)
	opening, body, multiline := strings.Cut(text, "\n")
	if !multiline || !strings.HasPrefix(opening, markdownFence) {
		return text
	}
	closing := strings.LastIndexByte(body, '\n')
	if closing >= 0 && strings.TrimSpace(body[closing+1:]) == markdownFence {
		return strings.TrimSpace(body[:closing])
	}
	return text
}
