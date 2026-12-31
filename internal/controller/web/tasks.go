package web

import (
	"context"
	"errors"
	"fmt"

	"github.com/samber/lo"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/memory"
)

// Query token for unstaged tasks and sort diagnostics shared by navigation endpoints.
const (
	unstagedFilterToken = "none"
	invalidProjectSort  = "invalid project_sort %q"
	invalidTaskSort     = "invalid task_sort %q"
	invalidSearchMode   = "invalid search_mode %q"
)

// GetTasks returns matching tasks, group counts and an independent project selector.
func (s *Service) GetTasks(
	ctx context.Context,
	req webapi.GetTasksRequestObject,
) (webapi.GetTasksResponseObject, error) {
	p := req.Params
	sort := lo.FromPtrOr(p.ProjectSort, webapi.WebProjectSortLatestChat)
	if !sort.Valid() {
		return webapi.GetTasks400JSONResponse{Error: fmt.Sprintf(invalidProjectSort, sort)}, nil
	}
	taskSort := lo.FromPtrOr(p.TaskSort, webapi.WebTaskSortCreated)
	if !taskSort.Valid() {
		return webapi.GetTasks400JSONResponse{Error: fmt.Sprintf(invalidTaskSort, taskSort)}, nil
	}
	searchMode := lo.FromPtrOr(p.SearchMode, webapi.WebTaskSearchModeAll)
	if !searchMode.Valid() {
		return webapi.GetTasks400JSONResponse{Error: fmt.Sprintf(invalidSearchMode, searchMode)}, nil
	}
	groupFilter, groupErr := decodeGroupFilter(lo.FromPtr(p.Group))
	if groupErr != nil {
		//nolint:nilerr // Validation errors are returned in the generated HTTP response.
		return webapi.GetTasks400JSONResponse{Error: groupErr.Error()}, nil
	}
	limit, offset := lo.FromPtrOr(p.Limit, defaultSessionsLimit), lo.FromPtr(p.Offset)
	if limit < minSessionsLimit || limit > maxSessionsLimit || offset < 0 {
		return webapi.GetTasks400JSONResponse{Error: "expected limit between 1 and 200 and non-negative offset"}, nil
	}
	page, err := s.monitor.ListTasks(ctx, TasksQuery{
		Archived:    lo.FromPtr(p.Archived),
		ProjectSort: ProjectSort(sort),
		TaskSort:    TaskSort(taskSort),
		ParkedLast:  lo.FromPtr(p.ParkedLast),
		StageFilter: decodeStageFilter(lo.FromPtr(p.Stage)),
		Project:     mo.EmptyableToOption(lo.FromPtr(p.Project)),
		GroupFilter: groupFilter,
		Search:      mo.EmptyableToOption(lo.FromPtr(p.Q)),
		SearchMode:  TaskSearchMode(searchMode),
		Limit:       limit,
		Offset:      offset,
	})
	if err != nil {
		//nolint:nilerr // Errors are returned in the generated HTTP response.
		return webapi.GetTasks500JSONResponse{Error: err.Error()}, nil
	}
	memoryEnabled := s.memoryEnabled()
	return webapi.GetTasks200JSONResponse{
		FleetCut:                page.FleetCut,
		ArchivedCount:           page.ArchivedCount,
		ArchiveMatches:          page.ArchiveMatches.ToPointer(),
		ArchiveScopeFingerprint: page.ArchiveScopeFingerprint.ToPointer(),
		HomePath:                page.HomePath.ToPointer(),
		HostUser:                page.HostUser.ToPointer(),
		Activity:                mapFleetActivity(&page.Activity),
		Tasks: lo.Map(page.Tasks, func(task Task, _ int) webapi.WebTaskCard {
			return webapi.WebTaskCard{
				GroupKey: task.Project.Key,
				Task:     mapTask(&task, memoryEnabled),
			}
		}),
		Groups: lo.Map(page.Groups, func(group TaskGroup, _ int) webapi.WebTaskGroup {
			return webapi.WebTaskGroup{
				Key:              group.Key,
				Count:            group.Count,
				WaitingCount:     group.WaitingCount,
				OnHoldCount:      group.OnHoldCount,
				RemainingTaskIds: lo.EmptyableToPtr(group.RemainingTaskIDs),
			}
		}),
		Projects: lo.Map(
			page.Projects,
			func(project TaskProject, _ int) webapi.WebTaskProject { return mapTaskProject(project) },
		),
		Total:    page.Total,
		Matching: page.Matching,
		HasMore:  page.HasMore,
	}, nil
}

