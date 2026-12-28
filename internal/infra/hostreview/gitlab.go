package hostreview

import (
	"encoding/json/v2"
	"fmt"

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
	gitlabOutput          = "--output"
	gitlabJSON            = "json"
	gitlabPerPage         = "--per-page"
	gitlabDescriptionFile = "--description-file"
	gitlabNoEditor        = "--no-editor"
	gitlabYes             = "--yes"
)

// gitlabListArgs requests open merge requests for the selected branch pair.
func gitlabListArgs(req gitopsuc.ReviewInspectRequest) []string {
	return []string{
		gitlabMR, listCommand, repoFlag, req.RemoteURL, gitlabSource, req.SourceBranch, gitlabTarget, req.TargetBranch,
		gitlabOutput, gitlabJSON, gitlabPerPage, resultLimit,
	}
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

// gitlabMergeRequest is the subset of glab JSON used for identification and fork filtering.
type gitlabMergeRequest struct {
	IID            int    `json:"iid"`               // Project-local MR number rather than the global ID.
	Title          string `json:"title"`             // Title returned by GitLab.
	URL            string `json:"web_url"`           // Browser URL.
	Draft          bool   `json:"draft"`             // Whether the MR is a draft.
	WorkInProgress bool   `json:"work_in_progress"`  // Legacy draft field returned by GitLab.
	Source         string `json:"source_branch"`     // Source branch.
	Target         string `json:"target_branch"`     // Target branch.
	SourceProject  int    `json:"source_project_id"` // Source project ID.
	TargetProject  int    `json:"target_project_id"` // Target project ID.
}

// gitlabReview extracts the first open matching same-project merge request.
func gitlabReview(data, source, target string) (gitops.HostedReview, error) {
	var reviews []gitlabMergeRequest
	if err := json.Unmarshal([]byte(data), &reviews); err != nil {
		return gitops.HostedReview{}, fmt.Errorf("decode GitLab merge requests: %w", err)
	}
	for _, mr := range reviews {
		if mr.IID > 0 && mr.URL != "" && mr.Source == source && mr.Target == target &&
			mr.SourceProject > 0 && mr.SourceProject == mr.TargetProject {
			return gitops.HostedReview{
				Number: mr.IID,
				Title:  mr.Title,
				URL:    mr.URL,
				Draft:  mr.Draft || mr.WorkInProgress,
			}, nil
		}
	}
	return gitops.HostedReview{}, nil
}
