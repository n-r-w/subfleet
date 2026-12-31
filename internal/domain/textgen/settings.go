package textgen

import "github.com/n-r-w/subfleet/internal/domain/settings"

// Global execution preferences for automatic text generation.
const (
	FieldEnabled  = "enabled"
	FieldBackend  = "backend"
	FieldModel    = "model"
	FieldThinking = "thinking"
)

// Maximum lengths for backend selection and generation options.
const (
	maxBackendLength  = 128
	maxModelLength    = 256
	maxThinkingLength = 64
)

// GlobalFields returns fresh global preferences for namespaces with project-specific prompts.
func GlobalFields() []settings.FieldSpec {
	return []settings.FieldSpec{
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
	}
}
