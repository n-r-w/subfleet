//go:build !integration

package gitops

import (
	"fmt"
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/settings"
)

// TestWritingNamespaces checks both registered schemas and their distinct defaults.
func TestWritingNamespaces(t *testing.T) {
	t.Parallel()

	// Arrange the two namespace constructors and the expected field rules.
	cases := []struct {
		name         settings.Namespace
		spec         func() settings.NamespaceSpec
		instructions string
	}{
		{name: "git.commit", spec: CommitNamespaceSpec, instructions: DefaultCommitInstructions},
		{name: "git.review", spec: ReviewNamespaceSpec, instructions: DefaultReviewInstructions},
	}
	assert.NotEmpty(t, DefaultCommitInstructions)
	assert.Contains(t, DefaultCommitInstructions, "Conventional Commits")
	assert.NotEmpty(t, DefaultReviewInstructions)
	assert.NotEqual(t, DefaultCommitInstructions, DefaultReviewInstructions)

	for _, tc := range cases {
		t.Run(string(tc.name), func(t *testing.T) {
			t.Parallel()

			// Act by building the namespace and resolving it without overrides.
			spec := tc.spec()
			resolved := settings.ResolveNamespace(spec, settings.ScopeGlobal, mo.None[string](), nil, nil)

			// Assert the registered keys, order, limits, and built-in effective values.
			assert.Equal(t, tc.name, spec.Namespace)
			require.Len(t, spec.Fields, 4)
			for i, key := range []string{"backend", "model", "thinking", "instructions"} {
				field := spec.Fields[i]
				assert.Equal(t, key, field.Key)
				assert.Equal(t, settings.KindString, field.Kind)
				assert.True(t, field.AllowProjectOverride)
				assert.True(t, field.AllowEmpty)
				assert.Equal(t, []int{128, 256, 64, 16384}[i], field.MaxLength)
			}
			assert.Equal(t, WritingSettings{
				Backend:      "",
				Model:        "",
				Thinking:     "",
				Instructions: tc.instructions,
			}, DecodeWritingSettings(resolved))
		})
	}
}

// TestWritingInheritance checks mixed-scope overrides without losing explicit empty instructions.
func TestWritingInheritance(t *testing.T) {
	t.Parallel()

	// Arrange global preferences and a project that overrides only the model and style.
	global := map[string]settings.Value{
		FieldBackend: settings.StringValue("writer"), FieldModel: settings.StringValue("global-model"),
		FieldThinking: settings.StringValue("low"), FieldInstructions: settings.StringValue("Global style"),
	}
	project := map[string]settings.Value{
		FieldModel: settings.StringValue("project-model"), FieldInstructions: settings.StringValue(""),
	}
	for _, spec := range []settings.NamespaceSpec{CommitNamespaceSpec(), ReviewNamespaceSpec()} {
		t.Run(string(spec.Namespace), func(t *testing.T) {
			t.Parallel()

			// Act by resolving and decoding the project settings.
			resolved := settings.ResolveNamespace(spec, settings.ScopeProject, mo.Some("project"), global, project)
			decoded := DecodeWritingSettings(resolved)

			// Assert inherited and overridden values coexist, including explicit empty style.
			assert.Equal(t, WritingSettings{
				Backend:      "writer",
				Model:        "project-model",
				Thinking:     "low",
				Instructions: "",
			}, decoded)
			style, ok := resolved.Field(FieldInstructions)
			require.True(t, ok)
			assert.Equal(t, settings.SourceProject, style.Source)
			assert.True(t, style.Explicit)
			assert.Equal(t, global[FieldInstructions], style.InheritedValue)
		})
	}
}

