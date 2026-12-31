// Package chattitle defines settings, prompt preparation, output normalization, and failure types for chat titles.
package chattitle

import "github.com/n-r-w/subfleet/internal/domain/settings"

// Namespace registers shared settings for automatic chat title generation.
const Namespace = settings.Namespace("chat.title")

// Field keys identify individual chat title preferences.
const (
	FieldEnabled      = "enabled"
	FieldBackend      = "backend"
	FieldModel        = "model"
	FieldThinking     = "thinking"
	FieldInstructions = "instructions"
)

// DefaultInstructions guides the model toward short, scannable titles in the user's language.
const DefaultInstructions = "Write a concise, scannable title (3 to 7 words) capturing the user's main intent " +
	"in the same language as the prompt. Focus on the concrete task or problem rather than generic greetings."

// Maximum lengths for chat title string preferences.
const (
	maxBackendLength      = 128
	maxModelLength        = 256
	maxThinkingLength     = 64
	maxInstructionsLength = 16384
)

// NamespaceSpec returns the shared settings schema for automatic chat title generation.
func NamespaceSpec() settings.NamespaceSpec {
	return settings.NamespaceSpec{
		Namespace: Namespace,
		Fields: []settings.FieldSpec{
			{
				Key:                  FieldEnabled,
				Kind:                 settings.KindBool,
				Default:              settings.BoolValue(false),
				AllowProjectOverride: false,
				AllowEmpty:           false,
				MaxLength:            0,
			},
			{
				Key:                  FieldBackend,
				Kind:                 settings.KindString,
				Default:              settings.StringValue(""),
				AllowProjectOverride: false,
				AllowEmpty:           true,
				MaxLength:            maxBackendLength,
			},
			{
				Key:                  FieldModel,
				Kind:                 settings.KindString,
				Default:              settings.StringValue(""),
				AllowProjectOverride: false,
				AllowEmpty:           true,
				MaxLength:            maxModelLength,
			},
			{
				Key:                  FieldThinking,
				Kind:                 settings.KindString,
				Default:              settings.StringValue(""),
				AllowProjectOverride: false,
				AllowEmpty:           true,
				MaxLength:            maxThinkingLength,
			},
			{
				Key:                  FieldInstructions,
				Kind:                 settings.KindString,
				Default:              settings.StringValue(DefaultInstructions),
				AllowProjectOverride: true,
				AllowEmpty:           true,
				MaxLength:            maxInstructionsLength,
			},
		},
	}
}

// Settings holds the effective resolved preferences for automatic chat title generation.
type Settings struct {
	Enabled      bool   // Automatic generation is active for newly acknowledged chats.
	Backend      string // Explicit configured backend name, or empty for automatic selection.
	Model        string // Explicit model override, or empty for backend default.
	Thinking     string // Explicit thinking effort override, or empty for backend default.
	Instructions string // Optional user style guidance appended to the fixed task framing.
}

// DecodeSettings extracts effective chat title preferences from a resolved namespace.
func DecodeSettings(resolved settings.ResolvedNamespace) Settings {
	enabled, _ := resolved.Bool(FieldEnabled)
	backend, _ := resolved.String(FieldBackend)
	model, _ := resolved.String(FieldModel)
	thinking, _ := resolved.String(FieldThinking)
	instructions, _ := resolved.String(FieldInstructions)
	return Settings{
		Enabled:      enabled,
		Backend:      backend,
		Model:        model,
		Thinking:     thinking,
		Instructions: instructions,
	}
}
