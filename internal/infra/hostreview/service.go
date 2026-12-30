// Package hostreview looks up and creates hosted reviews through local CLIs.
package hostreview

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	gitopsuc "github.com/n-r-w/subfleet/internal/usecase/gitops"
)

// Limits and shared CLI options for hosted review operations.
const (
	reviewTimeout      = 30 * time.Second
	reviewStdoutLimit  = 1 << 20
	repoFlag           = "--repo"
	titleFlag          = "--title"
	draftFlag          = "--draft"
	listCommand        = "list"
	createCommand      = "create"
	openResultLimitStr = "10"
	allResultLimit     = 20
	allResultLimitStr  = "20"
	bodyFromStdin      = "-"
	schemeHTTP         = "http"
	schemeHTTPS        = "https"
	schemeSSH          = "ssh"
	noPromptEnv        = "NO_PROMPT=1"
	noGitPromptEnv     = "GIT_TERMINAL_PROMPT=0"
	noRemoteReason     = "No Git remote is configured for this review."
	unsupportedReason  = "This Git host is not supported. You can still generate and copy both fields."
	recheckMessage     = "check for an open review before retrying"
)

// unauthenticatedCode matches a standalone HTTP status code in a CLI diagnostic.
var unauthenticatedCode = regexp.MustCompile(`\b401\b`)

// Service runs the hosting CLI for the configured remote.
type Service struct{}

// Service implements the hosted review port.
var _ gitopsuc.HostedReviewer = (*Service)(nil)

// New constructs a hosted review adapter.
func New() *Service { return &Service{} }

// InspectReview checks CLI readiness and looks up an open or merged review candidate for the branch pair.
func (*Service) InspectReview(ctx context.Context, req gitopsuc.ReviewInspectRequest) (gitops.ReviewStatus, error) {
	r := parseRemote(req.RemoteURL)
	name, missingReason := r.cli()
	status := gitops.ReviewStatus{
		Provider:        r.provider,
		Host:            mo.EmptyableToOption(r.host),
		Repo:            mo.EmptyableToOption(r.repo),
		Remote:          mo.None[string](),
		CLIName:         mo.EmptyableToOption(name),
		CLIStatus:       gitops.CLIReady,
		CLIReason:       mo.None[string](),
		SourceBranch:    req.SourceBranch,
		TargetBranch:    req.TargetBranch,
		SourceTipOID:    mo.None[string](),
		TargetTipOID:    mo.None[string](),
		SourcePublished: false,
		SourceAhead:     0,
		SourceBehind:    0,
		SameBranch:      req.SourceBranch == req.TargetBranch,
		CommitCount:     0,
		LookupStatus:    gitops.LookupUnavailable,
		LookupError:     mo.None[string](),
		Existing:        mo.None[gitops.HostedReview](),
		SourceBranches:  nil,
		TargetBranches:  nil,
	}
	if name == "" {
		status.CLIStatus, status.CLIReason = gitops.CLIUnsupportedHost, mo.Some(unsupportedReason)
		if r.provider == gitops.ProviderNone {
			status.CLIStatus, status.CLIReason = gitops.CLINoRemote, mo.Some(noRemoteReason)
		}
		return status, nil
	}
	binary, err := exec.LookPath(name)
	if err != nil {
		status.CLIStatus, status.CLIReason = gitops.CLIMissing, mo.Some(missingReason)
		return status, nil
	}
	ctx, cancel := context.WithTimeout(ctx, reviewTimeout)
	defer cancel()
	review, err := r.inspectLookup(ctx, binary, req)
	if err != nil {
		var cliErr *gitops.CommandError
		if errors.As(err, &cliErr) && authFailure(r.provider, cliErr.Stderr) {
			status.CLIStatus, status.CLIReason = gitops.CLIUnauthenticated, mo.Some(cliErr.Stderr)
			return status, nil
		}
		status.CLIStatus = gitops.CLIError
		status.LookupStatus, status.LookupError = gitops.LookupError, mo.Some(err.Error())
		return status, nil
	}
	status.LookupStatus = gitops.LookupNotFound
	if review.Number > 0 {
		status.LookupStatus, status.Existing = gitops.LookupFound, mo.Some(review)
	}
	return status, nil
}

