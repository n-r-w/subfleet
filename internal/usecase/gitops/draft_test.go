//go:build !integration

package gitops

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/domain/settings"
)

const draftBudget = 100 * 1024

func draftCommitCommand() web.GitDraftCommitCommand {
	return web.GitDraftCommitCommand{
		Checkout:          taskCheckout(taskID, mo.None[string](), root),
		ExpectedIndexHash: indexHash,
	}
}

// TestDraftCommitSelectionAndInheritance generates from staged input only and applies resolved writing preferences.
func TestDraftCommitSelectionAndInheritance(t *testing.T) {
	t.Parallel()

	cases := []string{
		"explicit", "priority", "fallback", "empty-style", "whitespace-style", "ineligible", "missing", "unavailable",
		"none", "settings-error", "canceled",
	}
	for _, name := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Arrange the exact reviewed staged input, resolved project settings, and available writing backends.
			f := setup(t)
			ctx := t.Context()
			expectAuthorization(t, f)
			const diff = "staged stat and diff"
			const globalStyle = "global style instruction"
			const projectStyle = "project style instruction"
			f.git.EXPECT().
				StagedDiffForDraft(ctx, canonicalRoot, indexHash, draftBudget).
				Return(diff, indexHash, true, nil)
			global := map[string]settings.Value{
				gitops.FieldInstructions: settings.StringValue(globalStyle),
				gitops.FieldModel: settings.StringValue(
					"model",
				),
				gitops.FieldThinking: settings.StringValue("low"),
			}
			project := map[string]settings.Value{gitops.FieldInstructions: settings.StringValue(projectStyle)}
			preferred := backend("z-primary", writerKind, true)
			fallback := backend("a-secondary", secondaryWriterKind, true)
			other := backend("terminal", "other", true)
			options, selected := []CatalogBackend{other, fallback, preferred}, preferred
			var wantErr error
			switch name {
			case "explicit":
				global[gitops.FieldBackend], selected = settings.StringValue(fallback.Name), fallback
			case "fallback":
				preferred.Available = false
				options, selected = []CatalogBackend{
					other,
					preferred,
					backend("z-secondary", secondaryWriterKind, true),
					fallback,
				}, fallback
			case "empty-style":
				project[gitops.FieldInstructions] = settings.StringValue("")
			case "whitespace-style":
				project[gitops.FieldInstructions] = settings.StringValue("  \n\t  ")
			case "ineligible":
				global[gitops.FieldBackend], wantErr = settings.StringValue(other.Name), gitops.ErrNoWritingBackend
			case "missing":
				global[gitops.FieldBackend], wantErr = settings.StringValue("missing"), gitops.ErrNoWritingBackend
			case "unavailable":
				preferred.Available = false
				options = []CatalogBackend{preferred, fallback}
				global[gitops.FieldBackend], wantErr = settings.StringValue(preferred.Name), gitops.ErrNoWritingBackend
			case "none":
				options, wantErr = []CatalogBackend{other}, gitops.ErrNoWritingBackend
			case "settings-error":
				wantErr = errors.New("settings are not accessible")
			case "canceled":
				wantErr = context.Canceled
			}
			key := checkoutBinding().ProjectKey
			resolved := settings.ResolveNamespace(
				gitops.CommitNamespaceSpec(),
				settings.ScopeProject,
				key,
				global,
				project,
			)
			call := f.settings.EXPECT().Resolve(ctx, gitops.NamespaceCommit, key)
			if name == "settings-error" {
				call.Return(settings.ResolvedNamespace{}, wantErr)
			} else {
				call.Return(resolved, nil)
				f.catalog.EXPECT().Backends(ctx).Return(options)
			}
			if wantErr == nil || name == "canceled" {
				f.gen.EXPECT().
					GenerateText(gomock.Any(), gomock.Any()).
					DoAndReturn(func(genCtx context.Context, req GenerateTextRequest) (string, error) {
						deadline, hasDeadline := genCtx.Deadline()
						assert.True(t, hasDeadline)
						assert.WithinDuration(t, time.Now().Add(draftGenerationTimeout), deadline, 5*time.Second)
						assert.Equal(t, selected.Config, req.Backend)
						assert.Equal(t, mo.Some("model"), req.Model)
						assert.Equal(t, mo.Some("low"), req.Thinking)
						assert.Equal(t, diff, req.Prompt)
						assert.NotEmpty(t, req.SystemPrompt)
						assert.NotContains(t, req.SystemPrompt, globalStyle)
						before, after, hasDivider := strings.Cut(req.SystemPrompt, draftFormatDivider)
						if name == "empty-style" || name == "whitespace-style" {
							assert.False(t, hasDivider)
							assert.NotContains(t, req.SystemPrompt, projectStyle)
						} else {
							assert.True(t, hasDivider)
							assert.True(t, strings.HasSuffix(before, projectStyle))
							assert.NotEmpty(t, after)
							assert.NotContains(t, after, projectStyle)
						}
						return " \n<think>\nplanning\n</think>\n```text\nSubject.\n\nBody.\n```\n ", wantErr
					})
			}

			// Act by drafting a commit message.
			result, err := f.s.DraftCommit(ctx, draftCommitCommand())

			// Assert that successful drafts are editable text tied to the reviewed index, and failures are surfaced.
			if wantErr != nil {
				require.ErrorIs(t, err, wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(
				t,
				gitops.DraftCommitResult{
					Message:   "Subject\n\nBody.",
					IndexHash: indexHash,
					Truncated: true,
				},
				result,
			)
		})
	}
}

