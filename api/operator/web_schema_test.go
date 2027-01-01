//go:build !integration

package operator

import (
	"encoding/json/v2"
	"maps"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

// webSchema captures OpenAPI schema fields inspected by the Web Monitor contract test.
type webSchema struct {
	Type                 string               `yaml:"type"`
	Default              *bool                `yaml:"default"`
	Minimum              *int                 `yaml:"minimum"`
	Maximum              *int                 `yaml:"maximum"`
	Format               string               `yaml:"format"`
	Ref                  string               `yaml:"$ref"`
	AllOf                []webSchema          `yaml:"allOf"`
	Required             []string             `yaml:"required"`
	Enum                 []string             `yaml:"enum"`
	EnumNames            []string             `yaml:"x-enum-varnames"`
	Properties           map[string]webSchema `yaml:"properties"`
	Items                *webSchema           `yaml:"items"`
	AdditionalProperties *webSchema           `yaml:"additionalProperties"`
	XSkipOptionalPointer *bool                `yaml:"x-go-type-skip-optional-pointer"`
	XOmitEmpty           *bool                `yaml:"x-omitempty"`
	XOmitZero            *bool                `yaml:"x-omitzero"`
}

// webOperation captures path operation metadata from the emitted OpenAPI document.
type webOperation struct {
	OperationID string   `yaml:"operationId"`
	Tags        []string `yaml:"tags"`
	Parameters  []struct {
		Name     string    `yaml:"name"`
		In       string    `yaml:"in"`
		Required bool      `yaml:"required"`
		Explode  *bool     `yaml:"explode"`
		Schema   webSchema `yaml:"schema"`
	} `yaml:"parameters"`
	RequestBody struct {
		Required bool `yaml:"required"`
		Content  map[string]struct {
			Schema webSchema `yaml:"schema"`
		} `yaml:"content"`
	} `yaml:"requestBody"`
	Responses map[string]struct {
		Headers map[string]struct {
			Required bool      `yaml:"required"`
			Schema   webSchema `yaml:"schema"`
		} `yaml:"headers"`
		Content map[string]struct {
			Schema webSchema `yaml:"schema"`
		} `yaml:"content"`
	} `yaml:"responses"`
}

// TestWorkflowCallCollectionPresence verifies the generated DTO preserves omitted and empty arrays.
func TestWorkflowCallCollectionPresence(t *testing.T) {
	t.Parallel()
	// Arrange a successful call with explicitly empty collections and one without collection facts.
	const empty = `{"op":"workflow_find","state":"succeeded","runs":[],"workflows":[]}`
	const absent = `{"op":"workflow_find","state":"pending"}`
	for _, source := range []string{empty, absent} {
		// Act by round-tripping the generated model.
		var call WorkflowCall
		require.NoError(t, json.Unmarshal([]byte(source), &call))
		encoded, err := json.Marshal(call)

		// Assert the optional pointer preserves presence even when the collection is empty.
		require.NoError(t, err)
		require.JSONEq(t, source, string(encoded))
	}
}

// TestToolArgumentMapPresence verifies the generated client models keep empty maps distinct from absent maps.
func TestToolArgumentMapPresence(t *testing.T) {
	t.Parallel()
	// Arrange wire payloads with and without a tool_args object.
	for _, suffix := range []string{"", `,"tool_args":{}`} {
		chatJSON := `{"attempt_id":1,"item_id":"tool"` + suffix + `}`
		detailJSON := `{"resolved_cursor":3,"kind":"tool_result"` + suffix + `}`
		var chat WebChatItem
		var detail WebTaskActivityDetail

		// Act by round-tripping both client models with JSON v2.
		require.NoError(t, json.Unmarshal([]byte(chatJSON), &chat))
		require.NoError(t, json.Unmarshal([]byte(detailJSON), &detail))
		chatWire, err := json.Marshal(chat)
		require.NoError(t, err)
		detailWire, err := json.Marshal(detail)
		require.NoError(t, err)

		// Assert an explicit empty object survives without manufacturing one for absent input.
		require.JSONEq(t, chatJSON, string(chatWire))
		require.JSONEq(t, detailJSON, string(detailWire))
	}
}

// assertOptInBoolean checks that optional query flags leave legacy behavior as the default.
func assertOptInBoolean(t *testing.T, op *webOperation, names ...string) {
	t.Helper()
	require.NotNil(t, op)
	params := make(map[string]bool)
	for _, param := range op.Parameters {
		if slices.Contains(names, param.Name) {
			require.Equal(t, "query", param.In)
			require.False(t, param.Required)
			require.Equal(t, "boolean", param.Schema.Type)
			require.Equal(t, new(false), param.Schema.Default)
			params[param.Name] = true
		}
	}
	for _, name := range names {
		require.True(t, params[name], "missing optional query %q", name)
	}
}

// TestWebMonitorOpenAPIContract checks Web REST paths, SSE framing, enums, and transcript/subagent schemas.
func TestWebMonitorOpenAPIContract(t *testing.T) {
	t.Parallel()
	// Arrange the emitted OpenAPI contract parsed from openapi.yaml.
	var contract struct {
		Paths map[string]struct {
			Get    *webOperation `yaml:"get"`
			Post   *webOperation `yaml:"post"`
			Patch  *webOperation `yaml:"patch"`
			Put    *webOperation `yaml:"put"`
			Delete *webOperation `yaml:"delete"`
		} `yaml:"paths"`
		Components struct {
			Schemas map[string]webSchema `yaml:"schemas"`
		} `yaml:"components"`
	}

	// Act by decoding the embedded OpenAPI specification.
	require.NoError(t, yaml.Unmarshal(historySpec, &contract))

	// Assert both diff routes return WebDiff directly and expose conditional working-tree file save routes.
	for route, saveID := range map[string]string{
		"/api/v1/web/tasks/{id}/diff":            "SaveTaskDiffFile",
		"/api/v1/web/projects/{projectKey}/diff": "SaveProjectDiffFile",
	} {
		diff := contract.Paths[route].Get
		require.NotNil(t, diff)
		success := diff.Responses["200"]
		require.Equal(t, "#/components/schemas/WebDiff", success.Content["application/json"].Schema.Ref)
		require.NotContains(t, success.Headers, "Subfleet-Patch-Version")
		save := contract.Paths[route+"/file"].Put
		require.NotNil(t, save)
		require.Equal(t, saveID, save.OperationID)
		require.Equal(
			t,
			"#/components/schemas/WebDiffFileSaveRequest",
			save.RequestBody.Content["application/json"].Schema.Ref,
		)
		require.Equal(
			t,
			"#/components/schemas/WebDiffFileSaveResponse",
			save.Responses["200"].Content["application/json"].Schema.Ref,
		)
		for _, status := range []string{"400", "403", "404", "409", "413", "422", "500", "503"} {
			require.Contains(t, save.Responses, status)
		}
	}
	diffModel := contract.Components.Schemas["WebDiff"]
	require.ElementsMatch(t, []string{"file", "sections"}, diffModel.Required)
	sectionModel := contract.Components.Schemas["WebDiffSection"]
	require.ElementsMatch(t, []string{"section", "kind", "editable"}, sectionModel.Required)
	for _, field := range []string{"old_content", "new_content"} {
		prop := sectionModel.Properties[field]
		require.Equal(t, new(false), prop.XOmitEmpty, field)
		require.Equal(t, new(true), prop.XOmitZero, field)
	}
	saveFile := contract.Paths["/api/v1/web/files/{token}"].Put
	require.NotNil(t, saveFile)
	require.Equal(t, "SaveWebFile", saveFile.OperationID)
	require.Equal(
		t,
		"#/components/schemas/WebFileSaveRequest",
		saveFile.RequestBody.Content["application/json"].Schema.Ref,
	)
	require.Equal(
		t,
		"#/components/schemas/WebFileResponse",
		saveFile.Responses["200"].Content["application/json"].Schema.Ref,
	)
	for _, status := range []string{"400", "403", "404", "409", "413", "422", "500"} {
		require.Contains(t, saveFile.Responses, status)
	}
	conflictModel := contract.Components.Schemas["WebFileConflictError"]
	require.ElementsMatch(t, []string{"code", "error", "current_hash"}, conflictModel.Required)

	// Assert the terminal REST operations and WebSocket upgrade share the Web contract.
	terminalCollection := contract.Paths["/api/v1/web/tasks/{id}/terminals"]
	terminalItem := contract.Paths["/api/v1/web/terminals/{id}"]
	terminalSocket := contract.Paths["/api/v1/web/terminals/{id}/ws"].Get
	require.NotNil(t, terminalCollection.Get)
	require.NotNil(t, terminalCollection.Post)
	require.NotNil(t, terminalItem.Delete)
	require.NotNil(t, terminalSocket)
	require.Equal(t, "ListWebTerminals", terminalCollection.Get.OperationID)
	require.Equal(t, "CreateWebTerminal", terminalCollection.Post.OperationID)
	require.Equal(t, "CloseWebTerminal", terminalItem.Delete.OperationID)
	require.Equal(t, "GetWebTerminalSocket", terminalSocket.OperationID)
	require.Equal(t, []string{"web"}, terminalCollection.Get.Tags)
	require.Equal(t, []string{"web"}, terminalCollection.Post.Tags)
	require.Equal(t, []string{"web"}, terminalItem.Delete.Tags)
	require.ElementsMatch(t, []string{"web", "streaming"}, terminalSocket.Tags)
	require.Contains(t, terminalSocket.Responses, "101")
	const (
		terminalSocketJSON = "application/json"
		terminalSocketText = "text/plain"
	)
	require.ElementsMatch(t, []string{terminalSocketJSON, terminalSocketText},
		slices.Collect(maps.Keys(terminalSocket.Responses["400"].Content)))
	require.Equal(t, "#/components/schemas/ErrorDetail",
		terminalSocket.Responses["400"].Content[terminalSocketJSON].Schema.Ref)
	for _, status := range []string{"400", "403", "426"} {
		content := terminalSocket.Responses[status].Content
		require.Equal(t, "string", content[terminalSocketText].Schema.Type, "status %s", status)
		if status != "400" {
			require.Len(t, content, 1, "status %s", status)
		}
	}
	require.Contains(t, terminalItem.Delete.Responses, "204")
	require.Equal(
		t,
		"#/components/schemas/WebTerminalCreateRequest",
		terminalCollection.Post.RequestBody.Content["application/json"].Schema.Ref,
	)
	require.Equal(
		t,
		"#/components/schemas/WebTerminalSession",
		terminalCollection.Post.Responses["201"].Content["application/json"].Schema.Ref,
	)
	require.Equal(
		t,
		"#/components/schemas/WebTerminalListResponse",
		terminalCollection.Get.Responses["200"].Content["application/json"].Schema.Ref,
	)
	require.Len(t, terminalSocket.Parameters, 3)
	for _, param := range terminalSocket.Parameters {
		if param.In == "query" {
			require.Contains(t, []string{"cols", "rows"}, param.Name)
			require.False(t, param.Required)
			require.Equal(t, "int32", param.Schema.Format)
		}
	}
	listModel := contract.Components.Schemas["WebTerminalListResponse"]
	require.Equal(t, []string{"sessions"}, listModel.Required)
	require.Equal(t, "#/components/schemas/WebTerminalError", listModel.Properties["launch_error"].Ref)
	require.ElementsMatch(t, []string{"running", "exited"}, contract.Components.Schemas["WebTerminalStatus"].Enum)
	sessionModel := contract.Components.Schemas["WebTerminalSession"]
	require.ElementsMatch(t, []string{"id", "cwd", "title", "shell", "status", "created_at"}, sessionModel.Required)
	projectTerminals := contract.Paths["/api/v1/web/projects/{projectKey}/terminals"]
	require.NotNil(t, projectTerminals.Get)
	require.NotNil(t, projectTerminals.Post)
	require.ElementsMatch(
		t,
		[]string{"200", "400", "403", "404", "409", "422", "500"},
		slices.Collect(maps.Keys(projectTerminals.Get.Responses)),
	)
	require.ElementsMatch(t, []string{"201", "400", "403", "404", "409", "422", "500"},
		slices.Collect(maps.Keys(projectTerminals.Post.Responses)))
	require.Equal(t, "#/components/schemas/WebProjectTerminalCreateRequest",
		projectTerminals.Post.RequestBody.Content[terminalSocketJSON].Schema.Ref)
	projectRequest := contract.Components.Schemas["WebProjectTerminalCreateRequest"]
	require.ElementsMatch(
		t,
		[]string{"worktree_id", "worktree_path", "cols", "rows"},
		slices.Collect(maps.Keys(projectRequest.Properties)),
	)
	require.Empty(t, projectRequest.Required)
	require.Subset(
		t,
		contract.Components.Schemas["WebTerminalErrorCode"].Enum,
		[]string{"unknown_project", "unknown_worktree"},
	)

	// Assert each project and worktree operation is part of the Web Workbench contract.
	for _, route := range []struct {
		method, path, operation string
	}{
		{"get", "/api/v1/web/projects", "GetProjects"},
		{"post", "/api/v1/web/projects/inspect", "InspectProjectPath"},
		{"post", "/api/v1/web/projects", "AddProject"},
		{"post", "/api/v1/web/projects/create", "CreateProject"},
		{"get", "/api/v1/web/projects/{projectKey}", "GetProject"},
		{"put", "/api/v1/web/projects/{projectKey}/setup-script", "UpdateProjectSetupScript"},
		{"get", "/api/v1/web/projects/{projectKey}/git-refs", "GetProjectGitRefs"},
		{"post", "/api/v1/web/projects/{projectKey}/git-fetch", "FetchProjectGitRefs"},
		{"post", "/api/v1/web/git/refs", "InspectGitRefsByPath"},
		{"post", "/api/v1/web/git/fetch", "FetchGitRefsByPath"},
		{"get", "/api/v1/web/worktrees", "ListAllWorktrees"},
		{"get", "/api/v1/web/projects/{projectKey}/worktrees", "GetProjectWorktrees"},
		{"post", "/api/v1/web/worktrees", "CreateWorktree"},
		{"get", "/api/v1/web/worktree-operations/{operationId}", "GetWorktreeOperation"},
		{"get", "/api/v1/web/worktree-operations/{operationId}/output", "GetWorktreeOperationOutput"},
		{"delete", "/api/v1/web/worktree-operations/{operationId}", "CancelWorktreeOperation"},
		{"get", "/api/v1/web/tasks/{id}/checkouts", "GetTaskCheckouts"},
		{"post", "/api/v1/web/projects/{projectKey}/worktrees/import", "ImportExternalWorktree"},
		{"post", "/api/v1/web/projects/{projectKey}/worktrees/{worktreeId}/forget", "ForgetExternalWorktree"},
		{"delete", "/api/v1/web/projects/{projectKey}/worktrees/{worktreeId}", "RemoveManagedWorktree"},
	} {
		item := contract.Paths[route.path]
		op := map[string]*webOperation{
			"get": item.Get, "post": item.Post, "put": item.Put, "delete": item.Delete,
		}[route.method]
		require.NotNil(t, op, route.operation)
		require.Equal(t, route.operation, op.OperationID)
		require.Contains(t, op.Tags, "web")
		status := "200"
		if route.operation == "AddProject" || route.operation == "ImportExternalWorktree" {
			status = "201"
		}
		if route.operation == "CreateWorktree" || route.operation == "CreateProject" {
			status = "202"
		}
		require.Contains(t, op.Responses, status)
	}
	output := contract.Paths["/api/v1/web/worktree-operations/{operationId}/output"].Get
	require.Contains(t, output.Responses["200"].Content, "text/plain; charset=utf-8")
	for model, fields := range map[string][]string{
		"WebWorkspaceError": {
			"code", "error", "managed_worktrees_count", "running_chats", "active_subagents", "modified_count",
			"untracked_count", "dirty_submodules", "ignored_present", "nested_checkout_path", "occupancy", "existing_project",
		},
		"WebGitFetchError": {"code", "error", "cached_refs"},
		"WebTaskWorktree": {
			"id", "path", "branch", "is_linked", "ownership", "chat_count", "removed", "branch_exists", "branch_occupied",
		},
		"WebStreamWorkspaceChanged": {"rev"},
	} {
		for _, field := range fields {
			require.Contains(t, contract.Components.Schemas[model].Properties, field, model)
		}
	}

	// Assert the protected branch is optional and separate from the suggested picker ref.
	refs := contract.Components.Schemas["WebProjectGitRefs"]
	for _, field := range []string{"default_ref", "default_branch"} {
		require.Equal(t, "string", refs.Properties[field].Type)
		require.NotContains(t, refs.Required, field)
	}

	// Assert a task's optional outcome does not change its required lifecycle status.
	task := contract.Components.Schemas["WebTask"]
	require.NotContains(t, task.Required, "outcome")
	outcome := task.Properties["outcome"]
	require.Len(t, outcome.AllOf, 1)
	require.Equal(t, "#/components/schemas/WebSessionOutcome", outcome.AllOf[0].Ref)
	require.Contains(t, task.Required, "status")
	require.ElementsMatch(
		t,
		[]string{"external", "created", "working", "failed", "finished"},
		task.Properties["status"].Enum,
	)

	// Assert entity creation is required and elapsed operations expose optional date-time endpoints.
	require.Contains(t, task.Required, "created_at")
	require.Equal(t, "date-time", task.Properties["created_at"].Format)
	for model, field := range map[string]string{
		"TranscriptEntry": "completed_at",
		"WebTaskActivity": "completed_at",
		"WebAction":       "returned_at",
	} {
		schema := contract.Components.Schemas[model]
		require.Equal(t, "date-time", schema.Properties[field].Format, model)
		require.NotContains(t, schema.Required, field, model)
	}

	// Assert reload tag and all Web Monitoring endpoints exist with expected tags and status codes.
	reloadOp := contract.Paths["/api/v1/reload"].Post
	require.NotNil(t, reloadOp)
	require.Equal(t, "PostReload", reloadOp.OperationID)
	require.Contains(t, reloadOp.Tags, "reload")

	// Assert host browsing has optional query inputs and a parent only below root.
	browse := contract.Paths["/api/v1/web/directories"].Get
	require.NotNil(t, browse)
	require.Contains(t, browse.Tags, "web")
	require.Equal(t, "ListDirectories", browse.OperationID)
	require.Len(t, browse.Parameters, 3)
	var names []string
	for _, param := range browse.Parameters {
		require.Equal(t, "query", param.In)
		require.False(t, param.Required)
		names = append(names, param.Name)
	}
	require.ElementsMatch(t, []string{"path", "show_hidden", "check_projects"}, names)
	require.Contains(t, browse.Responses, "400")
	require.Contains(t, browse.Responses, "500")
	require.Equal(
		t,
		"#/components/schemas/WebDirectoryListing",
		browse.Responses["200"].Content["application/json"].Schema.Ref,
	)
	listing := contract.Components.Schemas["WebDirectoryListing"]
	require.ElementsMatch(t, []string{"path", "home_path", "is_root", "entries"}, listing.Required)
	require.Contains(t, listing.Properties, "parent_path")
	require.NotNil(t, listing.Properties["entries"].Items)
	require.Equal(t, "#/components/schemas/WebDirectoryEntry", listing.Properties["entries"].Items.Ref)
	require.ElementsMatch(
		t,
		[]string{"name", "path", "is_git"},
		contract.Components.Schemas["WebDirectoryEntry"].Required,
	)

	// Assert each independently opened surface can abbreviate host paths.
	for _, name := range []string{"WebTasksResponse", "SessionDetailResponse", "WebFileResponse"} {
		schema := contract.Components.Schemas[name]
		require.Equal(t, "string", schema.Properties["home_path"].Type, name)
		require.NotContains(t, schema.Required, "home_path")
	}

	// Assert the daemon username is optional on all responses that provide editor targets.
	for _, name := range []string{"WebTasksResponse", "SessionDetailResponse", "WebFileResponse", "WebChanges"} {
		schema := contract.Components.Schemas[name]
		require.Equal(t, "string", schema.Properties["host_user"].Type, name)
		require.NotContains(t, schema.Required, "host_user", name)
	}

	// Assert launch, recovery and admission use the same generated web subset as browsing.
	for path, id := range map[string]string{
		"/api/v1/web/workspace-resolution":    "ResolveWorkspace",
		"/api/v1/web/tasks":                   "CreateTask",
		"/api/v1/web/tasks/{id}/open":         "OpenTask",
		"/api/v1/web/tasks/{id}/messages":     "SendMessage",
		"/api/v1/web/tasks/{id}/queue":        "QueueMessage",
		"/api/v1/web/tasks/{id}/queue/pause":  "PauseQueue",
		"/api/v1/web/tasks/{id}/queue/resume": "ResumeQueue",
		"/api/v1/web/tasks/{id}/workflow":     "SelectWorkflow",
	} {
		op := contract.Paths[path].Post
		require.NotNil(t, op, path)
		require.Contains(t, op.Tags, "web")
		require.Equal(t, id, op.OperationID)
		if id != "ResolveWorkspace" {
			require.Contains(t, op.Responses, "202")
			require.Contains(t, op.Responses, "409")
		}
	}
	// Assert message operations describe multipart metadata and ordered uploads.
	for _, op := range []*webOperation{
		contract.Paths["/api/v1/web/tasks/{id}/messages"].Post,
		contract.Paths["/api/v1/web/tasks/{id}/queue"].Post,
		contract.Paths["/api/v1/web/tasks/{id}/queue/{item}"].Patch,
	} {
		require.Contains(t, op.RequestBody.Content, "multipart/form-data")
	}
	// Assert read operations remain available independently of command admission.
	for path, id := range map[string]string{
		"/api/v1/web/tasks":                    "GetTasks",
		"/api/v1/web/launch-options":           "GetLaunchOptions",
		"/api/v1/web/tasks/{id}/images/{part}": "GetMessageImage",
		"/api/v1/web/operations/{operationId}": "GetOperation",
		"/api/v1/web/tasks/outcomes":           "GetTaskOutcomes",
		"/api/v1/web/tasks/{id}":               "GetTask",
		"/api/v1/web/tasks/{id}/mentions":      "GetMentions",
		"/api/v1/web/tasks/{id}/changes":       "GetChanges",
		"/api/v1/web/tasks/{id}/diff":          "GetDiff",
	} {
		resource := contract.Paths[path]
		if id != "GetTasks" {
			require.Nil(t, resource.Post)
		}
		require.NotNil(t, resource.Get, path)
		require.Equal(t, id, resource.Get.OperationID)
		require.Contains(t, resource.Get.Tags, "web")
		require.Contains(t, resource.Get.Responses, "200")
	}

	// Assert the task list accepts optional sorting and repeated stage filters.
	taskList := contract.Paths["/api/v1/web/tasks"].Get
	queries := make(map[string]webSchema)
	var queryNames []string
	for _, param := range taskList.Parameters {
		require.Equal(t, "query", param.In)
		require.False(t, param.Required)
		queries[param.Name] = param.Schema
		queryNames = append(queryNames, param.Name)
		if param.Name == "stage" {
			// Query form serialization explodes arrays by default when not explicit.
			require.True(t, param.Explode == nil || *param.Explode)
		}
	}
	require.ElementsMatch(t, []string{
		"archived", "project_sort", "project", "group", "q", "search_mode", "limit", "offset",
		"task_sort", "parked_last", "stage",
	}, queryNames)
	require.Equal(t, "array", queries["group"].Type)
	require.Equal(t, "string", queries["group"].Items.Type)
	require.Equal(t, "#/components/schemas/WebTaskSearchMode", queries["search_mode"].Ref)
	searchMode := contract.Components.Schemas["WebTaskSearchMode"]
	require.Equal(t, []string{"all", "projects", "chats"}, searchMode.Enum)
	require.Equal(
		t,
		[]string{"WebTaskSearchModeAll", "WebTaskSearchModeProjects", "WebTaskSearchModeChats"},
		searchMode.EnumNames,
	)
	require.Equal(t, "array", queries["stage"].Type)
	require.Equal(t, "string", queries["stage"].Items.Type)
	require.Equal(t, "boolean", queries["parked_last"].Type)
	require.Equal(t, "#/components/schemas/WebTaskSort", queries["task_sort"].Ref)
	require.Equal(t, []string{"created", "stage"}, contract.Components.Schemas["WebTaskSort"].Enum)
	require.Equal(t, "#/components/schemas/WebProjectSort", queries["project_sort"].Ref)
	projectSort := contract.Components.Schemas["WebProjectSort"]
	require.Equal(t, []string{"latest_chat", "name"}, projectSort.Enum)
	require.Equal(t, []string{"WebProjectSortLatestChat", "WebProjectSortName"}, projectSort.EnumNames)

	// Assert catalog, assignment, and board routes publish their exact application statuses.
	stages := contract.Paths["/api/v1/web/work-stages"]
	stage := contract.Paths["/api/v1/web/work-stages/{id}"]
	for _, route := range []struct {
		op       *webOperation
		id       string
		statuses []string
	}{
		{stages.Get, "GetWorkStages", []string{"200", "500"}},
		{stages.Post, "CreateWorkStage", []string{"201", "400", "409", "500"}},
		{stage.Patch, "UpdateWorkStage", []string{"200", "400", "404", "409", "500"}},
		{contract.Paths["/api/v1/web/work-stages/order"].Put, "ReorderWorkStages", []string{"200", "400", "409", "500"}},
		{stage.Delete, "DeleteWorkStage", []string{"200", "404", "500"}},
		{
			contract.Paths["/api/v1/web/tasks/{id}/work-stage"].Put, "SetTaskWorkStage",
			[]string{"200", "400", "404", "409", "500"},
		},
		{contract.Paths["/api/v1/web/board"].Get, "GetBoard", []string{"200", "400", "500"}},
	} {
		require.NotNil(t, route.op, route.id)
		require.Equal(t, route.id, route.op.OperationID)
		require.Contains(t, route.op.Tags, "web")
		require.ElementsMatch(t, route.statuses, slices.Collect(maps.Keys(route.op.Responses)))
	}

	sessionDetailOp := contract.Paths["/api/v1/sessions/{id}"].Get
	require.NotNil(t, sessionDetailOp)
	require.Equal(t, "GetSessionDetail", sessionDetailOp.OperationID)
	require.Contains(t, sessionDetailOp.Tags, "web")
	require.Contains(t, sessionDetailOp.Responses, "200")
	require.Contains(t, sessionDetailOp.Responses, "400")
	require.Contains(t, sessionDetailOp.Responses, "404")
	require.Contains(t, sessionDetailOp.Responses, "500")

	// Assert both detail endpoints expose the same optional directional paging bounds.
	for _, op := range []*webOperation{sessionDetailOp, contract.Paths["/api/v1/web/tasks/{id}"].Get} {
		queries := make(map[string]webSchema)
		for _, param := range op.Parameters {
			if param.In == "query" {
				require.False(t, param.Required)
				queries[param.Name] = param.Schema
			}
		}
		require.Len(t, queries, 5)
		require.Equal(t, "int64", queries["around_cursor"].Format)
		require.Equal(t, "int64", queries["seek"].Format)
		for name, minValue := range map[string]int{"after": 0, "around_cursor": 1, "before": 1, "limit": 1, "seek": 0} {
			require.NotNil(t, queries[name].Minimum, name)
			require.Equal(t, minValue, *queries[name].Minimum, name)
		}
		require.Equal(t, "int64", queries["after"].Format)
		require.Equal(t, "int64", queries["before"].Format)
		require.NotNil(t, queries["limit"].Maximum)
		require.Equal(t, 200, *queries["limit"].Maximum)
	}

	streamOp := contract.Paths["/api/v1/web/stream"].Get
	require.NotNil(t, streamOp)
	require.Equal(t, "GetWebStream", streamOp.OperationID)
	require.ElementsMatch(t, []string{"web", "streaming"}, streamOp.Tags)
	require.Contains(t, streamOp.Responses, "200")
	require.Contains(t, streamOp.Responses, "400")
	require.Contains(t, streamOp.Responses, "406")
	require.Contains(t, streamOp.Responses, "500")
	streamBody := streamOp.Responses["200"].Content["text/event-stream"].Schema
	require.Equal(t, "string", streamBody.Type)
	require.Equal(t, "binary", streamBody.Format)
	require.Empty(t, streamBody.Ref)
	assertOptInBoolean(t, streamOp, "monitor", "monitor_only")
	cuts := map[string]bool{"task_digest": false, "fleet_cut": false, "outcomes_cut": false}
	for _, param := range streamOp.Parameters {
		if _, present := cuts[param.Name]; present {
			require.Equal(t, "query", param.In)
			require.Equal(t, "string", param.Schema.Type)
			require.False(t, param.Required)
			cuts[param.Name] = true
		}
	}
	for name, found := range cuts {
		require.True(t, found, name)
	}
	assertOptInBoolean(t, contract.Paths["/api/v1/web/projects/{projectKey}/worktrees"].Get, "include_unregistered")
	// Assert optional live-path selectors and their rejection contracts across both owners.
	for _, route := range []string{
		"/api/v1/web/tasks/{id}/changes", "/api/v1/web/projects/{projectKey}/changes",
		"/api/v1/web/tasks/{id}/diff", "/api/v1/web/projects/{projectKey}/diff",
		"/api/v1/web/tasks/{id}/git/review", "/api/v1/web/projects/{projectKey}/git/review",
		"/api/v1/web/projects/{projectKey}/checkout-status",
	} {
		op := contract.Paths[route].Get
		require.Contains(t, op.Responses, "400", route)
		found := false
		for _, param := range op.Parameters {
			if param.Name == "worktree_path" {
				require.Equal(t, "query", param.In)
				require.False(t, param.Required)
				require.Equal(t, "string", param.Schema.Type)
				found = true
			}
		}
		require.True(t, found, route)
	}
	for _, base := range []string{"/api/v1/web/tasks/{id}", "/api/v1/web/projects/{projectKey}"} {
		for _, op := range []*webOperation{
			contract.Paths[base+"/file-decorations"].Post, contract.Paths[base+"/terminals"].Get,
		} {
			var selectors []string
			for _, p := range op.Parameters {
				if p.In == "query" && !p.Required && p.Schema.Type == "string" {
					selectors = append(selectors, p.Name)
				}
			}
			require.Contains(t, selectors, "worktree_path", op.OperationID)
			if base == "/api/v1/web/tasks/{id}" {
				require.Contains(t, selectors, "session_id", op.OperationID)
			}
		}
		for _, code := range []string{"403", "409", "422"} {
			require.Contains(t, contract.Paths[base+"/terminals"].Get.Responses, code)
		}
	}
	for _, code := range []string{"403", "409", "422"} {
		require.Contains(t, contract.Paths["/api/v1/web/projects/{projectKey}/checkout-status"].Get.Responses, code)
	}
	for model, fields := range map[string][]string{
		"WebOpenFileRequest":              {"worktree_path", "session_id"},
		"WebCodeNavigationRequest":        {"worktree_path"},
		"WebTerminalCreateRequest":        {"worktree_path"},
		"WebProjectTerminalCreateRequest": {"worktree_path"},
		"WebTaskCheckouts":                {"root_branch", "root_path", "initial_git_error", "workspaces"},
		"WebReviewWorkspace": {
			"session_ids", "worktree_path", "physical_cwd", "root", "branch", "is_main", "problem",
		},
		"WebProjectWorktrees": {"unregistered_worktrees", "unregistered_error"},
		"WebUnregisteredWorktree": {
			"project_key", "path", "branch", "detached", "importable",
			"active_chat_count", "running_count", "status",
		},
		"WebDiffFileSaveRequest":      {"worktree_path"},
		"WebGitCheckoutTarget":        {"worktree_path"},
		"WebProjectGitCheckoutTarget": {"worktree_path"},
	} {
		for _, field := range fields {
			require.Contains(t, contract.Components.Schemas[model].Properties, field, model)
		}
	}
	for _, op := range []*webOperation{
		contract.Paths["/api/v1/web/tasks/{id}/file-decorations"].Post,
		contract.Paths["/api/v1/web/projects/{projectKey}/file-decorations"].Post,
		contract.Paths["/api/v1/web/projects/{projectKey}/checkout-status"].Get,
		contract.Paths["/api/v1/web/tasks/{id}/checkout-observation"].Get,
		contract.Paths["/api/v1/web/tasks/{id}/changes"].Get,
		contract.Paths["/api/v1/web/projects/{projectKey}/changes"].Get,
		contract.Paths["/api/v1/web/tasks/{id}/diff"].Get,
		contract.Paths["/api/v1/web/projects/{projectKey}/diff"].Get,
	} {
		assertOptInBoolean(t, op, "automatic")
	}
	demand := contract.Paths["/api/v1/web/monitor/demand"].Put
	require.NotNil(t, demand)
	for _, code := range []string{"202", "400", "404", "409", "413"} {
		require.Contains(t, demand.Responses, code)
	}

	// Assert inspection is strict JSON and raw content and HTML preview are streaming operations.
	for suffix, id := range map[string]string{
		"":         "GetWebFile",
		"/content": "GetWebFileContent",
		"/preview": "GetWebFilePreview",
	} {
		op := contract.Paths["/api/v1/web/files/{token}"+suffix].Get
		require.NotNil(t, op)
		require.Equal(t, id, op.OperationID)
		require.Contains(t, op.Tags, "web")
		require.Equal(t, suffix != "", slices.Contains(op.Tags, "streaming"))
		for _, status := range []string{"200", "400", "403", "404", "422", "500"} {
			require.Contains(t, op.Responses, status)
		}
	}
	// Assert the HTML route has one required grant and serves only complete HTML or structured errors.
	preview := contract.Paths["/api/v1/web/files/{token}/preview"].Get
	require.Len(t, preview.Parameters, 1)
	require.Equal(t, "token", preview.Parameters[0].Name)
	require.Equal(t, "path", preview.Parameters[0].In)
	require.True(t, preview.Parameters[0].Required)
	require.Len(t, preview.Responses, 8)
	html := preview.Responses["200"].Content["text/html; charset=utf-8"].Schema
	require.Equal(t, "string", html.Type)
	require.Equal(t, "binary", html.Format)
	for _, status := range []string{"400", "413", "415"} {
		require.Equal(
			t,
			"#/components/schemas/ErrorDetail",
			preview.Responses[status].Content["application/json"].Schema.Ref,
		)
	}
	for _, status := range []string{"403", "404", "422", "500"} {
		require.Equal(
			t,
			"#/components/schemas/WebFileErrorDetail",
			preview.Responses[status].Content["application/json"].Schema.Ref,
		)
	}
	// Assert the file browser operations and composer suggestions share the generated entry contracts.
	assertFileBrowserContract(t, map[string]*webOperation{
		"GetTaskFileTree":    contract.Paths["/api/v1/web/tasks/{id}/files/tree"].Get,
		"SearchTaskFiles":    contract.Paths["/api/v1/web/tasks/{id}/files/search"].Get,
		"GetProjectFileTree": contract.Paths["/api/v1/web/projects/{projectKey}/files/tree"].Get,
		"SearchProjectFiles": contract.Paths["/api/v1/web/projects/{projectKey}/files/search"].Get,
		"ListHostEntries":    contract.Paths["/api/v1/web/fs/entries"].Get,
		"OpenWebFile":        contract.Paths["/api/v1/web/files/open"].Post,
		"GetMentions":        contract.Paths["/api/v1/web/tasks/{id}/mentions"].Get,
	}, contract.Components.Schemas)

	schemas := contract.Components.Schemas
	assertLogicalToolDetail(t, schemas,
		contract.Paths["/api/v1/web/tasks/{id}/activity/{cursor}"].Get,
		contract.Paths["/api/v1/sessions/{id}/entries/{cursor}"].Get,
	)
	// Assert one action contract covers both task updates and ordered session history.
	for _, name := range []string{"WebTaskActivity", "WebSessionActivity"} {
		require.Equal(t, "#/components/schemas/WebAction", schemas[name].Properties["action"].Ref)
		require.Equal(t, "int64", schemas[name].Properties["seq"].Format)
	}
	for _, name := range []string{"WebTask", "WebSessionDetail", "WebSessionSummary"} {
		require.Contains(t, schemas[name].Required, "waiting")
	}
	for _, name := range []string{"SessionDetailResponse", "WebTaskResponse"} {
		require.Subset(t, schemas[name].Required, []string{
			"cursor", "has_before", "has_after", "count_before", "count_within", "count_after", "history_indices",
		})
		require.NotContains(t, schemas[name].Properties, "has_more")
	}
	require.Contains(t, schemas["WebTasksResponse"].Required, "has_more")
	require.Contains(t, schemas["WebTasksResponse"].Required, "activity")
	require.Len(t, schemas["WebTasksResponse"].Properties["activity"].AllOf, 1)
	require.Equal(
		t,
		"#/components/schemas/WebFleetActivity",
		schemas["WebTasksResponse"].Properties["activity"].AllOf[0].Ref,
	)
	require.ElementsMatch(
		t,
		[]string{"running_chats", "active_subagents", "items"},
		schemas["WebFleetActivity"].Required,
	)
	require.Equal(t, "#/components/schemas/WebActiveAgent", schemas["WebFleetActivity"].Properties["items"].Items.Ref)
	require.Contains(t, schemas["SessionDetailResponse"].Required, "history")
	require.NotContains(t, schemas["SessionDetailResponse"].Properties, "entries")
	require.Equal(t, "int64", schemas["SessionDetailResponse"].Properties["active_turn"].Format)
	require.Contains(t, schemas["WebSessionSummary"].Required, "transcript_cursor")
	activity := schemas["WebSessionActivity"]
	require.NotContains(t, activity.Properties, "entry_index")
	require.Contains(t, activity.Required, "slot")
	require.NotNil(t, activity.Properties["slot"].Minimum)
	require.Zero(t, *activity.Properties["slot"].Minimum)
	require.Equal(t, "#/components/schemas/SessionTranscriptEntry", activity.Properties["entry"].Ref)
	require.NotContains(t, schemas["SessionTranscriptEntry"].Properties, "index")
	require.Contains(t, schemas["TranscriptEntry"].Required, "index")
	for _, name := range []string{"TranscriptEntry", "SessionTranscriptEntry"} {
		require.Contains(t, schemas[name].Properties, "subject")
	}
	for _, name := range []string{"WebTaskActivity", "WebSessionActivity"} {
		require.Equal(t, "#/components/schemas/WebChildSettlement", schemas[name].Properties["child_settlement"].Ref)
	}
	response := schemas["WebChildSettlement"].Properties["response"]
	require.NotNil(t, response.XOmitEmpty)
	require.False(t, *response.XOmitEmpty)
	require.NotNil(t, response.XOmitZero)
	require.True(t, *response.XOmitZero)
	require.Contains(t, schemas["WebAction"].Properties["tool"].Enum, "subagent_stop")
	for _, name := range []string{
		"tool_id", "tool_subject", "tool_args", "tool_failed", "file_links", "tool_server", "tool_arg_links",
	} {
		require.Contains(t, schemas["WebChatItem"].Properties, name)
	}
	for _, name := range []string{"TranscriptEntry", "WebTaskActivity"} {
		require.Equal(t, "#/components/schemas/WorkflowCall", schemas[name].Properties["workflow_call"].Ref)
		require.NotContains(t, schemas[name].Required, "workflow_call")
	}
	require.Equal(t, "string", schemas["TranscriptEntry"].Properties["tool_server"].Type)
	require.Equal(t, "boolean", schemas["WebTaskActivity"].Properties["hidden"].Type)
	require.NotContains(t, schemas["WebTaskActivity"].Required, "hidden")
	for _, name := range []string{"TranscriptEntry", "TranscriptToolArgument", "WebFileResponse"} {
		links := schemas[name].Properties["file_links"]
		require.NotNil(t, links.Items)
		require.Equal(t, "#/components/schemas/TranscriptFileLink", links.Items.Ref)
		require.NotContains(t, schemas[name].Required, "file_links")
	}
	require.Equal(
		t,
		[]string{
			"WebFilePreviewMarkdown",
			"WebFilePreviewHTML",
			"WebFilePreviewText",
			"WebFilePreviewImage",
			"WebFilePreviewPDF",
			"WebFilePreviewOversized",
			"WebFilePreviewBinary",
		},
		schemas["WebFilePreviewKind"].EnumNames,
	)
	require.Equal(
		t,
		[]string{
			"WebFileErrorGrantInvalid",
			"WebFileErrorFileNotFound",
			"WebFileErrorPermissionDenied",
			"WebFileErrorProtectedPath",
			"WebFileErrorNonRegularFile",
			"WebFileErrorPayloadTooLarge",
			"WebFileErrorInternalError",
			"WebFileErrorUnknownTask",
			"WebFileErrorUnknownProject",
			"WebFileErrorUnknownWorktree",
			"WebFileErrorNoWorkingDirectory",
			"WebFileErrorMissingDirectory",
			"WebFileErrorStaleCheckout",
			"WebFileErrorUnknownSession",
		},
		schemas["WebFileErrorCode"].EnumNames,
	)
	body := schemas["WebFileResponse"].Properties["text"]
	require.Equal(t, new(false), body.XOmitEmpty)
	require.Equal(t, new(true), body.XOmitZero)

	// Assert SSE envelope schemas are published in components.schemas.
	for _, name := range []string{"WebStreamFleetChanged", "WebStreamOutcomesChanged"} {
		envelope := contract.Components.Schemas[name]
		require.Equal(t, "object", envelope.Type)
		require.Empty(t, envelope.Required)
		require.Empty(t, envelope.Properties)
	}
	require.NotContains(t, schemas["WebTaskActivity"].Required, "attention_eligible")
	require.Equal(t, "boolean", schemas["WebTaskActivity"].Properties["attention_eligible"].Type)

	synced := schemas["WebStreamSynced"]
	require.Equal(t, "object", synced.Type)
	require.Equal(t, []string{"boot_id"}, synced.Required)
	require.Equal(t, "string", synced.Properties["boot_id"].Type)
	require.Equal(t, "boolean", synced.Properties["task_synced"].Type)
	for model, field := range map[string]string{
		"WebTaskResponse":         "metadata_digest",
		"WebTasksResponse":        "fleet_cut",
		"WebTaskOutcomesResponse": "outcomes_cut",
	} {
		require.Contains(t, schemas[model].Required, field)
		require.Equal(t, "string", schemas[model].Properties[field].Type)
	}

	sessionMissing := contract.Components.Schemas["WebStreamSessionMissing"]
	require.Equal(t, "object", sessionMissing.Type)
	require.ElementsMatch(t, []string{"session_id"}, sessionMissing.Required)
	require.Equal(t, "string", sessionMissing.Properties["session_id"].Type)

	patchesEnvelope := contract.Components.Schemas["WebStreamTranscriptPatches"]
	require.Equal(t, "object", patchesEnvelope.Type)
	require.ElementsMatch(t, []string{"seq", "patches"}, patchesEnvelope.Required)
	require.Equal(t, "integer", patchesEnvelope.Properties["seq"].Type)
	require.Equal(t, "int64", patchesEnvelope.Properties["seq"].Format)
	require.Equal(t, "array", patchesEnvelope.Properties["patches"].Type)
	require.NotNil(t, patchesEnvelope.Properties["patches"].Items)
	require.Equal(t, "#/components/schemas/TranscriptPatch", patchesEnvelope.Properties["patches"].Items.Ref)
	require.Equal(t, "object", patchesEnvelope.Properties["subagent_roles"].Type)

	patchSchema := contract.Components.Schemas["TranscriptPatch"]
	require.Equal(t, "object", patchSchema.Type)
	require.ElementsMatch(t, []string{"op", "entry"}, patchSchema.Required)
	require.Equal(t, "#/components/schemas/TranscriptPatchOp", patchSchema.Properties["op"].Ref)
	require.Equal(t, "#/components/schemas/TranscriptEntry", patchSchema.Properties["entry"].Ref)

	// Assert TranscriptEntry keeps event_kind and outcome as free strings for forward-compatible unknown values.
	entrySchema := contract.Components.Schemas["TranscriptEntry"]
	require.Equal(t, "object", entrySchema.Type)
	require.Equal(t, "string", entrySchema.Properties["event_kind"].Type)
	require.Empty(t, entrySchema.Properties["event_kind"].Ref)
	require.Equal(t, "string", entrySchema.Properties["outcome"].Type)
	require.Empty(t, entrySchema.Properties["outcome"].Ref)

	// Assert all 24 fields of TranscriptSubagentCall are published.
	subagentCall := contract.Components.Schemas["TranscriptSubagentCall"]
	require.Equal(t, "object", subagentCall.Type)
	require.Len(t, subagentCall.Properties, 24)
	for _, field := range []string{
		"op", "state", "target_role", "target_session_id", "session_ids", "cwd", "description",
		"prompt", "message", "wait_inactive_session_ids", "timeout_seconds", "raw_result", "error_text", "list_parsed",
		"started_id", "wait_parsed", "wait_timeout", "status_parsed", "stop_outcome", "wait_results",
		"sessions", "init_subagents", "list_items", "available_workflows",
	} {
		require.Contains(t, subagentCall.Properties, field)
	}

	// Assert explicit-empty optional string fields carry x-omitempty=false and x-omitzero=true.
	detailSchema := contract.Components.Schemas["WebSessionDetail"]
	detailResp := detailSchema.Properties["response"]
	require.NotNil(t, detailResp.XOmitEmpty)
	require.False(t, *detailResp.XOmitEmpty)
	require.NotNil(t, detailResp.XOmitZero)
	require.True(t, *detailResp.XOmitZero)

	waitResultSchema := contract.Components.Schemas["TranscriptSubagentWaitResult"]
	require.Equal(t, "string", waitResultSchema.Properties["stopped_by"].Type)
	require.NotContains(t, waitResultSchema.Required, "stopped_by")
	require.NotContains(t, schemas["WebAction"].Properties, "any")
	target := schemas["WebActionTarget"]
	require.Equal(t, "boolean", target.Properties["inactive"].Type)
	require.NotContains(t, target.Required, "inactive")
	targetResponse := target.Properties["response"]
	require.Equal(t, "string", targetResponse.Type)
	require.NotContains(t, target.Required, "response")
	require.Equal(t, new(false), targetResponse.XOmitEmpty)
	require.Equal(t, new(true), targetResponse.XOmitZero)
	waitResp := waitResultSchema.Properties["response"]
	require.NotNil(t, waitResp.XOmitEmpty)
	require.False(t, *waitResp.XOmitEmpty)
	require.NotNil(t, waitResp.XOmitZero)
	require.True(t, *waitResp.XOmitZero)

	require.ElementsMatch(
		t,
		[]string{"listing", "search", "file", "git", "row", "worktrees", "checkout"},
		contract.Components.Schemas["WebMonitorInterestKind"].Enum,
	)
	require.Equal(t, "string", contract.Components.Schemas["WebMonitorInterest"].Properties["worktree_path"].Type)
	// Assert all closed string enums carry their exact wire values.
	for name, values := range map[string][]string{
		"WebFilePreviewKind":  {"markdown", "html", "text", "image", "pdf", "oversized", "binary"},
		"WebDiffSectionLayer": {"staged", "unstaged", "committed", "commit"},
		"WebDiffSectionKind":  {"text", "metadata", "unavailable"},
		"WebFileErrorCode": {
			"grant_invalid", "file_not_found", "permission_denied", "protected_path", "non_regular_file",
			"payload_too_large", "internal_error", "unknown_task", "unknown_project", "unknown_worktree",
			"no_working_directory", "missing_directory", "stale_checkout", "unknown_session",
		},
		"WebFileOriginKind":           {"task", "session", "project"},
		"WebSessionStatus":            {"starting", "running", "idle", "suspended", "error"},
		"WebSessionOutcome":           {"completed", "failed", "stopped"},
		"TranscriptPatchOp":           {"append", "update"},
		"TranscriptToolState":         {"pending", "succeeded", "failed"},
		"TranscriptSubagentCallState": {"pending", "succeeded", "failed"},
		"TranscriptSubagentOp": {
			"init", "subagent_list", "subagent_start", "subagent_send",
			"subagent_wait", "subagent_status", "subagent_stop",
		},
		"TranscriptEntryStatus": {
			"neutral", "info", "assistant", "success", "warning", "failure",
		},
		"TranscriptEntryKind": {
			"prompt", "answer", "thinking", "tool", "subagent", "workflow", "diagnostic",
			"session_started", "session_suspended", "turn_failed", "turn_finished_other",
			"interrupt_diagnostic", "lifecycle_failure", "unknown_event",
		},
		"TranscriptSettlement": {"interrupted", "canceled before start"},
	} {
		enum := contract.Components.Schemas[name]
		require.Equal(t, "string", enum.Type, name)
		require.ElementsMatch(t, values, enum.Enum, name)
	}

	// Assert project groups catalog routes, atomic project general route, and selective group_ids placement.
	require.Contains(t, schemas["WebProjectDetail"].Required, "group_ids")
	require.Equal(t, "array", schemas["WebProjectDetail"].Properties["group_ids"].Type)
	for _, untouched := range []string{"WebProject", "WebProjectInspection", "WebTaskProject"} {
		require.NotContains(t, schemas[untouched].Properties, "group_ids", untouched)
	}
	for _, reqModel := range []string{"WebAddProject", "WebCreateProject", "WebUpdateProjectGeneral"} {
		require.NotContains(t, schemas[reqModel].Required, "group_ids", reqModel)
		require.Equal(t, "array", schemas[reqModel].Properties["group_ids"].Type, reqModel)
	}
	require.ElementsMatch(
		t,
		[]string{"groups", "ungrouped_count", "total_project_count"},
		schemas["WebProjectGroupsResponse"].Required,
	)
	require.ElementsMatch(t, []string{"id", "name", "project_count"}, schemas["WebProjectGroup"].Required)
	require.Equal(t, "array", schemas["WebProjectGroup"].Properties["project_names"].Type)
	require.Equal(t, "GetProjectGroups", contract.Paths["/api/v1/web/project-groups"].Get.OperationID)
	require.Equal(t, "CreateProjectGroup", contract.Paths["/api/v1/web/project-groups"].Post.OperationID)
	require.Equal(t, "UpdateProjectGroup", contract.Paths["/api/v1/web/project-groups/{id}"].Patch.OperationID)
	require.Equal(t, "DeleteProjectGroup", contract.Paths["/api/v1/web/project-groups/{id}"].Delete.OperationID)
	require.Equal(
		t,
		"UpdateProjectGeneral",
		contract.Paths["/api/v1/web/projects/{projectKey}/general"].Patch.OperationID,
	)
	require.Contains(t, schemas["WebTasksResponse"].Properties, "archive_scope_fingerprint")
	require.NotContains(t, schemas["WebTasksResponse"].Required, "archive_scope_fingerprint")
	require.Contains(t, schemas["WebTaskOutcome"].Required, "project_key")
	require.Equal(t, "string", schemas["WebTaskOutcome"].Properties["project_key"].Type)
	require.NotContains(t, schemas["WebTaskOutcome"].Required, "group_ids")
	require.Equal(t, "array", schemas["WebTaskOutcome"].Properties["group_ids"].Type)
	require.NotContains(t, schemas["WebTaskOutcome"].Required, "alert_cursor")
	require.Equal(t, "integer", schemas["WebTaskOutcome"].Properties["alert_cursor"].Type)
	memoryScope := schemas["WebMemorySearchScope"]
	require.Equal(t, []string{"current", "project", "groups", "all"}, memoryScope.Enum)
	require.Equal(
		t,
		[]string{"WebMemoryScopeCurrent", "WebMemoryScopeProject", "WebMemoryScopeGroups", "WebMemoryScopeAll"},
		memoryScope.EnumNames,
	)
	emptyArchive := contract.Paths["/api/v1/web/archive"].Delete
	require.ElementsMatch(t, []string{"200", "400", "409", "500"}, slices.Collect(maps.Keys(emptyArchive.Responses)))
	var emptyArchiveParams []string
	for _, param := range emptyArchive.Parameters {
		emptyArchiveParams = append(emptyArchiveParams, param.Name)
	}
	require.ElementsMatch(t, []string{"group", "scope_fingerprint"}, emptyArchiveParams)
	var boardParams []string
	for _, param := range contract.Paths["/api/v1/web/board"].Get.Parameters {
		boardParams = append(boardParams, param.Name)
	}
	require.Contains(t, boardParams, "group")
	var historyParams []string
	for _, param := range contract.Paths["/api/v1/web/memory/search"].Get.Parameters {
		historyParams = append(historyParams, param.Name)
	}
	require.Contains(t, historyParams, "group")
}

// assertFileBrowserContract verifies browser routes, typed failures, and structured mention entries.
func assertFileBrowserContract(t *testing.T, ops map[string]*webOperation, schemas map[string]webSchema) {
	t.Helper()
	const schemaRef = "#/components/schemas/"
	const jsonMedia = "application/json"
	for _, route := range []struct {
		id, success, failure string
		params               []string
		checkoutConflict     bool
	}{
		{
			"GetTaskFileTree", "WebProjectTreeResponse", "WebFileBrowserError",
			[]string{"id", "session_id", "path", "include_ignored", "membership_only", "worktree_path"},
			true,
		},
		{
			"SearchTaskFiles", "WebProjectSearchResponse", "WebFileBrowserError",
			[]string{"id", "session_id", "q", "include_ignored", "membership_only", "worktree_path"},
			true,
		},
		{
			"GetProjectFileTree", "WebProjectTreeResponse", "WebFileBrowserError",
			[]string{"projectKey", "worktree_id", "path", "include_ignored", "membership_only", "worktree_path"},
			true,
		},
		{
			"SearchProjectFiles", "WebProjectSearchResponse", "WebFileBrowserError",
			[]string{"projectKey", "worktree_id", "q", "include_ignored", "membership_only", "worktree_path"},
			true,
		},
		{
			"ListHostEntries",
			"WebHostEntriesResponse",
			"WebFileBrowserError",
			[]string{"path", "show_hidden", "dirs_only", "prefix"},
			false,
		},
		{"OpenWebFile", "WebFileResponse", "WebFileErrorDetail", nil, true},
	} {
		op := ops[route.id]
		require.NotNil(t, op, route.id)
		require.Equal(t, route.id, op.OperationID)
		require.Contains(t, op.Tags, "web")
		require.Equal(t, schemaRef+route.success, op.Responses["200"].Content[jsonMedia].Schema.Ref)
		require.Equal(t, schemaRef+"ErrorDetail", op.Responses["400"].Content[jsonMedia].Schema.Ref)
		for _, status := range []string{"403", "404", "422", "500"} {
			require.Equal(t, schemaRef+route.failure, op.Responses[status].Content[jsonMedia].Schema.Ref, route.id)
		}
		if route.checkoutConflict {
			require.Equal(t, schemaRef+route.failure, op.Responses["409"].Content[jsonMedia].Schema.Ref)
			require.Len(t, op.Responses, 7)
		} else {
			require.Len(t, op.Responses, 6)
		}
		var names []string
		for _, param := range op.Parameters {
			names = append(names, param.Name)
			if param.Name == "id" || param.Name == "projectKey" {
				require.True(t, param.Required)
				require.Equal(t, "path", param.In)
			} else {
				require.False(t, param.Required)
				require.Equal(t, "query", param.In)
			}
			switch param.Name {
			case "include_ignored", "membership_only", "show_hidden", "dirs_only":
				require.Equal(t, "boolean", param.Schema.Type)
				require.Equal(t, new(false), param.Schema.Default)
			default:
				require.Equal(t, "string", param.Schema.Type)
			}
		}
		require.ElementsMatch(t, route.params, names, route.id)
	}
	open := ops["OpenWebFile"].RequestBody
	require.True(t, open.Required)
	require.Equal(t, schemaRef+"WebOpenFileRequest", open.Content[jsonMedia].Schema.Ref)
	require.Equal(t, schemaRef+"WebMentions", ops["GetMentions"].Responses["200"].Content[jsonMedia].Schema.Ref)

	// Assert required and optional payload fields and their shared enum and item types.
	for model, fields := range map[string][]string{
		"WebProjectTreeResponse":   {"root_path", "path", "entries", "truncated"},
		"WebProjectSearchResponse": {"root_path", "entries", "truncated"},
		"WebHostEntriesResponse":   {"path", "is_root", "home_path", "entries", "truncated"},
		"WebFileBrowserEntry":      {"name", "path", "abs_path", "kind"},
		"WebOpenFileRequest":       {"scope", "path"},
		"WebFileBrowserError":      {"code", "error"},
		"WebMentions":              {"base_path", "items", "truncated"},
		"WebMentionItem":           {"abs_path", "name", "kind"},
	} {
		require.ElementsMatch(t, fields, schemas[model].Required, model)
	}
	for _, model := range []string{"WebProjectTreeResponse", "WebProjectSearchResponse", "WebHostEntriesResponse"} {
		items := schemas[model].Properties["entries"].Items
		require.NotNil(t, items, model)
		require.Equal(t, schemaRef+"WebFileBrowserEntry", items.Ref)
	}
	require.Equal(t, "string", schemas["WebHostEntriesResponse"].Properties["parent_path"].Type)
	entry := schemas["WebFileBrowserEntry"]
	require.Equal(t, "boolean", entry.Properties["ignored"].Type)
	require.Equal(t, "int64", entry.Properties["size"].Format)
	require.Equal(t, new(0), entry.Properties["size"].Minimum)
	mentions := schemas["WebMentions"]
	require.Len(t, mentions.Properties, 3)
	require.Equal(t, "string", mentions.Properties["base_path"].Type)
	require.Equal(t, "boolean", mentions.Properties["truncated"].Type)
	require.NotNil(t, mentions.Properties["items"].Items)
	require.Equal(t, schemaRef+"WebMentionItem", mentions.Properties["items"].Items.Ref)
	for _, name := range []string{"abs_path", "nav_path", "name", "parent"} {
		require.Equal(t, "string", schemas["WebMentionItem"].Properties[name].Type)
	}
	for _, model := range []string{"WebFileBrowserEntry", "WebMentionItem"} {
		kind := schemas[model].Properties["kind"].AllOf
		require.Len(t, kind, 1, model)
		require.Equal(t, schemaRef+"WebFileEntryKind", kind[0].Ref)
	}
	for _, selector := range []string{"task_id", "project_key", "worktree_id"} {
		require.Equal(t, "string", schemas["WebOpenFileRequest"].Properties[selector].Type)
	}
	scope := schemas["WebOpenFileRequest"].Properties["scope"].AllOf
	require.Len(t, scope, 1)
	require.Equal(t, schemaRef+"WebOpenFileScope", scope[0].Ref)
	code := schemas["WebFileBrowserError"].Properties["code"].AllOf
	require.Len(t, code, 1)
	require.Equal(t, schemaRef+"WebFileBrowserErrorCode", code[0].Ref)
	require.Equal(t, "string", schemas["WebFileBrowserError"].Properties["error"].Type)

	for _, enum := range []struct {
		model         string
		values, names []string
	}{
		{"WebFileEntryKind", []string{"file", "dir"}, []string{"WebFileEntryFile", "WebFileEntryDir"}},
		{"WebOpenFileScope", []string{"project", "host"}, []string{"WebOpenFileScopeProject", "WebOpenFileScopeHost"}},
		{
			"WebFileBrowserErrorCode",
			[]string{
				"unknown_task", "unknown_project", "unknown_worktree", "not_found", "no_working_directory",
				"missing_directory", "stale_checkout", "protected_path", "permission_denied", "not_directory", "internal_error",
				"unknown_session",
			},
			[]string{
				"WebFileBrowserErrorUnknownTask", "WebFileBrowserErrorUnknownProject", "WebFileBrowserErrorUnknownWorktree",
				"WebFileBrowserErrorNotFound", "WebFileBrowserErrorNoWorkingDirectory",
				"WebFileBrowserErrorMissingDirectory", "WebFileBrowserErrorStaleCheckout", "WebFileBrowserErrorProtectedPath",
				"WebFileBrowserErrorPermissionDenied", "WebFileBrowserErrorNotDirectory", "WebFileBrowserErrorInternalError",
				"WebFileBrowserErrorUnknownSession",
			},
		},
	} {
		require.Equal(t, enum.values, schemas[enum.model].Enum)
		require.Equal(t, enum.names, schemas[enum.model].EnumNames)
	}
}

// assertLogicalToolDetail checks compact history fields and each detail route's address and payload.
func assertLogicalToolDetail(t *testing.T, schemas map[string]webSchema, task, session *webOperation) {
	t.Helper()
	for name, fields := range map[string]map[string]string{
		"WebTaskResponse": {"resolved_anchor_cursor": "integer"},
		"WebTaskActivity": {"end_cursor": "integer"},
		"WebChatItem": {
			"tool_anchor_cursor": "integer", "tool_preview": "string", "tool_payload_deferred": "boolean",
		},
		"SessionTranscriptEntry": {"tool_preview": "string", "tool_payload_deferred": "boolean"},
		"TranscriptEntry":        {"tool_preview": "string", "tool_payload_deferred": "boolean"},
		"WebTaskActivityDetail":  {"tool_preview": "string"},
		"WebSessionEntryDetail":  {"tool_preview": "string"},
	} {
		for field, fieldType := range fields {
			schema := schemas[name]
			require.Equal(t, fieldType, schema.Properties[field].Type, "%s.%s", name, field)
			require.NotContains(t, schema.Required, field)
			if fieldType == "integer" {
				require.Equal(t, "int64", schema.Properties[field].Format)
			}
		}
	}

	assertToolDetailRoute(t, task, "GetTaskActivityDetail", "WebTaskActivityDetail", false)
	assertToolDetailRoute(t, session, "GetSessionEntryDetail", "WebSessionEntryDetail", true)
	taskModel := schemas["WebTaskActivityDetail"]
	require.ElementsMatch(t, []string{"resolved_cursor", "kind"}, taskModel.Required)
	require.ElementsMatch(t, []string{
		"resolved_cursor", "kind", "completed_at", "tool_subject", "tool_preview", "tool_args",
		"tool_arg_links", "text", "error", "tool_failed", "tool_background", "nested_tools",
	}, slices.Collect(maps.Keys(taskModel.Properties)))
	require.Equal(t, "int64", taskModel.Properties["resolved_cursor"].Format)
	require.Equal(t, schemas["WebTaskActivity"].Properties["kind"].Type, taskModel.Properties["kind"].Type)
	for _, model := range []webSchema{schemas["WebChatItem"], taskModel} {
		args := model.Properties["tool_args"]
		require.Equal(t, "object", args.Type)
		require.NotContains(t, model.Required, "tool_args")
		require.Equal(t, new(true), args.XSkipOptionalPointer)
		require.Equal(t, new(false), args.XOmitEmpty)
		require.Equal(t, new(true), args.XOmitZero)
	}
	sessionModel := schemas["WebSessionEntryDetail"]
	require.Empty(t, sessionModel.Required)
	require.ElementsMatch(t, []string{
		"tool_state", "completed_at", "subject", "tool_preview", "tool_args", "result", "detail",
		"tool_background", "nested_tools",
	}, slices.Collect(maps.Keys(sessionModel.Properties)))

	// Assert both timelines and their detail routes expose the same optional child snapshot.
	for _, name := range []string{
		"WebChatItem", "WebTaskActivityDetail", "SessionTranscriptEntry", "WebSessionEntryDetail", "TranscriptEntry",
	} {
		field := schemas[name].Properties["nested_tools"]
		require.NotContains(t, schemas[name].Required, "nested_tools", name)
		require.Equal(t, "array", field.Type, name)
		require.NotNil(t, field.Items, name)
		require.Equal(t, "#/components/schemas/NestedTool", field.Items.Ref, name)
	}
	require.ElementsMatch(t, []string{"id", "name", "state"}, schemas["NestedTool"].Required)
	require.Equal(t, "#/components/schemas/TranscriptToolState", schemas["NestedTool"].Properties["state"].Ref)
	require.Equal(t, "#/components/schemas/TranscriptToolState", sessionModel.Properties["tool_state"].Ref)
	require.NotNil(t, sessionModel.Properties["tool_args"].Items)
	require.Equal(t, "#/components/schemas/TranscriptToolArgument", sessionModel.Properties["tool_args"].Items.Ref)
}

// assertToolDetailRoute verifies the generated operation's required address parameters and response statuses.
func assertToolDetailRoute(t *testing.T, op *webOperation, operation, model string, hasSlot bool) {
	t.Helper()
	require.NotNil(t, op)
	require.Equal(t, operation, op.OperationID)
	require.Contains(t, op.Tags, "web")
	require.Equal(t, "#/components/schemas/"+model, op.Responses["200"].Content["application/json"].Schema.Ref)
	for _, code := range []string{"400", "404", "500"} {
		require.Equal(t, "#/components/schemas/ErrorDetail", op.Responses[code].Content["application/json"].Schema.Ref)
	}
	seen := make([]string, 0, len(op.Parameters))
	for _, p := range op.Parameters {
		seen = append(seen, p.Name)
		require.True(t, p.Required)
		switch p.Name {
		case "id":
			require.Equal(t, "path", p.In)
			require.Equal(t, "string", p.Schema.Type)
		case "cursor":
			require.Equal(t, "path", p.In)
			require.Equal(t, "int64", p.Schema.Format)
			require.Equal(t, new(1), p.Schema.Minimum)
		case "slot":
			require.Equal(t, "query", p.In)
			require.Equal(t, "integer", p.Schema.Type)
			require.Equal(t, new(0), p.Schema.Minimum)
		}
	}
	want := []string{"id", "cursor"}
	if hasSlot {
		want = append(want, "slot")
	}
	require.ElementsMatch(t, want, seen)
}