// CreateReview submits the approved title and description exactly once.
func (*Service) CreateReview(ctx context.Context, req gitopsuc.ReviewCreateRequest) (gitops.CreateReviewResult, error) {
	r := parseRemote(req.RemoteURL)
	name, missingReason := r.cli()
	if name == "" {
		reason := unsupportedReason
		if r.provider == gitops.ProviderNone {
			reason = noRemoteReason
		}
		return gitops.CreateReviewResult{}, fmt.Errorf("%w: %s", gitops.ErrReviewNotReady, reason)
	}
	binary, err := exec.LookPath(name)
	if err != nil {
		return gitops.CreateReviewResult{}, fmt.Errorf("%w: %s: %w", gitops.ErrReviewNotReady, missingReason, err)
	}

	ctx, cancel := context.WithTimeout(ctx, reviewTimeout)
	defer cancel()
	args, marker := githubCreateArgs(r, req), githubReviewMarker
	if r.provider == gitops.ProviderGitLab {
		args, marker = gitlabCreateArgs(req), gitlabReviewMarker
	}
	stdout, stderr, err := r.run(ctx, binary, args, req.Description)
	if err != nil {
		return gitops.CreateReviewResult{}, &gitops.CommandError{
			Cause:  fmt.Errorf("%s: %w", recheckMessage, err),
			Stderr: stderr,
		}
	}
	number, webURL := createdReviewLink(stdout, marker)
	if number > 0 {
		return gitops.CreateReviewResult{Review: gitops.HostedReview{
			Number:  number,
			Title:   req.Title,
			URL:     webURL,
			Draft:   req.Draft,
			State:   gitops.ReviewStateOpen,
			HeadOID: mo.None[string](),
		}}, nil
	}

	// A successful CLI exit is not safe to retry even if its output does not identify the new review.
	review, _, err := r.lookup(ctx, binary, gitopsuc.ReviewInspectRequest{
		RemoteURL:    req.RemoteURL,
		SourceBranch: req.SourceBranch,
		TargetBranch: req.TargetBranch,
		SourceTipOID: mo.None[string](),
	}, true)
	if err != nil {
		return gitops.CreateReviewResult{}, fmt.Errorf("%s: %w", recheckMessage, err)
	}
	if review.Number == 0 {
		return gitops.CreateReviewResult{}, &gitops.CommandError{
			Cause:  fmt.Errorf("%s: CLI returned no review link and lookup found no match", recheckMessage),
			Stderr: stderr,
		}
	}
	return gitops.CreateReviewResult{Review: review}, nil
}

// remote identifies a parsed hosting repository.
type remote struct {
	host     string                // Remote hostname and optional port.
	repo     string                // Repository path within the host.
	provider gitops.ReviewProvider // Hosting service associated with the hostname.
}

// parseRemote recognizes supported Git remote shapes and hosting providers.
func parseRemote(raw string) remote {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return remote{
			host:     "",
			repo:     "",
			provider: gitops.ProviderNone,
		}
	}
	unsupported := remote{
		host:     "",
		repo:     "",
		provider: gitops.ProviderUnsupported,
	}
	const schemeSeparator = "://"
	if !strings.Contains(raw, schemeSeparator) {
		authority, path, ok := strings.Cut(raw, ":")
		if !ok || strings.ContainsAny(authority, "/\\") {
			return unsupported
		}
		raw = schemeSSH + schemeSeparator + authority + "/" + path
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return unsupported
	}
	switch u.Scheme {
	case schemeHTTP, schemeHTTPS, schemeSSH:
	default:
		return unsupported
	}
	host := strings.ToLower(u.Hostname())
	repo := strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git")
	if repo == "" {
		return unsupported
	}
	const githubHost, githubHostSuffix, githubHostPrefix = "github.com", ".github.com", "github."
	const gitlabHostMarker = "gitlab"
	provider := gitops.ProviderUnsupported
	switch {
	case host == githubHost, strings.HasSuffix(host, githubHostSuffix), strings.HasPrefix(host, githubHostPrefix):
		provider = gitops.ProviderGitHub
	case strings.Contains(host, gitlabHostMarker):
		provider = gitops.ProviderGitLab
	}
	return remote{
		host:     strings.ToLower(u.Host),
		repo:     repo,
		provider: provider,
	}
}

// cli returns the executable and its missing-installation diagnostic for a supported host.
func (r remote) cli() (name, missingReason string) {
	switch r.provider {
	case gitops.ProviderGitHub:
		return githubCLI, githubMissing
	case gitops.ProviderGitLab:
		return gitlabCLI, gitlabMissing
	case gitops.ProviderUnsupported, gitops.ProviderNone:
		return "", ""
	}
	return "", ""
}

// run invokes the hosting CLI without prompts and captures bounded stdout and stderr separately.
func (r remote) run(
	ctx context.Context,
	binary string,
	args []string,
	input string,
) (stdout, stderr string, err error) {
	env := []string{noPromptEnv, noGitPromptEnv}
	if r.provider == gitops.ProviderGitHub {
		env = append(env, githubNoPromptEnv)
	}
	name, _ := r.cli()
	return proc.RunWithStdinStdout(ctx, name, binary, "", args, env, input, reviewStdoutLimit)
}

// inspectLookup reads all states and falls back to an open-only query when a full page hides active reviews.
func (r remote) inspectLookup(
	ctx context.Context,
	binary string,
	req gitopsuc.ReviewInspectRequest,
) (gitops.HostedReview, error) {
	review, pageLen, err := r.lookup(ctx, binary, req, false)
	if err != nil || review.State == gitops.ReviewStateOpen || pageLen < allResultLimit {
		return review, err
	}
	openReview, _, err := r.lookup(ctx, binary, req, true)
	if err != nil {
		return gitops.HostedReview{}, err
	}
	if openReview.Number > 0 {
		return openReview, nil
	}
	return review, nil
}