// TestDraftCommitIndexGuards preserves snapshot and extraction failures without starting generation.
func TestDraftCommitIndexGuards(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"stale", "empty", "diff-error"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Arrange a staged-input failure from the adapter handling the reviewed hash.
			f := setup(t)
			expectAuthorization(t, f)
			cmd := draftCommitCommand()
			want := gitops.ErrStaleIndex
			switch name {
			case "empty":
				cmd.ExpectedIndexHash, want = "", gitops.ErrNothingStaged
			case "diff-error":
				want = errors.New("could not read staged diff")
			}
			f.git.EXPECT().
				StagedDiffForDraft(t.Context(), canonicalRoot, cmd.ExpectedIndexHash, draftBudget).
				Return("", "", false, want)

			// Act by drafting the reviewed snapshot.
			_, err := f.s.DraftCommit(t.Context(), cmd)

			// Assert failure before any call to a generator.
			require.ErrorIs(t, err, want)
		})
	}
}

// TestDraftReviewSelectedPair drafts only the committed input for a non-HEAD source and parses model output.
func TestDraftReviewSelectedPair(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ name, output, title, description string }{
		{
			name:   "labeled",
			output: "<think>inspecting</think>\n```markdown\nTITLE: Selected change\n\n**Description**\n```",
			title:  "Selected change", description: "**Description**",
		},
		{
			name:   "unicode-think",
			output: "◁think▷notes◁/think▷\nTITLE: Unicode think\n\nSummary.",
			title:  "Unicode think", description: "Summary.",
		},
		{
			name: "fallback", output: "\n Plain title \r\n\r\n First paragraph.\n\nSecond paragraph. ",
			title: "Plain title", description: "First paragraph.\n\nSecond paragraph.",
		},
		{name: "bare-title", output: "TITLE: One line", title: "One line", description: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange a non-HEAD source, an inherited review style, and the bounded comparison input.
			f := setup(t)
			ctx := t.Context()
			expectAuthorization(t, f)
			state := checkoutState()
			state.LocalBranches = append(state.LocalBranches, "selected")
			expectState(t, f, state)
			const committedInput = "committed log and diff"
			const reviewStyle = "global review instructions"
			f.git.EXPECT().ReviewDiffForDraft(ctx, canonicalRoot, "refs/heads/selected", targetRef, draftBudget).
				Return(committedInput, true, nil)
			key := checkoutBinding().ProjectKey
			global := map[string]settings.Value{
				gitops.FieldInstructions: settings.StringValue("  " + reviewStyle + "\n"),
			}
			resolved := settings.ResolveNamespace(gitops.ReviewNamespaceSpec(), settings.ScopeProject, key, global, nil)
			f.settings.EXPECT().Resolve(ctx, gitops.NamespaceReview, key).Return(resolved, nil)
			writer := backend("task-writer", writerKind, true)
			f.catalog.EXPECT().Backends(ctx).Return([]CatalogBackend{writer})
			f.gen.EXPECT().
				GenerateText(gomock.Any(), gomock.Any()).
				DoAndReturn(func(genCtx context.Context, req GenerateTextRequest) (string, error) {
					_, hasDeadline := genCtx.Deadline()
					assert.True(t, hasDeadline)
					assert.Equal(t, committedInput, req.Prompt)
					before, after, hasDivider := strings.Cut(req.SystemPrompt, draftFormatDivider)
					assert.True(t, hasDivider)
					assert.True(t, strings.HasSuffix(before, reviewStyle))
					assert.NotEmpty(t, after)
					assert.NotContains(t, after, reviewStyle)
					return tc.output, nil
				})
			cmd := web.GitDraftReviewCommand{
				Checkout:     taskCheckout(taskID, mo.None[string](), root),
				Remote:       mo.None[string](),
				SourceBranch: "selected",
				TargetBranch: targetBranch,
			}

			// Act by drafting the selected review pair.
			got, err := f.s.DraftReview(ctx, cmd)

			// Assert output fields retain the generated title and Markdown body without outer framing.
			require.NoError(t, err)
			assert.Equal(
				t,
				gitops.DraftReviewResult{
					Title:       tc.title,
					Description: tc.description,
					Truncated:   true,
				},
				got,
			)
		})
	}
}

// TestDraftReviewGuards declines same-branch or empty committed ranges and preserves diff failures.
func TestDraftReviewGuards(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"same-branch", "no-commits", "diff-error"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Arrange an invalid comparison or a failure to obtain its diff.
			f := setup(t)
			ctx := t.Context()
			expectAuthorization(t, f)
			expectState(t, f, checkoutState())
			cmd := web.GitDraftReviewCommand{
				Checkout:     taskCheckout(taskID, mo.None[string](), root),
				Remote:       mo.None[string](),
				SourceBranch: sourceBranch,
				TargetBranch: targetBranch,
			}
			want := gitops.ErrReviewNotReady
			switch name {
			case "same-branch":
				cmd.TargetBranch, want = "origin/feature", gitops.ErrSameBranch
			case "no-commits":
				f.git.EXPECT().ReviewDiffForDraft(ctx, canonicalRoot, sourceRef, targetRef, draftBudget).
					Return("", false, want)
			case "diff-error":
				want = errors.New("failed to inspect comparison")
				f.git.EXPECT().
					ReviewDiffForDraft(ctx, canonicalRoot, sourceRef, targetRef, draftBudget).
					Return("", false, want)
			}

			// Act by requesting a review draft.
			_, err := f.s.DraftReview(ctx, cmd)

			// Assert no generation occurs for the invalid comparison.
			require.ErrorIs(t, err, want)
		})
	}
}
