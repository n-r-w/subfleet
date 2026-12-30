//go:build !integration

package hostreview

import (
	"testing"

	"github.com/samber/mo"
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
	got, _, err := parseGitHubReviews("["+fork+","+same+"]", r, "topic", "main", mo.None[string]())

	// Assert only the same repository matches.
	require.NoError(t, err)
	require.Equal(t, gitops.HostedReview{
		Number:  2,
		Title:   "Title",
		URL:     "https://github.com/team/repo/pull/2",
		Draft:   true,
		State:   gitops.ReviewStateOpen,
		HeadOID: mo.None[string](),
	}, got)

	// Act on an otherwise identical response with only the fork.
	got, _, err = parseGitHubReviews("["+fork+"]", r, "topic", "main", mo.None[string]())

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
	got, _, err := parseGitLabReviews("["+fork+","+unknown+","+same+"]", "topic", "main", mo.None[string]())

	// Assert lookup returns the same-project IID rather than the global ID.
	require.NoError(t, err)
	require.Equal(t, gitops.HostedReview{
		Number:  3,
		Title:   "Draft: Title",
		URL:     "https://gitlab.com/group/sub/repo/-/merge_requests/3",
		Draft:   true,
		State:   gitops.ReviewStateOpen,
		HeadOID: mo.None[string](),
	}, got)

	// Act on a response containing just the fork and unknown project.
	got, _, err = parseGitLabReviews("["+fork+","+unknown+"]", "topic", "main", mo.None[string]())

	// Assert neither candidate establishes a match.
	require.NoError(t, err)
	require.Zero(t, got)
}

// TestGitHubLookupStateSelection prefers open reviews, matches merged heads, and ignores closed PRs.
func TestGitHubLookupStateSelection(t *testing.T) {
	t.Parallel()
	r := remote{
		host:     "github.com",
		repo:     "team/repo",
		provider: gitops.ProviderGitHub,
	}
	const (
		openPR = `{"number":10,"title":"Open","url":"https://github.com/team/repo/pull/10","isDraft":false,` +
			`"state":"OPEN","headRefOid":"1111111111111111111111111111111111111111","updatedAt":"2026-12-29T10:00:00Z",` +
			`"headRefName":"topic","baseRefName":"main","headRepository":{"name":"repo"},"headRepositoryOwner":{"login":"team"}}`
		mergedOlder = `{"number":8,"title":"Merged old","url":"https://github.com/team/repo/pull/8","isDraft":false,` +
			`"state":"MERGED","headRefOid":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","mergedAt":"2026-12-28T10:00:00Z",` +
			`"updatedAt":"2026-12-28T10:00:00Z","headRefName":"topic","baseRefName":"main",` +
			`"headRepository":{"name":"repo"},"headRepositoryOwner":{"login":"team"}}`
		mergedNewer = `{"number":9,"title":"Merged new","url":"https://github.com/team/repo/pull/9","isDraft":false,` +
			`"state":"MERGED","headRefOid":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","mergedAt":"2026-12-30T10:00:00Z",` +
			`"updatedAt":"2026-12-30T10:00:00Z","headRefName":"topic","baseRefName":"main",` +
			`"headRepository":{"name":"repo"},"headRepositoryOwner":{"login":"team"}}`
		closedPR = `{"number":11,"title":"Closed","url":"https://github.com/team/repo/pull/11","isDraft":false,` +
			`"state":"CLOSED","headRefOid":"cccccccccccccccccccccccccccccccccccccccc","updatedAt":"2026-12-30T12:00:00Z",` +
			`"headRefName":"topic","baseRefName":"main","headRepository":{"name":"repo"},"headRepositoryOwner":{"login":"team"}}`
	)

	// Act when open, merged, and closed PRs coexist.
	got, _, err := parseGitHubReviews(
		"["+closedPR+","+mergedNewer+","+openPR+"]",
		r,
		"topic",
		"main",
		mo.None[string](),
	)
	// Assert open takes precedence over newer merged and closed entries.
	require.NoError(t, err)
	require.Equal(t, gitops.HostedReview{
		Number:  10,
		Title:   "Open",
		URL:     "https://github.com/team/repo/pull/10",
		Draft:   false,
		State:   gitops.ReviewStateOpen,
		HeadOID: mo.Some("1111111111111111111111111111111111111111"),
	}, got)

	// Act when no open PR exists and an older merged PR matches the local tip exactly.
	got, _, err = parseGitHubReviews(
		"["+closedPR+","+mergedNewer+","+mergedOlder+"]",
		r, "topic", "main", mo.Some("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"),
	)
	// Assert the exact head match wins over a newer merged PR and closed PR.
	require.NoError(t, err)
	require.Equal(t, gitops.HostedReview{
		Number:  8,
		Title:   "Merged old",
		URL:     "https://github.com/team/repo/pull/8",
		Draft:   false,
		State:   gitops.ReviewStateMerged,
		HeadOID: mo.Some("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"),
	}, got)

	// Act when no open PR exists and no merged PR matches SourceTipOID directly.
	got, _, err = parseGitHubReviews(
		"["+closedPR+","+mergedOlder+","+mergedNewer+"]",
		r,
		"topic",
		"main",
		mo.None[string](),
	)
	// Assert the most recent merged PR is returned and closed is ignored.
	require.NoError(t, err)
	require.Equal(t, 9, got.Number)
	require.Equal(t, gitops.ReviewStateMerged, got.State)

	// Act when only a closed unmerged PR exists.
	got, _, err = parseGitHubReviews("["+closedPR+"]", r, "topic", "main", mo.None[string]())
	// Assert a closed PR does not block creating a new review.
	require.NoError(t, err)
	require.Zero(t, got)
}

