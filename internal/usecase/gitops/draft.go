package gitops

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/domain/settings"
)

// Draft input size and execution time budgets for isolated writing runs.
const (
	maxDraftPromptBytes    = 100 * 1024
	draftGenerationTimeout = 60 * time.Second
)

// Draft output contracts stay active even when the operator disables style instructions.
const (
	commitTask         = "Write a Git commit message for the staged changes."
	commitOutputFormat = "Output format:\nReturn only the commit message, without commentary or outer code fences."
	reviewTitlePrefix  = "TITLE:"
	reviewTask         = "Write a pull or merge request title and description for the committed changes."
	reviewOutputFormat = "Output format:\nStart the first line with the literal prefix " + reviewTitlePrefix +
		" followed by the single-line title. Leave one blank line, then write the Markdown description. " +
		"Return only this output, without commentary or outer code fences."
	draftParagraph     = "\n\n"
	draftFormatDivider = "\n\n---\n"
	markdownFence      = "```"
	thinkOpen          = "<think>"
	thinkClose         = "</think>"
	unicodeThinkOpen   = "◁think▷"
	unicodeThinkClose  = "◁/think▷"
)

// draftPromptTemplate frames optional style instructions between fixed task and output format sections.
type draftPromptTemplate struct {
	task         string // Fixed task statement placed at the start of the prompt.
	outputFormat string // Fixed output contract placed at the end for reliable parsing.
}

// build assembles the final system prompt, omitting the divider when style instructions are blank.
func (t draftPromptTemplate) build(instructions string) string {
	trimmed := strings.TrimSpace(instructions)
	if trimmed == "" {
		return t.task + draftParagraph + t.outputFormat
	}
	return t.task + draftParagraph + trimmed + draftFormatDivider + t.outputFormat
}

// DraftCommit generates an editable message for exactly the reviewed staged snapshot.
func (s *Service) DraftCommit(ctx context.Context, cmd web.GitDraftCommitCommand) (gitops.DraftCommitResult, error) {
	auth, err := s.authorizeCheckout(ctx, cmd.Checkout)
	if err != nil {
		return gitops.DraftCommitResult{}, err
	}
	diff, hash, truncated, err := s.git.StagedDiffForDraft(ctx, auth.Root, cmd.ExpectedIndexHash, maxDraftPromptBytes)
	if err != nil {
		return gitops.DraftCommitResult{}, err
	}
	text, err := s.generate(ctx, auth, gitops.NamespaceCommit, draftPromptTemplate{
		task:         commitTask,
		outputFormat: commitOutputFormat,
	}, diff)
	if err != nil {
		return gitops.DraftCommitResult{}, err
	}
	return gitops.DraftCommitResult{
		Message:   cleanCommitDraft(text),
		IndexHash: hash,
		Truncated: truncated,
	}, nil
}

// DraftReview generates editable review text from the selected committed comparison, without consulting the host.
func (s *Service) DraftReview(ctx context.Context, cmd web.GitDraftReviewCommand) (gitops.DraftReviewResult, error) {
	auth, err := s.authorizeCheckout(ctx, cmd.Checkout)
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
	text, err := s.generate(ctx, auth, gitops.NamespaceReview, draftPromptTemplate{
		task:         reviewTask,
		outputFormat: reviewOutputFormat,
	}, diff)
	if err != nil {
		return gitops.DraftReviewResult{}, err
	}
	title, description := splitReviewDraft(text)
	return gitops.DraftReviewResult{
		Title:       title,
		Description: description,
		Truncated:   truncated,
	}, nil
}

// generate applies effective writing preferences and runs a bounded one-shot generation.
func (s *Service) generate(
	ctx context.Context, auth AuthorizedCheckout, namespace settings.Namespace, prompt draftPromptTemplate, diff string,
) (string, error) {
	resolved, err := s.settings.Resolve(ctx, namespace, auth.ProjectKey)
	if err != nil {
		return "", err
	}
	prefs := gitops.DecodeWritingSettings(resolved)
	backend, err := s.selectWritingBackend(ctx, prefs.Backend)
	if err != nil {
		return "", err
	}
	gen, _, ok := generatorFor(s.generators, backend.Config.Driver)
	if !ok {
		return "", gitops.ErrNoWritingBackend
	}
	genCtx, cancel := context.WithTimeout(ctx, draftGenerationTimeout)
	defer cancel()
	return gen.GenerateText(genCtx, GenerateTextRequest{
		Backend:      backend.Config,
		Model:        mo.EmptyableToOption(prefs.Model),
		Thinking:     mo.EmptyableToOption(prefs.Thinking),
		SystemPrompt: prompt.build(prefs.Instructions),
		Prompt:       diff,
	})
}

// selectWritingBackend honors an explicit selection or picks the first available prioritized candidate.
func (s *Service) selectWritingBackend(ctx context.Context, explicit string) (CatalogBackend, error) {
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

// cleanDraftOutput normalizes line endings and strips leading reasoning blocks and outer Markdown fences.
func cleanDraftOutput(text string) string {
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

// cleanCommitDraft strips model wrappers and trailing periods from the commit subject line.
func cleanCommitDraft(text string) string {
	cleaned := cleanDraftOutput(text)
	subject, body, hasBody := strings.Cut(cleaned, "\n")
	if trimmed := strings.TrimSpace(strings.TrimRight(strings.TrimSpace(subject), ".")); trimmed != "" {
		subject = trimmed
	}
	if !hasBody {
		return subject
	}
	return subject + "\n" + body
}

// splitReviewDraft accepts the labeled output format and falls back to the first non-empty line for the title.
func splitReviewDraft(text string) (title, description string) {
	line, remainder, _ := strings.Cut(cleanDraftOutput(text), "\n")
	if before, after, labeled := strings.Cut(line, ":"); labeled && strings.EqualFold(before+":", reviewTitlePrefix) {
		line = after
		if strings.TrimSpace(line) == "" {
			line, remainder, _ = strings.Cut(strings.TrimSpace(remainder), "\n")
		}
	}
	return strings.TrimSpace(line), strings.TrimSpace(remainder)
}
