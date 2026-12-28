package gitops

import (
	"context"
	"fmt"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/domain/settings"
)

// maxDraftPromptBytes caps the complete Git input to a writing backend.
const maxDraftPromptBytes = 32 * 1024

// Draft output contracts stay active even when the operator disables style instructions.
const (
	commitOutput      = "Write a Git commit message for the staged changes. Return only the message, without code fences."
	reviewTitlePrefix = "TITLE:"
	reviewOutput      = "Write a review for the committed changes. Return only this format without code fences:\n" +
		reviewTitlePrefix + " <one line>\n\n<markdown description>"
	draftParagraph = "\n\n"
	markdownFence  = "```"
)

// DraftCommit generates an editable message for exactly the reviewed staged snapshot.
func (s *Service) DraftCommit(ctx context.Context, cmd web.GitDraftCommitCommand) (gitops.DraftCommitResult, error) {
	auth, err := s.authorizer.AuthorizeCheckout(ctx, cmd.TaskID, cmd.SessionID, cmd.Root)
	if err != nil {
		return gitops.DraftCommitResult{}, err
	}
	state, err := s.inspectCheckout(ctx, auth)
	if err != nil {
		return gitops.DraftCommitResult{}, err
	}
	if cmd.ExpectedIndexHash != state.IndexHash {
		return gitops.DraftCommitResult{}, gitops.ErrStaleIndex
	}
	if state.IndexHash == "" {
		return gitops.DraftCommitResult{}, gitops.ErrNothingStaged
	}
	diff, hash, truncated, err := s.git.StagedDiffForDraft(ctx, auth.Root, maxDraftPromptBytes)
	if err != nil {
		return gitops.DraftCommitResult{}, err
	}
	// The index can change between inspection and extraction, including outside Subfleet.
	if hash != cmd.ExpectedIndexHash {
		return gitops.DraftCommitResult{}, gitops.ErrStaleIndex
	}
	text, err := s.generate(ctx, auth, gitops.NamespaceCommit, commitOutput, diff)
	if err != nil {
		return gitops.DraftCommitResult{}, err
	}
	return gitops.DraftCommitResult{Message: stripOuterFence(text), IndexHash: hash, Truncated: truncated}, nil
}

// DraftReview generates editable review text from the selected committed comparison, without consulting the host.
func (s *Service) DraftReview(ctx context.Context, cmd web.GitDraftReviewCommand) (gitops.DraftReviewResult, error) {
	auth, err := s.authorizer.AuthorizeCheckout(ctx, cmd.TaskID, cmd.SessionID, cmd.Root)
	if err != nil {
		return gitops.DraftReviewResult{}, err
	}
	state, err := s.inspectCheckout(ctx, auth)
	if err != nil {
		return gitops.DraftReviewResult{}, err
	}
	pair := selectReviewPair(state, cmd.Remote, mo.Some(cmd.SourceBranch), mo.Some(cmd.TargetBranch))
	if guardErr := checkReviewPair(pair); guardErr != nil {
		return gitops.DraftReviewResult{}, guardErr
	}
	count, err := s.git.CommitCountBetween(ctx, auth.Root, pair.targetRef, pair.sourceRef)
	if err != nil {
		return gitops.DraftReviewResult{}, err
	}
	if count == 0 {
		return gitops.DraftReviewResult{}, gitops.ErrReviewNotReady
	}
	diff, truncated, err := s.git.ReviewDiffForDraft(
		ctx,
		auth.Root,
		pair.sourceRef,
		pair.targetRef,
		maxDraftPromptBytes,
	)
	if err != nil {
		return gitops.DraftReviewResult{}, err
	}
	if strings.TrimSpace(diff) == "" {
		return gitops.DraftReviewResult{}, gitops.ErrReviewNotReady
	}
	text, err := s.generate(ctx, auth, gitops.NamespaceReview, reviewOutput, diff)
	if err != nil {
		return gitops.DraftReviewResult{}, err
	}
	title, description := splitReviewDraft(text)
	return gitops.DraftReviewResult{Title: title, Description: description, Truncated: truncated}, nil
}

// generate applies effective writing preferences and sends only bounded Git input as the user prompt.
func (s *Service) generate(
	ctx context.Context, auth AuthorizedCheckout, namespace settings.Namespace, output, diff string,
) (string, error) {
	resolved, err := s.settings.Resolve(ctx, namespace, auth.ProjectKey)
	if err != nil {
		return "", err
	}
	prefs := gitops.DecodeWritingSettings(resolved)
	backend, err := s.selectWritingBackend(ctx, prefs.Backend, auth.TaskBackend.OrEmpty())
	if err != nil {
		return "", err
	}
	if prefs.Instructions != "" {
		output += draftParagraph + prefs.Instructions
	}
	return s.generators[backend.Config.Driver].GenerateText(ctx, GenerateTextRequest{
		Backend:      backend.Config,
		Model:        mo.EmptyableToOption(prefs.Model),
		Thinking:     mo.EmptyableToOption(prefs.Thinking),
		SystemPrompt: output,
		Prompt:       diff,
	})
}

// selectWritingBackend honors an explicit selection or picks the task backend before the first available alternative.
func (s *Service) selectWritingBackend(ctx context.Context, explicit, taskBackend string) (CatalogBackend, error) {
	var firstAvailable mo.Option[CatalogBackend]
	candidates := writingCandidates(ctx, s.catalog, s.generators)
	for i := range candidates {
		backend := &candidates[i]
		if explicit != "" {
			if backend.Name != explicit {
				continue
			}
			if !backend.Available {
				return CatalogBackend{}, fmt.Errorf(
					"writing backend %q is unavailable: %w",
					explicit,
					gitops.ErrNoWritingBackend,
				)
			}
			return *backend, nil
		}
		if !backend.Available {
			continue
		}
		if backend.Name == taskBackend {
			return *backend, nil
		}
		if firstAvailable.IsNone() {
			firstAvailable = mo.Some(*backend)
		}
	}
	if explicit != "" {
		return CatalogBackend{}, fmt.Errorf(
			"backend %q is not configured for text generation: %w",
			explicit,
			gitops.ErrNoWritingBackend,
		)
	}
	if backend, ok := firstAvailable.Get(); ok {
		return backend, nil
	}
	return CatalogBackend{}, gitops.ErrNoWritingBackend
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

// splitReviewDraft accepts the labeled output format and falls back to the first non-empty line for the title.
func splitReviewDraft(text string) (title, description string) {
	line, remainder, _ := strings.Cut(stripOuterFence(text), "\n")
	if before, after, labeled := strings.Cut(line, ":"); labeled && strings.EqualFold(before+":", reviewTitlePrefix) {
		line = after
		if strings.TrimSpace(line) == "" {
			line, remainder, _ = strings.Cut(strings.TrimSpace(remainder), "\n")
		}
	}
	return strings.TrimSpace(line), strings.TrimSpace(remainder)
}
