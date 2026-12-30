package hostreview

import (
	"encoding/json/v2"
	"fmt"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/gitops"
	gitopsuc "github.com/n-r-w/subfleet/internal/usecase/gitops"
)

// GitLab CLI identity, argv, and merge request link format.
const (
	gitlabCLI     = "glab"
	gitlabMissing = "glab is not installed on the Subfleet host. " +
		"You can still generate and copy both fields, then create the MR on GitLab."
	gitlabReviewMarker    = "/-/merge_requests/"
	gitlabMR              = "mr"
	gitlabHead            = "--head"
	gitlabSource          = "--source-branch"
	gitlabTarget          = "--target-branch"
	gitlabAll             = "--all"
	gitlabOrder           = "--order"
	gitlabUpdatedAt       = "updated_at"
	gitlabSort            = "--sort"
	gitlabDesc            = "desc"
	gitlabOutput          = "--output"
	gitlabJSON            = "json"
	gitlabPerPage         = "--per-page"
	gitlabDescriptionFile = "--description-file"
	gitlabNoEditor        = "--no-editor"
	gitlabYes             = "--yes"
	gitlabStateOpened     = "opened"
	gitlabStateLocked     = "locked"
	gitlabStateMerged     = "merged"
)

// gitlabListArgs requests merge requests for the selected branch pair, either open-only or all states.
func gitlabListArgs(req gitopsuc.ReviewInspectRequest, openOnly bool) []string {
	args := []string{
		gitlabMR, listCommand, repoFlag, req.RemoteURL, gitlabSource, req.SourceBranch, gitlabTarget, req.TargetBranch,
	}
	if openOnly {
		return append(args, gitlabOutput, gitlabJSON, gitlabPerPage, openResultLimitStr)
	}
	return append(
		args,
		gitlabAll, gitlabOrder, gitlabUpdatedAt, gitlabSort, gitlabDesc,
		gitlabOutput, gitlabJSON, gitlabPerPage, allResultLimitStr,
	)
}

// gitlabCreateArgs pins both projects to the selected remote and does not enable implicit pushes.
func gitlabCreateArgs(req gitopsuc.ReviewCreateRequest) []string {
	args := []string{
		gitlabMR, createCommand, repoFlag, req.RemoteURL, gitlabHead, req.RemoteURL,
		gitlabSource, req.SourceBranch, gitlabTarget, req.TargetBranch,
		titleFlag, req.Title, gitlabDescriptionFile, bodyFromStdin, gitlabNoEditor, gitlabYes,
	}
	if req.Draft {
		args = append(args, draftFlag)
	}
	return args
}

// gitlabMergeRequest is the subset of glab JSON used for identification, state selection, and fork filtering.
type gitlabMergeRequest struct {
	IID            int    `json:"iid"`               // Project-local MR number rather than the global ID.
	Title          string `json:"title"`             // Title returned by GitLab.
	URL            string `json:"web_url"`           // Browser URL.
	Draft          bool   `json:"draft"`             // Whether the MR is a draft.
	WorkInProgress bool   `json:"work_in_progress"`  // Legacy draft field returned by GitLab.
	State          string `json:"state"`             // Lifecycle state returned by GitLab.
	SHA            string `json:"sha"`               // Head commit SHA reported by GitLab.
	MergedAt       string `json:"merged_at"`         // Merge timestamp, non-empty when merged.
	UpdatedAt      string `json:"updated_at"`        // Last update timestamp.
	Source         string `json:"source_branch"`     // Source branch.
	Target         string `json:"target_branch"`     // Target branch.
	SourceProject  int    `json:"source_project_id"` // Source project ID.
	TargetProject  int    `json:"target_project_id"` // Target project ID.
}

// parseGitLabReviews extracts the best matching same-project merge request and raw page length.
func parseGitLabReviews(
	data, source, target string,
	sourceTipOID mo.Option[string],
) (gitops.HostedReview, int, error) {
	var reviews []gitlabMergeRequest
	if err := json.Unmarshal([]byte(data), &reviews); err != nil {
		return gitops.HostedReview{}, 0, fmt.Errorf("decode GitLab merge requests: %w", err)
	}
	candidates := make([]reviewCandidate, 0, len(reviews))
	for i := range reviews {
		mr := &reviews[i]
		if mr.IID <= 0 || mr.URL == "" || mr.Source != source || mr.Target != target ||
			mr.SourceProject <= 0 || mr.SourceProject != mr.TargetProject {
			continue
		}
		state, ok := normalizeGitLabState(mr.State, mr.MergedAt)
		if !ok {
			continue
		}
		candidates = append(candidates, reviewCandidate{
			review: gitops.HostedReview{
				Number:  mr.IID,
				Title:   mr.Title,
				URL:     mr.URL,
				Draft:   mr.Draft || mr.WorkInProgress,
				State:   state,
				HeadOID: mo.EmptyableToOption(strings.TrimSpace(mr.SHA)),
			},
			updatedAt: parseReviewTime(mr.MergedAt, mr.UpdatedAt),
		})
	}
	return selectHostedReview(candidates, sourceTipOID), len(reviews), nil
}

// normalizeGitLabState maps GitLab merge request states, skipping unmerged closed requests.
func normalizeGitLabState(rawState, mergedAt string) (gitops.HostedReviewState, bool) {
	if strings.TrimSpace(mergedAt) != "" || strings.EqualFold(strings.TrimSpace(rawState), gitlabStateMerged) {
		return gitops.ReviewStateMerged, true
	}
	switch strings.ToLower(strings.TrimSpace(rawState)) {
	case "", gitlabStateOpened, gitlabStateLocked:
		return gitops.ReviewStateOpen, true
	default:
		return "", false
	}
}