// TestWritingPatchValidation exercises the shared validator with each registered Git schema.
func TestWritingPatchValidation(t *testing.T) {
	t.Parallel()

	// Arrange valid boundary values and a patch with wrong kind, length, and field key.
	valid := settings.Patch{
		Values: map[string]settings.Value{
			FieldBackend: settings.StringValue(""), FieldModel: settings.StringValue(strings.Repeat("m", 256)),
			FieldThinking: settings.StringValue(strings.Repeat("é", 64)), FieldInstructions: settings.StringValue(""),
		},
		Reset: nil,
	}
	invalid := settings.Patch{
		Values: map[string]settings.Value{
			FieldBackend: settings.BoolValue(false), FieldThinking: settings.StringValue(strings.Repeat("é", 65)),
			FieldInstructions: settings.StringValue(strings.Repeat("x", 16385)), "unknown": settings.StringValue("x"),
		},
		Reset: nil,
	}
	for _, spec := range []settings.NamespaceSpec{CommitNamespaceSpec(), ReviewNamespaceSpec()} {
		for _, scope := range []settings.Scope{settings.ScopeGlobal, settings.ScopeProject} {
			t.Run(string(spec.Namespace)+"/"+string(scope), func(t *testing.T) {
				t.Parallel()

				// Act by validating both patches at this scope.
				validErrors := settings.ValidatePatch(spec, scope, valid)
				invalidErrors := settings.ValidatePatch(spec, scope, invalid)

				// Assert the schema accepts boundary values and reports all invalid fields.
				assert.Empty(t, validErrors)
				keys := make([]string, 0, len(invalidErrors))
				for _, err := range invalidErrors {
					keys = append(keys, err.Field)
				}
				assert.ElementsMatch(t, []string{FieldBackend, FieldThinking, FieldInstructions, "unknown"}, keys)
			})
		}
	}
}

// TestCommandError checks classification and original stderr through error wrapping.
func TestCommandError(t *testing.T) {
	t.Parallel()

	// Arrange a command failure with multiline stderr and an outer error context.
	const stderr = "remote: update rejected\nerror: failed to push\n"
	command := &CommandError{
		Cause:  ErrLeaseRejected,
		Stderr: stderr,
	}
	wrapped := fmt.Errorf("publish branch: %w", command)

	// Act by formatting the outer error.
	message := wrapped.Error()

	// Assert that both the sentinel and the verbatim diagnostic are preserved.
	var got *CommandError
	require.ErrorAs(t, wrapped, &got)
	require.ErrorIs(t, wrapped, ErrLeaseRejected)
	assert.Contains(t, message, stderr)
	assert.Equal(t, stderr, got.Stderr)
	assert.EqualError(t, &CommandError{
		Cause:  ErrLeaseRejected,
		Stderr: "",
	}, ErrLeaseRejected.Error())
}

// TestComparisonBases keeps the automatic target independent of manual overrides.
func TestComparisonBases(t *testing.T) {
	t.Parallel()
	// Arrange validated candidates for each checkout state.
	const (
		local  = "refs/heads/main"
		remote = "refs/remotes/origin/main"
		self   = "refs/heads/topic"
		parent = "refs/heads/parent"
		first  = "refs/heads/alpha"
	)
	for _, tc := range []struct {
		branch, requested, managed, local, remote, first, automatic, effective string
		detached                                                               bool
	}{
		{"topic", remote, parent, local, remote, first, parent, remote, false},
		{"topic", "", self, local, remote, first, local, local, false},
		{"topic", "", "", "", remote, first, remote, remote, false},
		{"", "", "", local, remote, first, local, local, true},
		{"main", "", "", local, remote, first, remote, remote, false},
		{"main", "", "", local, "", first, local, local, false},
		{"beta", "", "", "", "", first, first, first, false},
		{"main", "", "", "", "", "", "", "", false},
	} {
		input := ComparisonBaseInput{
			CurrentBranch:    mo.EmptyableToOption(tc.branch),
			Detached:         tc.detached,
			RequestedBase:    mo.EmptyableToOption(tc.requested),
			WorktreeBase:     mo.EmptyableToOption(tc.managed),
			LocalDefaultRef:  mo.EmptyableToOption(tc.local),
			RemoteDefaultRef: mo.EmptyableToOption(tc.remote),
			FirstLocalRef:    mo.EmptyableToOption(tc.first),
		}
		// Act without resolving any additional refs.
		got := input.ResolveComparisonBase()
		// Assert both targets including absence in an empty repository.
		assert.Equal(t, mo.EmptyableToOption(tc.automatic), got.DefaultBaseRef, tc.branch)
		assert.Equal(t, mo.EmptyableToOption(tc.effective), got.BaseRef, tc.branch)
	}
}