// decodeStageFilter distinguishes the exact wire token from case-sensitive catalog IDs.
func decodeStageFilter(values []string) StageFilter {
	var filter StageFilter
	for _, value := range values {
		if value == unstagedFilterToken {
			filter.IncludeUnstaged = true
		} else {
			filter.StageIDs = append(filter.StageIDs, value)
		}
	}
	return filter
}

// GetTaskOutcomes deliberately takes no list filters or pagination.
func (s *Service) GetTaskOutcomes(
	ctx context.Context,
	_ webapi.GetTaskOutcomesRequestObject,
) (webapi.GetTaskOutcomesResponseObject, error) {
	marks, err := s.monitor.ListTaskOutcomes(ctx)
	if err != nil {
		//nolint:nilerr // Errors are returned in the generated HTTP response.
		return webapi.GetTaskOutcomes500JSONResponse{Error: err.Error()}, nil
	}
	return webapi.GetTaskOutcomes200JSONResponse{
		OutcomesCut: marks.OutcomesCut,
		Outcomes: lo.Map(marks.Outcomes, func(mark TaskOutcome, _ int) webapi.WebTaskOutcome {
			return webapi.WebTaskOutcome{
				Id:              mark.ID,
				ProjectKey:      mark.ProjectKey,
				GroupIds:        lo.EmptyableToPtr(mark.GroupIDs),
				Cursor:          mark.Cursor,
				AttentionCursor: mark.AttentionCursor,
				FailureCursor:   mark.FailureCursor.ToPointer(),
				AlertCursor:     mark.AlertCursor.ToPointer(),
			}
		}),
	}, nil
}

// GetTask loads a direct link independently of the visible navigation page.
func (s *Service) GetTask(ctx context.Context, req webapi.GetTaskRequestObject) (webapi.GetTaskResponseObject, error) {
	page, invalid := parseTimelinePage(
		req.Params.Before,
		req.Params.After,
		req.Params.Seek,
		req.Params.AroundCursor,
		req.Params.Limit,
	)
	if invalid != "" {
		return webapi.GetTask400JSONResponse{Error: invalid}, nil
	}
	view, err := s.monitor.GetTask(ctx, TaskQuery{
		ID:   req.Id,
		Page: page,
	})
	if err != nil {
		if errors.Is(err, ErrUnknownTask) || errors.Is(err, ErrAnchorNotFound) {
			return webapi.GetTask404JSONResponse{Error: err.Error()}, nil
		}
		return webapi.GetTask500JSONResponse{Error: err.Error()}, nil
	}
	memoryEnabled := s.memoryEnabled()
	return webapi.GetTask200JSONResponse{
		MetadataDigest:       view.MetadataDigest,
		ResolvedAnchorCursor: view.ResolvedAnchorCursor.ToPointer(),
		Task:                 mapTask(&view.Task, memoryEnabled),
		Chat:                 mapTaskChat(&view),
		ReturnedAttemptId:    view.ReturnedAttemptID.ToPointer(),
		Cursor:               view.Cursor,
		CountBefore:          view.Position.Before,
		CountWithin:          view.Position.Within,
		CountAfter:           view.Position.After,
		HistoryIndices:       view.Position.Indices,
		HasBefore:            view.HasBefore,
		HasAfter:             view.HasAfter,
		Sessions: lo.Map(
			view.Sessions,
			func(session SessionSummary, _ int) webapi.WebSessionSummary {
				return mapWebSessionSummary(&session, memoryEnabled)
			},
		),
		Workflows: lo.Map(
			view.Workflows,
			func(run TaskWorkflow, _ int) webapi.WebTaskWorkflow { return mapTaskWorkflow(&run) },
		),
		Timeline: lo.Map(
			view.Timeline,
			func(item TaskActivity, _ int) webapi.WebTaskActivity { return mapTaskActivity(&item) },
		),
	}, nil
}

