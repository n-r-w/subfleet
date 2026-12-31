// Package promptsuggestion defines preferences for suggesting the next user prompt.
package promptsuggestion

import (
	"github.com/n-r-w/subfleet/internal/domain/settings"
	"github.com/n-r-w/subfleet/internal/domain/textgen"
)

// Namespace registers shared settings for automatic prompt suggestion generation.
const Namespace = settings.Namespace("chat.suggestion")

// Field keys identify individual prompt suggestion preferences.
const (
	FieldEnabled = textgen.FieldEnabled
	FieldBackend = textgen.FieldBackend
	FieldPrompt  = "prompt"
)

// DefaultPrompt asks for a draft in the user's voice rather than an assistant reply.
const DefaultPrompt = "Write one short prompt the user might send next, in the language of the conversation. " +
	"Return only the prompt, without quotes or commentary."

// Maximum length of the project-overridable system prompt.
const maxPromptLength = 16384

// NamespaceSpec returns the shared settings schema for automatic prompt suggestion generation.
func NamespaceSpec() settings.NamespaceSpec {
	return settings.NamespaceSpec{
		Namespace: Namespace,
		Fields: append(textgen.GlobalFields(), settings.FieldSpec{
			Key:                  FieldPrompt,
			Kind:                 settings.KindString,
			Default:              settings.StringValue(DefaultPrompt),
			AllowProjectOverride: true,
			AllowEmpty:           false,
			MaxLength:            maxPromptLength,
		}),
	}
}

// Settings holds the effective resolved preferences for automatic prompt suggestion generation.
type Settings struct {
	Enabled  bool   // Generate suggestions after managed turns settle.
	Backend  string // Explicit configured backend name, or empty for automatic selection.
	Model    string // Explicit model override, or empty for backend default.
	Thinking string // Explicit thinking effort override, or empty for backend default.
	Prompt   string // System prompt for the suggestion session.
}

// DecodeSettings extracts effective prompt suggestion preferences from a resolved namespace.
func DecodeSettings(resolved settings.ResolvedNamespace) Settings {
	enabled, _ := resolved.Bool(FieldEnabled)
	backend, _ := resolved.String(FieldBackend)
	model, _ := resolved.String(textgen.FieldModel)
	thinking, _ := resolved.String(textgen.FieldThinking)
	prompt, _ := resolved.String(FieldPrompt)
	return Settings{
		Enabled:  enabled,
		Backend:  backend,
		Model:    model,
		Thinking: thinking,
		Prompt:   prompt,
	}
}
