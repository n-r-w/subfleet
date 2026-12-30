package hostreview

import (
	"encoding/json/v2"
	"fmt"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/gitops"
	gitopsuc "github.com/n-r-w/subfleet/internal/usecase/gitops"
)

// GitHub CLI identity, argv, and pull request link format.
const (
	githubCLI     = "gh"
	githubMissing = "gh is not installed on the Subfleet host. " +
		"You can still generate and copy both fields, then create the PR on GitHub."
	githubNoPromptEnv  = "GH_PROMPT_DISABLED=1"
	githubReviewMarker = "/pull/"
	githubPR           = "pr"
	githubHead         = "--head"
	githubBase         = "--base"
	githubState        = "--state"
	githubOpen         = "open"
	githubAll          = "all"
	githubStateOpen    = "OPEN"
	githubStateMerged  = "MERGED"
	githubJSON         = "--json"
	githubFields       = "number,title,url,isDraft,state,headRefOid,mergedAt,updatedAt," +
		"headRefName,baseRefName,headRepository,headRepositoryOwner"
	githubLimit    = "--limit"
	githubBodyFile = "--body-file"
)

// githubListArgs requests pull requests for the selected branch pair, either open-only or all states.
func githubListArgs(r remote, req gitopsuc.ReviewInspectRequest, openOnly bool) []string {
	state, limit := githubAll, allResultLimitStr
	if openOnly {
		state, limit = githubOpen, openResultLimitStr
	}
	return []string{
		githubPR, listCommand, repoFlag, r.host + "/" + r.repo,
		githubState, state, githubHead, req.SourceBranch, githubBase, req.TargetBranch,
		githubJSON, githubFields, githubLimit, limit,
	}
}

// githubCreateArgs supplies the explicit head to prevent implicit pushing or forking.
func githubCreateArgs(r remote, req gitopsuc.ReviewCreateRequest) []string {
	args := []string{
		githubPR, createCommand, repoFlag, r.host + "/" + r.repo,
		githubHead, req.SourceBranch, githubBase, req.TargetBranch,
		titleFlag, req.Title, githubBodyFile, bodyFromStdin,
	}
	if req.Draft {
		args = append(args, draftFlag)
	}
	return args
}

// githubPullRequest is the subset of gh JSON used for identification, state selection, and fork filtering.
type githubPullRequest struct {
	Number         int    `json:"number"`      // Repository-local PR number.
	Title          string `json:"title"`       // Title returned by GitHub.
	URL            string `json:"url"`         // Browser URL.
	Draft          bool   `json:"isDraft"`     // Whether the PR is a draft.
	State          string `json:"state"`       // Lifecycle state returned by GitHub.
	HeadOID        string `json:"headRefOid"`  // Head commit SHA reported by GitHub.
	MergedAt       string `json:"mergedAt"`    // Merge timestamp, non-empty when merged.
	UpdatedAt      string `json:"updatedAt"`   // Last update timestamp.
	Head           string `json:"headRefName"` // Source branch.
	Base           string `json:"baseRefName"` // Target branch.
	HeadRepository struct {
		Name string `json:"name"` // Source repository's name.
	} `json:"headRepository"` // Source repository identity without its owner.
	HeadRepositoryOwner struct {
		Login string `json:"login"` // Owner login of the source repository.
	} `json:"headRepositoryOwner"` // Owner identity for the source repository.
}

// parseGitHubReviews extracts the best matching same-repository pull request and raw page length.
func parseGitHubReviews(
	data string,
	r remote,
	source, target string,
	sourceTipOID mo.Option[string],
) (gitops.HostedReview, int, error) {
	var reviews []githubPullRequest
	if err := json.Unmarshal([]byte(data), &reviews); err != nil {
		return gitops.HostedReview{}, 0, fmt.Errorf("decode GitHub pull requests: %w", err)
	}
	candidates := make([]reviewCandidate, 0, len(reviews))
	for i := range reviews {
		pr := &reviews[i]
		repo := pr.HeadRepositoryOwner.Login + "/" + pr.HeadRepository.Name
		if pr.Number <= 0 || pr.URL == "" || pr.Head != source || pr.Base != target ||
			!strings.EqualFold(repo, r.repo) {
			continue
		}
		state, ok := normalizeGitHubState(pr.State, pr.MergedAt)
		if !ok {
			continue
		}
		candidates = append(candidates, reviewCandidate{
			review: gitops.HostedReview{
				Number:  pr.Number,
				Title:   pr.Title,
				URL:     pr.URL,
				Draft:   pr.Draft,
				State:   state,
				HeadOID: mo.EmptyableToOption(strings.TrimSpace(pr.HeadOID)),
			},
			updatedAt: parseReviewTime(pr.MergedAt, pr.UpdatedAt),
		})
	}
	return selectHostedReview(candidates, sourceTipOID), len(reviews), nil
}

// normalizeGitHubState maps GitHub pull request states, skipping unmerged closed requests.
func normalizeGitHubState(rawState, mergedAt string) (gitops.HostedReviewState, bool) {
	if strings.TrimSpace(mergedAt) != "" || strings.EqualFold(strings.TrimSpace(rawState), githubStateMerged) {
		return gitops.ReviewStateMerged, true
	}
	switch strings.ToUpper(strings.TrimSpace(rawState)) {
	case "", githubStateOpen:
		return gitops.ReviewStateOpen, true
	default:
		return "", false
	}
}
