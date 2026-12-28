package gitops

import "github.com/n-r-w/subfleet/internal/domain/settings"

// Namespaces register independent writing preferences.
const (
	NamespaceCommit = settings.Namespace("git.commit")
	NamespaceReview = settings.Namespace("git.review")
)

// Field keys are shared by both writing namespaces.
const (
	FieldBackend      = "backend"
	FieldModel        = "model"
	FieldThinking     = "thinking"
	FieldInstructions = "instructions"
)

// Default style instructions supplement the required output format.
const (
	DefaultCommitInstructions = "Use Conventional Commits (type(scope): concise imperative subject). " +
		"Use a short body only when it helps explain why the change was made."
	DefaultReviewInstructions = "Use a concise title. " +
		"Summarize the purpose and key changes, and mention testing only when supported by the input."
)

// CommitNamespaceSpec defines preferences for commit message drafting.
func CommitNamespaceSpec() settings.NamespaceSpec {
	return writingNamespaceSpec(NamespaceCommit, DefaultCommitInstructions)
}

// ReviewNamespaceSpec defines preferences for hosted review drafting.
func ReviewNamespaceSpec() settings.NamespaceSpec {
	return writingNamespaceSpec(NamespaceReview, DefaultReviewInstructions)
}

// writingNamespaceSpec gives both drafting features the same field rules.
func writingNamespaceSpec(namespace settings.Namespace, instructions string) settings.NamespaceSpec {
	const (
		maxBackend      = 128
		maxModel        = 256
		maxThinking     = 64
		maxInstructions = 16384
	)
	return settings.NamespaceSpec{
		Namespace: namespace,
		Fields: []settings.FieldSpec{
			writingField(FieldBackend, "", maxBackend),
			writingField(FieldModel, "", maxModel),
			writingField(FieldThinking, "", maxThinking),
			writingField(FieldInstructions, instructions, maxInstructions),
		},
	}
}

// writingField permits an explicit empty override instead of inheritance.
func writingField(key, defaultValue string, maxLength int) settings.FieldSpec {
	return settings.FieldSpec{
		Key:                  key,
		Kind:                 settings.KindString,
		Default:              settings.StringValue(defaultValue),
		AllowProjectOverride: true,
		AllowEmpty:           true,
		MaxLength:            maxLength,
	}
}

// WritingSettings holds effective preferences for a drafting request.
type WritingSettings struct {
	Backend      string // Configured backend name, or empty for automatic selection.
	Model        string // Model override, or empty for the backend default.
	Thinking     string // Effort override, or empty for the backend default.
	Instructions string // Extra style guidance, or empty to disable it.
}

// DecodeWritingSettings reads effective writing preferences after inheritance.
func DecodeWritingSettings(resolved settings.ResolvedNamespace) WritingSettings {
	// The namespace resolver already supplies all effective values, including explicit empty strings.
	backend, _ := resolved.String(FieldBackend)
	model, _ := resolved.String(FieldModel)
	thinking, _ := resolved.String(FieldThinking)
	instructions, _ := resolved.String(FieldInstructions)
	return WritingSettings{
		Backend:      backend,
		Model:        model,
		Thinking:     thinking,
		Instructions: instructions,
	}
}
