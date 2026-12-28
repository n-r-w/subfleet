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
	reviewTimeout     = 30 * time.Second
	reviewStdoutLimit = 1 << 20
	repoFlag          = "--repo"
	titleFlag         = "--title"
	draftFlag         = "--draft"
	listCommand       = "list"
	createCommand     = "create"
	resultLimit       = "10"
	bodyFromStdin     = "-"
	schemeHTTP        = "http"
	schemeHTTPS       = "https"
	schemeSSH         = "ssh"
	noPromptEnv       = "NO_PROMPT=1"
	noGitPromptEnv    = "GIT_TERMINAL_PROMPT=0"
	noRemoteReason    = "No Git remote is configured for this review."
	unsupportedReason = "This Git host is not supported. You can still generate and copy both fields."
	recheckMessage    = "review creation may have succeeded; check for an open review before retrying"
)

// unauthenticatedCode matches a standalone HTTP status code in a CLI diagnostic.
var unauthenticatedCode = regexp.MustCompile(`\b401\b`)

// Service runs the hosting CLI for the configured remote.
type Service struct{}

// Service implements the hosted review port.
var _ gitopsuc.HostedReviewer = (*Service)(nil)

// New constructs a hosted review adapter.
func New() *Service { return &Service{} }

// InspectReview checks for an open review of the selected branch pair.
func (*Service) InspectReview(ctx context.Context, req gitopsuc.ReviewInspectRequest) (gitops.ReviewStatus, error) {
	r := parseRemote(req.RemoteURL)
	name, missingReason := r.cli()
	status := gitops.ReviewStatus{
		Provider: r.provider, Host: mo.EmptyableToOption(r.host), Repo: mo.EmptyableToOption(r.repo),
		Remote: mo.None[string](), CLIName: mo.EmptyableToOption(name),
		CLIStatus: gitops.CLIReady, CLIReason: mo.None[string](),
		SourceBranch: req.SourceBranch, TargetBranch: req.TargetBranch,
		SourceTipOID: mo.None[string](), TargetTipOID: mo.None[string](),
		SourcePublished: false, SourceAhead: 0, SourceBehind: 0, SameBranch: req.SourceBranch == req.TargetBranch,
		CommitCount: 0, LookupStatus: gitops.LookupUnavailable, LookupError: mo.None[string](),
		Existing: mo.None[gitops.HostedReview](), SourceBranches: nil, TargetBranches: nil,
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
	review, err := r.lookup(ctx, binary, req)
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
	stdout, stderr, status, err := r.run(ctx, binary, args, req.Description)
	if err != nil {
		if ambiguousCreate(err, stderr, status) {
			err = fmt.Errorf("%s: %w", recheckMessage, err)
		}
		return gitops.CreateReviewResult{}, &gitops.CommandError{Cause: err, Stderr: stderr}
	}
	number, webURL := createdReviewLink(stdout, marker)
	if number > 0 {
		return gitops.CreateReviewResult{Review: gitops.HostedReview{
			Number: number, Title: req.Title, URL: webURL, Draft: req.Draft,
		}}, nil
	}

	// A successful CLI exit is not safe to retry even if its output does not identify the new review.
	review, err := r.lookup(ctx, binary, gitopsuc.ReviewInspectRequest{
		RemoteURL: req.RemoteURL, SourceBranch: req.SourceBranch, TargetBranch: req.TargetBranch,
	})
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
		return remote{host: "", repo: "", provider: gitops.ProviderNone}
	}
	unsupported := remote{host: "", repo: "", provider: gitops.ProviderUnsupported}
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
	return remote{host: strings.ToLower(u.Host), repo: repo, provider: provider}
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
) (stdout, stderr string, status int, err error) {
	env := []string{noPromptEnv, noGitPromptEnv}
	if r.provider == gitops.ProviderGitHub {
		env = append(env, githubNoPromptEnv)
	}
	name, _ := r.cli()
	return proc.RunWithStdinStdout(ctx, name, binary, "", args, env, input, reviewStdoutLimit)
}

// lookup routes to the provider-specific command and checks the requested branch pair and repository.
func (r remote) lookup(
	ctx context.Context,
	binary string,
	req gitopsuc.ReviewInspectRequest,
) (gitops.HostedReview, error) {
	args := githubListArgs(r, req)
	if r.provider == gitops.ProviderGitLab {
		args = gitlabListArgs(req)
	}
	stdout, stderr, _, err := r.run(ctx, binary, args, "")
	if err != nil {
		return gitops.HostedReview{}, &gitops.CommandError{Cause: err, Stderr: stderr}
	}
	if r.provider == gitops.ProviderGitLab {
		return gitlabReview(stdout, req.SourceBranch, req.TargetBranch)
	}
	return githubReview(stdout, r, req.SourceBranch, req.TargetBranch)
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

// ambiguousCreate recognizes errors that cannot establish whether the host accepted the submission.
func ambiguousCreate(err error, stderr string, status int) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) ||
		errors.Is(err, exec.ErrWaitDelay) {
		return true
	}
	var exitErr *exec.ExitError
	if status < 0 && errors.As(err, &exitErr) {
		return true
	}
	diagnostic := strings.ToLower(strings.TrimSpace(stderr))
	if strings.HasSuffix(diagnostic, ": eof") {
		return true
	}
	for _, marker := range []string{
		"timeout", "timed out", "connection reset", "connection closed",
		"unexpected eof", "broken pipe", "http 500", "http 502", "http 503", "http 504",
	} {
		if strings.Contains(diagnostic, marker) {
			return true
		}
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