// mapFleetActivity converts a FleetActivity projection into its Web API model.
func mapFleetActivity(activity *FleetActivity) webapi.WebFleetActivity {
	return webapi.WebFleetActivity{
		RunningChats:    activity.RunningChats,
		ActiveSubagents: activity.ActiveSubagents,
		Items: lo.Map(activity.Items, func(item ActiveAgent, _ int) webapi.WebActiveAgent {
			return mapActiveAgent(&item)
		}),
	}
}

// mapActiveAgent converts one active task entry into its Web API model.
func mapActiveAgent(item *ActiveAgent) webapi.WebActiveAgent {
	var worktree *webapi.WebActiveAgentWorktree
	if tree, ok := item.Worktree.Get(); ok {
		worktree = &webapi.WebActiveAgentWorktree{
			Branch:  tree.Branch.ToPointer(),
			Removed: tree.Removed,
		}
	}
	var activeWorkflow *webapi.WebActiveAgentWorkflow
	if wf, ok := item.Workflow.Get(); ok {
		activeWorkflow = &webapi.WebActiveAgentWorkflow{
			WorkflowId: wf.WorkflowID,
			StageId:    wf.StageID,
		}
	}
	return webapi.WebActiveAgent{
		Id:              item.ID,
		Kind:            webapi.WebTaskKind(item.Kind),
		Title:           item.Title,
		Configuration:   item.Configuration.ToPointer(),
		ProjectKey:      item.ProjectKey,
		ProjectName:     item.ProjectName,
		Worktree:        worktree,
		Workflow:        activeWorkflow,
		RunningChat:     item.RunningChat,
		ActiveSubagents: item.ActiveSubagents,
	}
}

// mapTaskProject converts a domain TaskProject into its Web API model.
func mapTaskProject(project TaskProject) webapi.WebTaskProject {
	return webapi.WebTaskProject{
		Key:            project.Key,
		Name:           project.Name,
		Path:           project.Path.ToPointer(),
		IsGit:          project.IsGit,
		Registered:     project.Registered,
		MemoryExcluded: project.MemoryExcluded,
	}
}

// mapTask converts a domain Task header into its Web API model.
func mapTask(task *Task, memoryEnabled bool) webapi.WebTask {
	var memoryRef *string
	if memoryEnabled && task.Kind == TaskManaged && !task.Project.MemoryExcluded {
		memoryRef = new(memory.EncodeRef(task.ID, false))
	}
	var run *webapi.WebTaskWorkflow
	if w, ok := task.Workflow.Get(); ok {
		run = new(mapTaskWorkflow(&w))
	}
	var background *webapi.WebTaskBackground
	if p, ok := task.Background.Get(); ok {
		background = &webapi.WebTaskBackground{
			Commands:  p.Commands,
			Subagents: p.Subagents,
		}
	}
	return webapi.WebTask{
		MemoryRef:        memoryRef,
		Archived:         task.ArchivedAt.IsSome(),
		ArchivedAt:       task.ArchivedAt.ToPointer(),
		Waiting:          task.Waiting,
		Background:       background,
		Id:               task.ID,
		WorkStage:        mapTaskWorkStage(task.WorkStage),
		Kind:             webapi.WebTaskKind(task.Kind),
		Title:            task.Title,
		Status:           webapi.WebTaskStatus(task.Status),
		Outcome:          mapOutcome(task.Outcome),
		Configuration:    task.Configuration.ToPointer(),
		Initiator:        task.Initiator.ToPointer(),
		Origin:           webapi.WebTaskOrigin(task.Origin),
		Cwd:              task.CWD.ToPointer(),
		PhysicalCwd:      task.PhysicalCWD.ToPointer(),
		Project:          mapTaskProject(task.Project),
		ActiveCount:      task.ActiveCount,
		CreatedAt:        task.CreatedAt,
		LatestActivityAt: task.LatestActivityAt,
		Workflow:         run,
		Worktree:         mapTaskWorktree(task.Worktree),
	}
}

// mapTaskWorkflow converts a domain TaskWorkflow summary into its Web API model.
func mapTaskWorkflow(run *TaskWorkflow) webapi.WebTaskWorkflow {
	return webapi.WebTaskWorkflow{
		RunId:        run.RunID,
		WorkflowId:   run.WorkflowID,
		StageId:      run.StageID,
		StageSummary: run.StageSummary.ToPointer(),
		Status:       webapi.WebTaskWorkflowStatus(run.Status),
		Revision:     run.Revision,
		SessionId:    run.SessionID.ToPointer(),
		Description:  run.Description.ToPointer(),
		Cwd:          run.CWD,
		PhysicalCwd:  run.PhysicalCWD,
		Reason:       run.Reason.ToPointer(),
	}
}