// lookup routes to the provider-specific command and checks the requested branch pair and repository.
func (r remote) lookup(
	ctx context.Context,
	binary string,
	req gitopsuc.ReviewInspectRequest,
	openOnly bool,
) (gitops.HostedReview, int, error) {
	args := githubListArgs(r, req, openOnly)
	if r.provider == gitops.ProviderGitLab {
		args = gitlabListArgs(req, openOnly)
	}
	stdout, stderr, err := r.run(ctx, binary, args, "")
	if err != nil {
		return gitops.HostedReview{}, 0, &gitops.CommandError{
			Cause:  err,
			Stderr: stderr,
		}
	}
	var review gitops.HostedReview
	var pageLen int
	if r.provider == gitops.ProviderGitLab {
		review, pageLen, err = parseGitLabReviews(stdout, req.SourceBranch, req.TargetBranch, req.SourceTipOID)
	} else {
		review, pageLen, err = parseGitHubReviews(stdout, r, req.SourceBranch, req.TargetBranch, req.SourceTipOID)
	}
	if err != nil {
		return gitops.HostedReview{}, 0, err
	}
	if openOnly && review.State != gitops.ReviewStateOpen {
		return gitops.HostedReview{}, pageLen, nil
	}
	return review, pageLen, nil
}

// reviewCandidate pairs a normalized hosted review with its activity timestamp for selection.
type reviewCandidate struct {
	review    gitops.HostedReview // Normalized review details.
	updatedAt time.Time           // Most recent update or merge timestamp, zero if absent.
}

// selectHostedReview prefers an open review, then a merged review matching SourceTipOID, then the newest merged review.
func selectHostedReview(candidates []reviewCandidate, sourceTipOID mo.Option[string]) gitops.HostedReview {
	const (
		rankMerged      = 1
		rankMergedExact = 2
		rankOpen        = 3
	)
	tip := strings.TrimSpace(sourceTipOID.OrEmpty())
	var best reviewCandidate
	bestRank := 0
	for _, candidate := range candidates {
		rank := 0
		switch candidate.review.State {
		case gitops.ReviewStateOpen:
			rank = rankOpen
		case gitops.ReviewStateMerged:
			rank = rankMerged
			if tip != "" && strings.EqualFold(candidate.review.HeadOID.OrEmpty(), tip) {
				rank = rankMergedExact
			}
		}
		if rank == 0 {
			continue
		}
		if rank > bestRank || (rank == bestRank && candidatePreferred(candidate, best)) {
			best, bestRank = candidate, rank
		}
	}
	return best.review
}

// candidatePreferred orders candidates by descending timestamp and then descending review number.
func candidatePreferred(candidate, current reviewCandidate) bool {
	if candidate.updatedAt.After(current.updatedAt) {
		return true
	}
	if !current.updatedAt.IsZero() && candidate.updatedAt.Equal(current.updatedAt) {
		return candidate.review.Number > current.review.Number
	}
	return false
}

// parseReviewTime returns the first valid RFC3339 timestamp among candidates.
func parseReviewTime(values ...string) time.Time {
	for _, raw := range values {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if parsed, err := time.Parse(time.RFC3339Nano, trimmed); err == nil {
			return parsed
		}
	}
	return time.Time{}
}

// authFailure recognizes CLI authentication diagnostics without changing the displayed stderr.
func authFailure(provider gitops.ReviewProvider, stderr string) bool {
	const githubLogin, githubNotLoggedIn = "gh auth login", "not logged into"
	const gitlabLogin, gitlabNoToken = "glab auth login", "no token"
	diagnostic := strings.ToLower(stderr)
	if unauthenticatedCode.MatchString(diagnostic) {
		return true
	}
	switch provider {
	case gitops.ProviderGitHub:
		return strings.Contains(diagnostic, githubLogin) || strings.Contains(diagnostic, githubNotLoggedIn)
	case gitops.ProviderGitLab:
		return strings.Contains(diagnostic, gitlabLogin) || strings.Contains(diagnostic, gitlabNoToken)
	case gitops.ProviderUnsupported, gitops.ProviderNone:
		return false
	}
	return false
}

// createdReviewLink extracts the browser URL and number from either CLI's success output.
func createdReviewLink(stdout, marker string) (number int, webURL string) {
	for field := range strings.FieldsSeq(stdout) {
		candidate := strings.Trim(field, "<>()")
		u, err := url.Parse(candidate)
		if err != nil || u.Host == "" || (u.Scheme != schemeHTTPS && u.Scheme != schemeHTTP) {
			continue
		}
		_, suffix, found := strings.Cut(u.Path, marker)
		if found {
			if n, parseErr := strconv.Atoi(suffix); parseErr == nil && n > 0 {
				return n, candidate
			}
		}
	}
	return 0, ""
}
