package hostreview

import (
	"encoding/json/v2"
	"fmt"
	"strings"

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
	githubJSON         = "--json"
	githubFields       = "number,title,url,isDraft,headRefName,baseRefName,headRepository,headRepositoryOwner"
	githubLimit        = "--limit"
	githubBodyFile     = "--body-file"
)

// githubListArgs requests only open pull requests for the selected branch pair.
func githubListArgs(r remote, req gitopsuc.ReviewInspectRequest) []string {
	return []string{
		githubPR, listCommand, repoFlag, r.host + "/" + r.repo,
		githubState, githubOpen, githubHead, req.SourceBranch, githubBase, req.TargetBranch,
		githubJSON, githubFields, githubLimit, resultLimit,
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

// githubPullRequest is the subset of gh JSON used for identification and fork filtering.
type githubPullRequest struct {
	Number         int    `json:"number"`      // Repository-local PR number.
	Title          string `json:"title"`       // Title returned by GitHub.
	URL            string `json:"url"`         // Browser URL.
	Draft          bool   `json:"isDraft"`     // Whether the PR is a draft.
	Head           string `json:"headRefName"` // Source branch.
	Base           string `json:"baseRefName"` // Target branch.
	HeadRepository struct {
		Name string `json:"name"` // Source repository's name.
	} `json:"headRepository"` // Source repository identity without its owner.
	HeadRepositoryOwner struct {
		Login string `json:"login"` // Owner login of the source repository.
	} `json:"headRepositoryOwner"` // Owner identity for the source repository.
}

// githubReview extracts the first open matching same-repository pull request.
func githubReview(data string, r remote, source, target string) (gitops.HostedReview, error) {
	var reviews []githubPullRequest
	if err := json.Unmarshal([]byte(data), &reviews); err != nil {
		return gitops.HostedReview{}, fmt.Errorf("decode GitHub pull requests: %w", err)
	}
	for _, pr := range reviews {
		repo := pr.HeadRepositoryOwner.Login + "/" + pr.HeadRepository.Name
		if pr.Number > 0 && pr.URL != "" && pr.Head == source && pr.Base == target && strings.EqualFold(repo, r.repo) {
			return gitops.HostedReview{
				Number: pr.Number,
				Title:  pr.Title,
				URL:    pr.URL,
				Draft:  pr.Draft,
			}, nil
		}
	}
	return gitops.HostedReview{}, nil
}