// mapTaskActivity converts a domain TaskActivity record into its Web API model.
func mapTaskActivity(item *TaskActivity) webapi.WebTaskActivity {
	var event *webapi.WorkflowEvent
	if value, ok := item.Workflow.Get(); ok {
		event = new(mapWorkflowEvent(&value))
	}
	var subagent *webapi.TranscriptSubagentCall
	if value, ok := item.Subagent.Get(); ok {
		subagent = new(mapSubagentCall(&value))
	}
	var entry *webapi.WebChatItem
	if c, ok := item.Chat.Get(); ok && item.Outgoing.IsNone() {
		toolRow := item.Kind == execution.EventKind(execution.ToolCall) ||
			item.Kind == execution.EventKind(execution.ToolResult)
		toolFailed := mo.TupleToOption(c.ToolFailed, toolRow || c.ToolFailed)
		entry = &webapi.WebChatItem{
			FileLinks:           mapFileLinks(item.FileLinks),
			ToolArgLinks:        lo.EmptyableToPtr(mapToolArgLinks(item.ToolArgLinks)),
			ToolPreview:         optionalStringPtr(item.ToolPreview),
			ToolPayloadDeferred: mo.EmptyableToOption(item.ToolPayloadDeferred).ToPointer(),
			ToolAnchorCursor:    item.ToolAnchorCursor.ToPointer(),
			ToolId:              optionalStringPtr(c.ToolID),
			ToolSubject:         optionalStringPtr(c.ToolSubject),
			ToolArgs:            c.ToolArgs,
			ToolFailed:          toolFailed.ToPointer(),
			ToolBackground:      mo.EmptyableToOption(c.ToolBackground).ToPointer(),
			NestedTools:         mapNestedTools(c.NestedTools, false),
			Images:              optionalImages(c.Images),
			AttemptId:           c.AttemptID,
			MessageId:           mo.EmptyableToOption(c.MessageID).ToPointer(),
			ItemId:              c.ID,
			InterruptedAnswerId: c.InterruptedAnswerID.ToPointer(),
			Text:                mo.EmptyableToOption(c.Text).ToPointer(),
			CallId:              mo.EmptyableToOption(c.CallID).ToPointer(),
			Tool:                mo.EmptyableToOption(c.Tool).ToPointer(),
			ToolServer:          optionalStringPtr(c.ToolServer),
			Delta:               mo.EmptyableToOption(c.Delta).ToPointer(),
			TargetId:            mo.EmptyableToOption(c.TargetID).ToPointer(),
			Delivery:            mo.EmptyableToOption(string(c.Delivery)).ToPointer(),
			Error:               mo.EmptyableToOption(c.Diagnostic).ToPointer(),
		}
	}
	return webapi.WebTaskActivity{
		Outgoing:          mapOutgoing(item),
		OutgoingChange:    mapOutgoingChange(item.OutgoingChange),
		AttentionEligible: mo.EmptyableToOption(item.AttentionEligible).ToPointer(),
		Action:            mapAction(item.Action),
		ChildSettlement:   mapChildSettlement(item.ChildSettlement),
		Seq:               item.Seq.ToPointer(),
		Chat:              entry,
		Cursor:            item.Cursor,
		EndCursor:         item.EndCursor.ToPointer(),
		Kind:              string(item.Kind),
		CreatedAt:         item.CreatedAt,
		CompletedAt:       item.CompletedAt.ToPointer(),
		SessionId:         item.SessionID.ToPointer(),
		PromptNumber:      item.PromptNumber.ToPointer(),
		Outcome:           mapOutcome(item.Outcome),
		StoppedBy:         item.StoppedBy.ToPointer(),
		Workflow:          event,
		WorkflowCall:      mapWorkflowCall(item.WorkflowCall),
		Subagent:          subagent,
		Hidden:            mo.TupleToOption(item.Hidden, item.Hidden || item.Update).ToPointer(),
	}
}
