//go:build !integration

package hostreview

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/gitops"
	gitopsuc "github.com/n-r-w/subfleet/internal/usecase/gitops"
)

// TestGitLabCreateArgs pins both projects to the requested GitLab remote.
func TestGitLabCreateArgs(t *testing.T) {
	t.Parallel()

	// Arrange a same-project review submission.
	req := gitopsuc.ReviewCreateRequest{
		RemoteURL:    "https://gitlab.example/team/repo.git",
		SourceBranch: "topic",
		TargetBranch: "main",
		Title:        "Title",
		Description:  "Description",
		Draft:        false,
	}

	// Act by building the hosting CLI arguments.
	args := gitlabCreateArgs(req)

	// Assert the source and destination projects are both explicit.
	require.Equal(t, []string{
		"mr", "create", "--repo", req.RemoteURL, "--head", req.RemoteURL,
		"--source-branch", req.SourceBranch, "--target-branch", req.TargetBranch,
		"--title", req.Title, "--description-file", "-", "--no-editor", "--yes",
	}, args)
}

// TestParseRemote covers supported transport forms and preserves nested namespaces.
func TestParseRemote(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		raw, host, repo string
		provider        gitops.ReviewProvider
	}{
		{"https://user@github.com:443/Team/Repo.git", "github.com:443", "Team/Repo", gitops.ProviderGitHub},
		{"http://edge.github.com/team/repo", "edge.github.com", "team/repo", gitops.ProviderGitHub},
		{"ssh://git@github.example.org:2222/team/repo.git", "github.example.org:2222", "team/repo", gitops.ProviderGitHub},
		{"git@gitlab.example.org:group/sub/repo.git", "gitlab.example.org", "group/sub/repo", gitops.ProviderGitLab},
		{"https://gitlab.com/group/sub/repo.git", "gitlab.com", "group/sub/repo", gitops.ProviderGitLab},
		{"https://example.org/group/repo", "example.org", "group/repo", gitops.ProviderUnsupported},
		{"/checkout/repo.git", "", "", gitops.ProviderUnsupported},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			t.Parallel()

			// Act by parsing the configured remote without contacting the host.
			got := parseRemote(tc.raw)

			// Assert host identity, full repository path, and provider.
			require.Equal(t, remote{
				host:     tc.host,
				repo:     tc.repo,
				provider: tc.provider,
			}, got)
		})
	}
}

// TestGitHubLookupRejectsFork checks that a same-named branch in a fork never wins.
func TestGitHubLookupRejectsFork(t *testing.T) {
	t.Parallel()

	// Arrange a fork followed by a case-insensitive same-repository match.
	const fork = `{"number":1,"headRefName":"topic","baseRefName":"main",` +
		`"headRepository":{"name":"Repo"},"headRepositoryOwner":{"login":"fork"}}`
	const same = `{"number":2,"title":"Title","url":"https://github.com/team/repo/pull/2","isDraft":true,` +
		`"headRefName":"topic","baseRefName":"main","headRepository":{"name":"Repo"},"headRepositoryOwner":{"login":"TEAM"}}`
	r := remote{
		host:     "github.com",
		repo:     "team/repo",
		provider: gitops.ProviderGitHub,
	}

	// Act on a response containing both entries.
	got, err := githubReview("["+fork+","+same+"]", r, "topic", "main")

	// Assert only the same repository matches.
	require.NoError(t, err)
	require.Equal(t, gitops.HostedReview{
		Number: 2,
		Title:  "Title",
		URL:    "https://github.com/team/repo/pull/2",
		Draft:  true,
	}, got)

	// Act on an otherwise identical response with only the fork.
	got, err = githubReview("["+fork+"]", r, "topic", "main")

	// Assert lookup returns no review rather than the fork.
	require.NoError(t, err)
	require.Zero(t, got)
}

// TestGitLabLookupRejectsFork checks project IDs and the project-local merge request IID.
func TestGitLabLookupRejectsFork(t *testing.T) {
	t.Parallel()

	// Arrange a fork, an entry lacking project identity, and a valid same-project MR.
	const fork = `{"iid":1,"source_branch":"topic","target_branch":"main","source_project_id":3,"target_project_id":4}`
	const unknown = `{"iid":2,"source_branch":"topic","target_branch":"main"}`
	const same = `{"id":99,"iid":3,"title":"Draft: Title",` +
		`"web_url":"https://gitlab.com/group/sub/repo/-/merge_requests/3",` +
		`"draft":true,"source_branch":"topic","target_branch":"main","source_project_id":4,"target_project_id":4}`

	// Act on the response in provider order.
	got, err := gitlabReview("["+fork+","+unknown+","+same+"]", "topic", "main")

	// Assert lookup returns the same-project IID rather than the global ID.
	require.NoError(t, err)
	require.Equal(t, gitops.HostedReview{
		Number: 3,
		Title:  "Draft: Title",
		URL:    "https://gitlab.com/group/sub/repo/-/merge_requests/3",
		Draft:  true,
	}, got)

	// Act on a response containing just the fork and unknown project.
	got, err = gitlabReview("["+fork+","+unknown+"]", "topic", "main")

	// Assert neither candidate establishes a match.
	require.NoError(t, err)
	require.Zero(t, got)
}

// TestAuthFailure distinguishes CLI authentication diagnostics from unrelated failures.
func TestAuthFailure(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		provider gitops.ReviewProvider
		stderr   string
		want     bool
	}{
		{gitops.ProviderGitHub, "Please run gh auth login", true},
		{gitops.ProviderGitHub, "Not logged into github.com", true},
		{gitops.ProviderGitLab, "glab auth login is required", true},
		{gitops.ProviderGitLab, "NO TOKEN configured", true},
		{gitops.ProviderGitLab, "HTTP 401 Unauthorized", true},
		{gitops.ProviderGitHub, "HTTP 401 Unauthorized", true},
		{gitops.ProviderGitHub, "HTTP 503 Service Unavailable", false},
		{gitops.ProviderGitLab, "failed to access project 4019", false},
	} {
		t.Run(tc.stderr+"/"+string(tc.provider), func(t *testing.T) {
			t.Parallel()

			// Act by classifying the provider diagnostic.
			got := authFailure(tc.provider, tc.stderr)

			// Assert only authentication errors enter the unauthenticated fallback.
			require.Equal(t, tc.want, got)
		})
	}
}