// TestGitLabLookupStateSelection prefers active MRs, matches merged heads, and ignores closed MRs.
func TestGitLabLookupStateSelection(t *testing.T) {
	t.Parallel()
	const (
		lockedMR = `{"iid":20,"title":"Merging","web_url":"https://gitlab.com/team/repo/-/merge_requests/20",` +
			`"draft":false,"state":"locked","sha":"1111111111111111111111111111111111111111",` +
			`"updated_at":"2026-12-29T10:00:00Z","source_branch":"topic","target_branch":"main",` +
			`"source_project_id":4,"target_project_id":4}`
		mergedOlder = `{"iid":18,"title":"Merged old","web_url":"https://gitlab.com/team/repo/-/merge_requests/18",` +
			`"draft":false,"state":"merged","sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",` +
			`"merged_at":"2026-12-28T10:00:00Z","updated_at":"2026-12-28T10:00:00Z",` +
			`"source_branch":"topic","target_branch":"main","source_project_id":4,"target_project_id":4}`
		mergedNewer = `{"iid":19,"title":"Merged new","web_url":"https://gitlab.com/team/repo/-/merge_requests/19",` +
			`"draft":false,"state":"merged","sha":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",` +
			`"merged_at":"2026-12-30T10:00:00Z","updated_at":"2026-12-30T10:00:00Z",` +
			`"source_branch":"topic","target_branch":"main","source_project_id":4,"target_project_id":4}`
		closedMR = `{"iid":21,"title":"Closed","web_url":"https://gitlab.com/team/repo/-/merge_requests/21",` +
			`"draft":false,"state":"closed","sha":"cccccccccccccccccccccccccccccccccccccccc",` +
			`"updated_at":"2026-12-30T12:00:00Z","source_branch":"topic","target_branch":"main",` +
			`"source_project_id":4,"target_project_id":4}`
	)

	// Act when locked, merged, and closed MRs coexist.
	got, _, err := parseGitLabReviews("["+closedMR+","+mergedNewer+","+lockedMR+"]", "topic", "main", mo.None[string]())
	// Assert locked counts as active open and beats completed MRs.
	require.NoError(t, err)
	require.Equal(t, gitops.HostedReview{
		Number:  20,
		Title:   "Merging",
		URL:     "https://gitlab.com/team/repo/-/merge_requests/20",
		Draft:   false,
		State:   gitops.ReviewStateOpen,
		HeadOID: mo.Some("1111111111111111111111111111111111111111"),
	}, got)

	// Act when no active MR exists and an older merged MR matches SourceTipOID.
	got, _, err = parseGitLabReviews(
		"["+closedMR+","+mergedNewer+","+mergedOlder+"]",
		"topic", "main", mo.Some("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"),
	)
	// Assert the exact SHA match wins.
	require.NoError(t, err)
	require.Equal(t, gitops.HostedReview{
		Number:  18,
		Title:   "Merged old",
		URL:     "https://gitlab.com/team/repo/-/merge_requests/18",
		Draft:   false,
		State:   gitops.ReviewStateMerged,
		HeadOID: mo.Some("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"),
	}, got)

	// Act when only closed MRs exist.
	got, _, err = parseGitLabReviews("["+closedMR+"]", "topic", "main", mo.None[string]())
	// Assert closed MRs are ignored.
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
