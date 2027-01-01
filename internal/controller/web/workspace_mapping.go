package web

import (
	"math"

	"github.com/samber/lo"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// apiCount converts a cardinality to the bounded wire representation.
func apiCount(count int) int32 {
	return int32(min(max(count, 0), math.MaxInt32))
}

// apiOptionalCount preserves the distinction between absent and zero counts.
func apiOptionalCount(count mo.Option[int]) *int32 {
	n, ok := count.Get()
	if !ok {
		return nil
	}
	return new(apiCount(n))
}

// mapProject projects the compact list entry without the setup script body.
func mapProject(p ProjectSummary) webapi.WebProject {
	return webapi.WebProject{
		Key:                 p.Project.Key,
		Name:                p.Project.Label(),
		RootPath:            p.Project.RootPath,
		IsGit:               p.Project.IsGit(),
		Explicit:            p.Project.Explicit,
		HasSetupScript:      p.Project.SetupScript.IsSome(),
		MemoryExcluded:      p.Project.MemoryExcluded,
		ReadyWorktreesCount: apiCount(p.ReadyWorktrees),
		ActiveChatsCount:    apiCount(p.ActiveChats),
		ArchivedChatsCount:  apiCount(p.ArchivedChats),
	}
}

// mapProjectDetail includes the editable setup script and group IDs alongside project metadata.
func mapProjectDetail(p ProjectSummary) webapi.WebProjectDetail {
	v := mapProject(p)
	groupIDs := p.GroupIDs
	if groupIDs == nil {
		groupIDs = []string{}
	}
	return webapi.WebProjectDetail{
		Key:                 v.Key,
		Name:                v.Name,
		RootPath:            v.RootPath,
		IsGit:               v.IsGit,
		Explicit:            v.Explicit,
		HasSetupScript:      v.HasSetupScript,
		MemoryExcluded:      v.MemoryExcluded,
		ReadyWorktreesCount: v.ReadyWorktreesCount,
		ActiveChatsCount:    v.ActiveChatsCount,
		ArchivedChatsCount:  v.ArchivedChatsCount,
		SetupScript:         p.Project.SetupScript.ToPointer(),
		GroupIds:            groupIDs,
	}
}

// mapInspection includes registry membership without exposing script contents.
func mapInspection(p ProjectSummary) webapi.WebProjectInspection {
	v := mapProject(p)
	return webapi.WebProjectInspection{
		Key:                 v.Key,
		Name:                v.Name,
		RootPath:            v.RootPath,
		IsGit:               v.IsGit,
		Explicit:            v.Explicit,
		HasSetupScript:      v.HasSetupScript,
		MemoryExcluded:      v.MemoryExcluded,
		Registered:          p.Registered,
		ReadyWorktreesCount: v.ReadyWorktreesCount,
		ActiveChatsCount:    v.ActiveChatsCount,
		ArchivedChatsCount:  v.ArchivedChatsCount,
	}
}

// mapOccupancy describes the checkout occupying a short local branch name.
func mapOccupancy(o workspace.BranchOccupancy) webapi.WebBranchOccupancy {
	return webapi.WebBranchOccupancy{
		Kind:       webapi.WebBranchOccupancyKind(o.Kind),
		Path:       o.Path,
		WorktreeId: o.WorktreeID.ToPointer(),
		Prunable:   o.Prunable,
	}
}

// mapProjectRefs exposes grouped short names with the qualified refs used for provisioning.
func mapProjectRefs(refs ProjectRefs) webapi.WebProjectGitRefs {
	local := make([]webapi.WebGitRef, 0, len(refs.Local))
	names := make(map[string]struct{}, len(refs.Local))
	for i := range refs.Local {
		r := &refs.Local[i]
		names[r.LocalBranch] = struct{}{}
		local = append(local, mapGitRef(r, true))
	}
	remote := make([]webapi.WebGitRef, 0, len(refs.Remote))
	for i := range refs.Remote {
		r := &refs.Remote[i]
		_, hasLocal := names[r.LocalBranch]
		remote = append(remote, mapGitRef(r, hasLocal))
	}
	return webapi.WebProjectGitRefs{
		LocalBranches:      local,
		RemoteBranches:     remote,
		DefaultRef:         refs.Default.ToPointer(),
		DefaultBranch:      refs.DefaultBranch.ToPointer(),
		HasRemote:          refs.HasRemote,
		MainCheckoutBranch: refs.MainBranch.ToPointer(),
		Occupancy: lo.MapValues(
			refs.Occupancy,
			func(v workspace.BranchOccupancy, _ string) webapi.WebBranchOccupancy { return mapOccupancy(v) },
		),
	}
}

// mapGitRef separates a display name from the full ref consumed by worktree creation.
func mapGitRef(r *workspace.GitRef, hasLocal bool) webapi.WebGitRef {
	return webapi.WebGitRef{
		Ref:         r.Ref,
		Name:        r.Name,
		Oid:         r.OID,
		Remote:      r.Remote.ToPointer(),
		Upstream:    r.Upstream.ToPointer(),
		BehindCount: apiOptionalCount(r.Behind),
		HasLocal:    hasLocal,
	}
}

// mapGitFetchFailure retains the full Git diagnostic and cached picker response.
func mapGitFetchFailure(f *GitFetchError) webapi.WebGitFetchError {
	return webapi.WebGitFetchError{
		Code:       webapi.GitFetchFailed,
		Error:      f.Error(),
		CachedRefs: mapProjectRefs(f.Cached),
	}
}

// mapProjectWorktrees keeps main and linked checkout views distinct.
func mapProjectWorktrees(value ProjectWorktrees) webapi.WebProjectWorktrees {
	var rows *[]webapi.WebUnregisteredWorktree
	if value.Unregistered != nil {
		out := make([]webapi.WebUnregisteredWorktree, len(value.Unregistered))
		for i := range value.Unregistered {
			v := &value.Unregistered[i]
			out[i] = webapi.WebUnregisteredWorktree{
				ProjectKey:      v.ProjectKey,
				Path:            v.Path,
				Branch:          v.Branch.ToPointer(),
				Detached:        v.Detached,
				Importable:      v.Importable,
				ActiveChatCount: apiCount(v.ActiveChatCount),
				RunningCount:    apiCount(v.RunningCount),
				Status:          nil,
			}
			if status, ok := v.GitStatus.Get(); ok {
				out[i].Status = new(mapWorktreeStatus(status))
			}
		}
		rows = &out
	}
	return webapi.WebProjectWorktrees{
		UnregisteredWorktrees: rows,
		UnregisteredError:     value.UnregisteredError.ToPointer(),
		MainCheckout:          mapWorktree(value.Main),
		Worktrees: lo.Map(
			value.Worktrees,
			func(v WorktreeView, _ int) webapi.WebWorktree { return mapWorktree(v) },
		),
	}
}

// mapWorktreeChoice emits only fields needed by the checkout filter.
func mapWorktreeChoice(w WorktreeView) webapi.WebWorktreeChoice {
	return webapi.WebWorktreeChoice{
		Id:         w.ID,
		ProjectKey: w.ProjectKey,
		Path:       w.Path,
		Branch:     w.Checkout.Branch.ToPointer(),
		Ownership:  webapi.WebWorktreeOwnership(w.Ownership),
	}
}

// mapWorktree combines registry fields with the live checkout observations.
func mapWorktree(w WorktreeView) webapi.WebWorktree {
	result := mapRegisteredWorktree(w.Worktree)
	result.Branch = w.Checkout.Branch.ToPointer()
	if w.Checkout.MissingOnDisk {
		result.Branch = w.LastKnownBranch.ToPointer()
	}
	result.MissingOnDisk = w.Checkout.MissingOnDisk
	result.ActiveChatCount = apiCount(w.ActiveChatCount)
	result.ChatCount, result.RunningCount = apiCount(w.ChatCount), apiCount(w.RunningCount)
	if status, ok := w.GitStatus.Get(); ok {
		result.Status = new(mapWorktreeStatus(status))
	}
	return result
}

// mapRegisteredWorktree maps mutations whose return value is the committed registry record.
func mapRegisteredWorktree(w workspace.Worktree) webapi.WebWorktree {
	return webapi.WebWorktree{
		Id:                optionalStringPtr(w.ID),
		ProjectKey:        w.ProjectKey,
		Branch:            w.LastKnownBranch.ToPointer(),
		Path:              w.Path,
		Ownership:         mo.EmptyableToOption(webapi.WebWorktreeOwnership(w.Ownership)).ToPointer(),
		BaseRef:           w.BaseRef.ToPointer(),
		CleanupDiagnostic: w.CleanupDiagnostic.ToPointer(),
		MissingOnDisk:     false,
		Status:            nil,
		ChatCount:         0,
		ActiveChatCount:   0,
		RunningCount:      0,
	}
}

// mapWorktreeStatus exposes cleanliness, branch consent and display diagnostics.
func mapWorktreeStatus(s workspace.WorktreeGitStatus) webapi.WebWorktreeGitStatus {
	return webapi.WebWorktreeGitStatus{
		ModifiedCount:               apiCount(s.ModifiedCount),
		UntrackedCount:              apiCount(s.UntrackedCount),
		DirtySubmodules:             s.DirtySubmodules,
		IgnoredPresent:              s.IgnoredPresent,
		UnpushedCount:               apiOptionalCount(s.UnpushedCount),
		DetachedUnreferencedCommits: s.DetachedUnreferencedCommits,
		Locked:                      s.Locked,
		HeadOid:                     s.HeadOID.ToPointer(),
		Merged:                      s.Merged,
		CanDeleteBranch:             s.CanDeleteBranch,
	}
}

// mapProvision projects terminal status separately from progress and leaves full output on the raw route.
func mapProvision(op ProvisionOperation) webapi.WebWorktreeProvisionOperation {
	status := webapi.WebWorktreeProvisionOperationStatusRunning
	switch op.Phase {
	case workspace.ProvisionPhaseFetching, workspace.ProvisionPhaseCreating, workspace.ProvisionPhaseSetup:
	case workspace.ProvisionPhaseReady:
		status = webapi.WebWorktreeProvisionOperationStatusSucceeded
	case workspace.ProvisionPhaseFailed:
		status = webapi.WebWorktreeProvisionOperationStatusFailed
	case workspace.ProvisionPhaseCanceled:
		status = webapi.WebWorktreeProvisionOperationStatusCanceled
	}
	var w *webapi.WebWorktree
	if worktree, ok := op.Worktree.Get(); ok {
		w = new(mapRegisteredWorktree(worktree))
	}
	var project *webapi.WebProject
	if summary, ok := op.Project.Get(); ok {
		project = new(mapProject(summary))
	}
	var message, code *string
	if op.Err != nil {
		message = new(op.Err.Error())
		classified, _ := workspaceCode(op.Err)
		code = new(classified)
	}
	return webapi.WebWorktreeProvisionOperation{
		OperationId:   op.ID,
		Phase:         webapi.WebWorktreeProvisionOperationPhase(op.Phase),
		Status:        status,
		Worktree:      w,
		Project:       project,
		Error:         message,
		ErrorCode:     code,
		OutputBytes:   op.OutputBytes,
		HasOutput:     op.OutputBytes > 0,
		OutputPreview: optionalStringPtr(op.OutputPreview),
	}
}

// provisionRequest forwards an explicit false setup preference as well as an omitted preference.
func provisionRequest(p *webapi.CreateWorktreeJSONRequestBody) ProvisionRequest {
	return ProvisionRequest{
		OperationID:       p.OperationId,
		ProjectKey:        lo.FromPtr(p.ProjectKey),
		ProjectPath:       lo.FromPtr(p.ProjectPath),
		BaseRef:           p.BaseRef,
		BranchName:        lo.FromPtr(p.BranchName),
		CheckoutDirectly:  lo.FromPtr(p.CheckoutDirectly),
		RunSetupScript:    mo.PointerToOption(p.RunSetupScript),
		FetchBeforeCreate: lo.FromPtr(p.FetchBeforeCreate),
	}
}

// removeRequest forwards the exact checkout identity and branch-deletion consent.
func removeRequest(req webapi.RemoveManagedWorktreeRequestObject) RemoveRequest {
	return RemoveRequest{
		ProjectKey:              req.ProjectKey,
		WorktreeID:              req.WorktreeId,
		ForceDiscardUncommitted: lo.FromPtr(req.Params.ForceDiscardUncommitted),
		DeleteBranchName:        lo.FromPtr(req.Params.DeleteBranchName),
		ExpectedBranchOID:       lo.FromPtr(req.Params.ExpectedBranchOid),
	}
}

// mapRemoval preserves a post-commit branch failure without obscuring committed worktree removal.
func mapRemoval(result RemoveResult) webapi.WebWorktreeRemoveResult {
	var branchError *string
	if result.BranchDeleteError != nil {
		branchError = new(result.BranchDeleteError.Error())
	}
	return webapi.WebWorktreeRemoveResult{
		WorktreeId:        result.WorktreeID,
		Removed:           result.Removed,
		BranchDeleted:     result.BranchDeleted,
		BranchDeleteError: branchError,
		AffectedTaskIds:   lo.CoalesceSliceOrEmpty(result.AffectedTaskIDs),
	}
}
