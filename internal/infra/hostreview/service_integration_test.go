//go:build integration

package hostreview

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/gitops"
	gitopsuc "github.com/n-r-w/subfleet/internal/usecase/gitops"
)

// TestHostedReviewCLI exercises CLI fallback, repository filtering, and create end to end.
//
//nolint:paralleltest // These scenarios replace the process-wide PATH for exec.LookPath.
func TestHostedReviewCLI(t *testing.T) {
	// Arrange a private PATH and a conflicting GitLab head project inherited by the fixture.
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	const unrelatedHead = "https://gitlab.com/unrelated/project.git"
	t.Setenv("GITLAB_HEAD_REPO", unrelatedHead)
	for _, tc := range []struct {
		binary, remote, repo, missing, auth, listFlags, openListFlags, createFlags string
		listJSON, closedEntry, url                                                 string
	}{
		{
			"gh", "git@github.com:team/repo.git", "team/repo",
			"gh is not installed on the Subfleet host. " +
				"You can still generate and copy both fields, then create the PR on GitHub.",
			"Please run gh auth login",
			"--repo github.com/team/repo --state all --head topic --base main " +
				"--json number,title,url,isDraft,state,headRefOid,mergedAt,updatedAt," +
				"headRefName,baseRefName,headRepository,headRepositoryOwner --limit 20",
			"--repo github.com/team/repo --state open --head topic --base main " +
				"--json number,title,url,isDraft,state,headRefOid,mergedAt,updatedAt," +
				"headRefName,baseRefName,headRepository,headRepositoryOwner --limit 10",
			"--repo github.com/team/repo --head topic --base main --title Title --body-file - --draft",
			`[{"number":1,"headRefName":"topic","baseRefName":"main",` +
				`"headRepository":{"name":"repo"},"headRepositoryOwner":{"login":"fork"}},` +
				`{"number":2,"title":"Title","url":"https://github.com/team/repo/pull/2","isDraft":true,` +
				`"state":"OPEN","headRefName":"topic","baseRefName":"main",` +
				`"headRepository":{"name":"repo"},"headRepositoryOwner":{"login":"team"}}]`,
			`{"number":9,"title":"Closed","url":"https://github.com/team/repo/pull/9","isDraft":false,` +
				`"state":"CLOSED","headRefName":"topic","baseRefName":"main",` +
				`"headRepository":{"name":"repo"},"headRepositoryOwner":{"login":"team"}}`,
			"https://github.com/team/repo/pull/2",
		},
		{
			"glab", "https://gitlab.com/team/sub/repo.git", "team/sub/repo",
			"glab is not installed on the Subfleet host. " +
				"You can still generate and copy both fields, then create the MR on GitLab.",
			"Please run glab auth login",
			"--repo https://gitlab.com/team/sub/repo.git --source-branch topic --target-branch main " +
				"--all --order updated_at --sort desc --output json --per-page 20",
			"--repo https://gitlab.com/team/sub/repo.git --source-branch topic --target-branch main " +
				"--output json --per-page 10",
			"--repo https://gitlab.com/team/sub/repo.git --head https://gitlab.com/team/sub/repo.git " +
				"--source-branch topic --target-branch main --title Title --description-file - --no-editor --yes --draft",
			`[{"iid":1,"source_project_id":1,"target_project_id":2,"source_branch":"topic","target_branch":"main"},` +
				`{"iid":2,"title":"Title","web_url":"https://gitlab.com/team/sub/repo/-/merge_requests/2","draft":true,` +
				`"state":"opened","source_project_id":2,"target_project_id":2,"source_branch":"topic","target_branch":"main"}]`,
			`{"iid":9,"title":"Closed","web_url":"https://gitlab.com/team/sub/repo/-/merge_requests/9","draft":false,` +
				`"state":"closed","source_project_id":2,"target_project_id":2,"source_branch":"topic","target_branch":"main"}`,
			"https://gitlab.com/team/sub/repo/-/merge_requests/2",
		},
	} {
		t.Run(tc.binary, func(t *testing.T) {
			svc := New()
			inspect := gitopsuc.ReviewInspectRequest{
				RemoteURL:    tc.remote,
				SourceBranch: "topic",
				TargetBranch: "main",
				SourceTipOID: mo.None[string](),
			}
			create := gitopsuc.ReviewCreateRequest{
				RemoteURL:    tc.remote,
				SourceBranch: "topic",
				TargetBranch: "main",
				Title:        "Title",
				Description:  "first\nsecond",
				Draft:        true,
			}
			binary := filepath.Join(dir, tc.binary)

			// Act before installing the test CLI.
			status, err := svc.InspectReview(t.Context(), inspect)

			// Assert missing CLI is a fallback state with an actionable diagnostic.
			require.NoError(t, err)
			require.Equal(t, gitops.CLIMissing, status.CLIStatus)
			require.Equal(t, tc.missing, status.CLIReason.OrEmpty())

			// Arrange a CLI that requires authentication.
			writeReviewCLI(t, binary, "printf '%s\\n' '"+tc.auth+"' >&2; exit 1")
			// Act on the same pair.
			status, err = svc.InspectReview(t.Context(), inspect)
			// Assert the original stderr is retained in the authentication fallback.
			require.NoError(t, err)
			require.Equal(t, gitops.CLIUnauthenticated, status.CLIStatus)
			require.Equal(t, tc.auth+"\n", status.CLIReason.OrEmpty())

			// Arrange a CLI that checks non-interactive mode, argv, and the piped body.
			prompt := `[ "$1" = mr ] && [ "$GITLAB_HEAD_REPO" = '` + unrelatedHead + `' ] || exit 4; `
			if tc.binary == "gh" {
				prompt = `[ "$1" = pr ] && [ "$GH_PROMPT_DISABLED" = 1 ] || exit 4; `
			}
			writeReviewCLI(t, binary, prompt+`[ "$NO_PROMPT/$GIT_TERMINAL_PROMPT" = 1/0 ] || exit 5
action=$2
shift 2
case "$action" in
list) [ "$*" = '`+tc.listFlags+`' ] || exit 6; printf '%s\n' '`+tc.listJSON+`';;
create) [ "$*" = '`+tc.createFlags+`' ] || exit 7
[ "$(/bin/cat)" = 'first
second' ] || exit 8
printf '%s\n' 'Created review: `+tc.url+`';;
*) exit 9;;
esac`)

			// Act by inspecting and then separately submitting the explicit draft request.
			status, err = svc.InspectReview(t.Context(), inspect)
			require.NoError(t, err)
			// Assert the same-repository review was selected, not the fork.
			require.Equal(t, gitops.LookupFound, status.LookupStatus)
			require.Equal(t, tc.repo, status.Repo.OrEmpty())
			require.Equal(t, 2, status.Existing.OrEmpty().Number)

			// Act on the create port directly; duplicate prevention belongs to the use case.
			result, err := svc.CreateReview(t.Context(), create)
			// Assert the CLI accepted the exact arguments and returned the created review.
			require.NoError(t, err)
			require.Equal(t, gitops.HostedReview{
				Number:  2,
				Title:   "Title",
				URL:     tc.url,
				Draft:   true,
				State:   gitops.ReviewStateOpen,
				HeadOID: mo.None[string](),
			}, result.Review)

			// Arrange successful creation with no parseable number, verifying recovery uses open-only lookup.
			writeReviewCLI(t, binary, `action=$2
shift 2
case "$action" in
create) printf '%s\n' 'Created';;
list) [ "$*" = '`+tc.openListFlags+`' ] || exit 6; printf '%s\n' '`+tc.listJSON+`';;
*) exit 9;;
esac`)
			// Act again through the create port.
			result, err = svc.CreateReview(t.Context(), create)
			// Assert the open-only lookup recovers the same-project review.
			require.NoError(t, err)
			require.Equal(t, tc.url, result.Review.URL)

			// Arrange a full page of closed reviews hiding an open review on an older page.
			fullPage := "[" + tc.closedEntry + strings.Repeat(","+tc.closedEntry, allResultLimit-1) + "]"
			writeReviewCLI(t, binary, `action=$2
shift 2
case "$action" in
list)
  if [ "$*" = '`+tc.listFlags+`' ]; then
    printf '%s\n' '`+fullPage+`'
  elif [ "$*" = '`+tc.openListFlags+`' ]; then
    printf '%s\n' '`+tc.listJSON+`'
  else
    exit 6
  fi ;;
*) exit 9;;
esac`)
			// Act by inspecting the pair with a saturated all-states page.
			status, err = svc.InspectReview(t.Context(), inspect)
			// Assert the open-only fallback recovers the active review.
			require.NoError(t, err)
			require.Equal(t, gitops.LookupFound, status.LookupStatus)
			require.Equal(t, 2, status.Existing.OrEmpty().Number)
			require.Equal(t, gitops.ReviewStateOpen, status.Existing.OrEmpty().State)

			// Arrange a CLI that loses the response without knowing the submission outcome.
			writeReviewCLI(t, binary, "printf 'Post request: EOF\\n' >&2; exit 1")
			// Act on the create port against the failed transport.
			_, err = svc.CreateReview(t.Context(), create)
			// Assert the operator is directed to recheck instead of immediately retrying.
			require.ErrorContains(t, err, "check for an open review before retrying")
			var transportErr *gitops.CommandError
			require.ErrorAs(t, err, &transportErr)
			require.Equal(t, "Post request: EOF\n", transportErr.Stderr)

			// Arrange a definite CLI rejection without transport diagnostic markers.
			writeReviewCLI(t, binary, "printf 'title rejected\\n' >&2; exit 9")
			// Act by attempting to create the review.
			_, err = svc.CreateReview(t.Context(), create)
			// Assert generic recovery guidance and the original CLI diagnostics and exit cause.
			require.ErrorContains(t, err, "check for an open review before retrying")
			var rejected *gitops.CommandError
			require.ErrorAs(t, err, &rejected)
			require.Equal(t, "title rejected\n", rejected.Stderr)
			var exitErr *exec.ExitError
			require.ErrorAs(t, err, &exitErr)
			require.Equal(t, 9, exitErr.ExitCode())

			// Arrange a live subprocess that cannot finish before the caller's deadline.
			writeReviewCLI(t, binary, "printf 'request sent\\n' >&2; exec /bin/sleep 30")
			ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
			defer cancel()
			// Act on the create port with the earlier deadline.
			_, err = svc.CreateReview(ctx, create)
			// Assert the caller can detect the deadline and retains the original stderr.
			require.ErrorIs(t, err, context.DeadlineExceeded)
			var commandErr *gitops.CommandError
			require.ErrorAs(t, err, &commandErr)
			require.Equal(t, "request sent\n", commandErr.Stderr)
		})
	}
}

// writeReviewCLI replaces the executable with a shell fixture for the next operation.
func writeReviewCLI(t *testing.T, path, body string) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o700))
}
