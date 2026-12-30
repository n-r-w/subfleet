//go:build integration

package tests

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/tests/internal/harness"
	mcptest "github.com/n-r-w/subfleet/tests/internal/mcp"
	wire "github.com/n-r-w/subfleet/tests/internal/operator"
)

// Memory roles use the same test backend but have distinct authorized scopes.
const memoryRoles = `  agents: [worker, reviewer, auditor]
agents:
  worker: {backend: pi, description: Current worker, memory_scope: current, agents: [reviewer]}
  reviewer: {backend: pi, description: Workspace reviewer, memory_scope: workspace}
  auditor: {backend: pi, description: All auditor, memory_scope: all}
`

// TestMemoryIndexesNestedChildAfterParentSettles checks the daemon's persistent search across a live delegated turn.
func TestMemoryIndexesNestedChildAfterParentSettles(t *testing.T) {
	t.Parallel()
	// Arrange a held worker prompt and bind a caller that can start a nested reviewer.
	h := newMemoryDaemon(t, memoryOn)
	replaceMemoryConfig(
		t,
		h,
		"  agents: [worker]\nagents: {worker: {backend: pi, description: Test worker}}\n",
		memoryRoles,
	)
	require.NoError(t, os.WriteFile(filepath.Join(h.dir, "manual-compact"), nil, 0o600))
	startMemoryDaemon(t, h)
	task := launchMemoryChat(t, h, h.dir, "launch")
	beginHeldMemoryTurn(t, h, task)
	parent := connectMemoryMCP(t, h, true)
	worker, workerID, workerGlobal := startMemoryChild(t, h, parent, "managed", "worker", "hold")
	owner := registerMemoryCaller(t, worker, nil)

	// Act by completing the nested review while the worker's first prompt is still open.
	const beacon = "nestedsettlementbeacon"
	_, reviewerID, reviewerGlobal := startMemoryChild(t, h, worker, owner, "reviewer", beacon)
	callMemory(t, worker, "subagent_wait", map[string]any{
		"orchestrator_token": owner, "session_ids": []string{reviewerID}, "timeout_seconds": 3,
	}, false)
	inSession := func(hit webapi.WebMemorySearchHit, id string) bool {
		return hit.SessionId != nil && *hit.SessionId == id
	}
	settlement := func(hit webapi.WebMemorySearchHit) bool {
		return inSession(hit, workerGlobal) && hit.BlockKind == webapi.WebMemoryOutcome
	}
	// Assert indexing has caught up with the reviewer without publishing its settlement under the open worker.
	pollMemory(t, func() bool {
		hits := searchMemory(t, h, beacon, nil).Hits
		if !slices.ContainsFunc(
			hits,
			func(hit webapi.WebMemorySearchHit) bool { return inSession(hit, reviewerGlobal) },
		) {
			return false
		}
		require.False(t, slices.ContainsFunc(hits, settlement))
		return true
	})

	// Act by steering the held worker to a normal finish.
	callMemory(t, parent, "subagent_send", map[string]any{
		"orchestrator_token": "managed", "session_id": workerID, "message": "finish parent",
	}, false)
	callMemory(t, parent, "subagent_wait", map[string]any{
		"orchestrator_token": "managed", "session_ids": []string{workerID}, "timeout_seconds": 3,
	}, false)
	// Assert global search attributes the nested settlement to the worker's first turn in this task.
	pollMemory(t, func() bool {
		hits := searchMemory(t, h, beacon, nil).Hits
		i := slices.IndexFunc(hits, settlement)
		if i == -1 {
			return false
		}
		require.Equal(t, task, hits[i].TaskId)
		require.EqualValues(t, 1, hits[i].TurnOrdinal)
		return true
	})
	finishHeldMemoryTurn(t, h, task)
}

// TestMemoryScopesAcrossWorktrees exercises managed and delegated eligibility under a real linked Git checkout.
func TestMemoryScopesAcrossWorktrees(t *testing.T) {
	t.Parallel()
	// Arrange two linked checkouts and a separate repository, plus three delegated grants.
	h := newMemoryDaemon(t, memoryOn)
	replaceMemoryConfig(
		t,
		h,
		"  agents: [worker]\nagents: {worker: {backend: pi, description: Test worker}}\n",
		memoryRoles,
	)
	main := filepath.Join(h.dir, "main")
	other := filepath.Join(h.dir, "other")
	linked := filepath.Join(h.dir, "linked")
	for _, dir := range []string{main, other} {
		require.NoError(t, os.Mkdir(dir, 0o700))
		memoryGit(t, dir, "init")
		memoryGit(
			t,
			dir,
			"-c",
			"user.name=Memory Test",
			"-c",
			"user.email=memory@example.test",
			"commit",
			"--allow-empty",
			"-m",
			"seed",
		)
	}
	const branch = "memory-topic"
	memoryGit(t, main, "worktree", "add", "-b", branch, linked, "HEAD")
	startMemoryDaemon(t, h)
	prior := launchMemoryChat(t, h, main, "prior")
	priorView := sendMemoryTurn(t, h, prior, "seed-main", "scopebeacon prior checkout")
	imported := scriptedHTTP[webapi.WebWorktree](t, h, http.MethodPost,
		memoryProjects+"/"+url.PathEscape(priorView.Task.Project.Key)+"/worktrees/import", http.StatusCreated,
		map[string]string{"path": linked})
	require.NotNil(t, imported.Branch)
	require.Equal(t, branch, *imported.Branch)
	const recentPrompt = "scopebeacon recent prior passage"
	recent := sendMemoryTurn(t, h, prior, "recent-main", recentPrompt)
	var since time.Time
	for _, row := range recent.Timeline {
		if row.Kind == "ordinary_posted" && row.Outgoing != nil && row.Outgoing.Text == recentPrompt {
			since = row.CreatedAt
			break
		}
	}
	require.False(t, since.IsZero())
	require.True(t, since.After(recent.Task.CreatedAt))
	scriptedHTTP[webapi.WebTaskLifecycleResult](t, h, http.MethodPost, memoryTasks+"/"+prior+"/archive", http.StatusOK,
		map[string]bool{"stop_active": false})
	stranger := launchMemoryChat(t, h, other, "other")
	otherView := sendMemoryTurn(t, h, stranger, "seed-other", "scopebeacon separate repo")
	require.NoError(t, os.WriteFile(filepath.Join(h.dir, "manual-compact"), nil, 0o600))
	const linkedQuery = "scopebeacon linked checkout"
	current := launchMemoryChat(t, h, linked, "current")
	sendMemoryTurn(t, h, current, "seed-linked", linkedQuery)
	mainClient := connectMemoryMCP(t, h, true)
	pollMemory(t, func() bool { return len(searchMemory(t, h, "scopebeacon", nil).Hits) == 4 })

	// Act by querying with default, current and all scopes. Assert root-project Git grouping and archive retention.
	defaultScope := string(callMemory(t, mainClient, memoryRecallTool, map[string]any{"query": "scopebeacon"}, false))
	require.Contains(t, defaultScope, "scopebeacon prior checkout")
	require.Contains(t, defaultScope, "scopebeacon linked checkout")
	require.NotContains(t, defaultScope, `"project"`)
	require.NotContains(t, defaultScope, "scopebeacon separate repo")
	raw := callMemory(t, mainClient, memoryRecallTool, map[string]any{
		"query": "scopebeacon", "since": since,
	}, false)
	var filtered struct {
		Hits []struct {
			Snippet string `json:"snippet"`
		} `json:"hits"`
	}
	require.NoError(t, json.Unmarshal(raw, &filtered))
	var recentFound bool
	for _, hit := range filtered.Hits {
		recentFound = recentFound || strings.Contains(hit.Snippet, recentPrompt)
		require.NotContains(t, hit.Snippet, "scopebeacon prior checkout")
	}
	require.True(t, recentFound)
	currentScope := string(
		callMemory(t, mainClient, memoryRecallTool, map[string]any{"query": "scopebeacon", "scope": "current"}, false),
	)
	require.Contains(t, currentScope, "scopebeacon linked checkout")
	require.NotContains(t, currentScope, "scopebeacon prior checkout")
	allScope := string(
		callMemory(t, mainClient, memoryRecallTool, map[string]any{"query": "scopebeacon", "scope": "all"}, false),
	)
	require.Contains(t, allScope, "scopebeacon separate repo")
	require.Contains(t, allScope, `"project"`)
	priorRef := memoryTarget(t, mainClient, "scopebeacon prior checkout")
	strangerRef := memoryTarget(t, mainClient, "scopebeacon separate repo")
	linkedRef := memoryTarget(t, mainClient, linkedQuery)

	// Act during a native turn, delegating outside the root's checkout and then launching a nested reviewer.
	beginHeldMemoryTurn(t, h, current)
	worker, workerID, workerGlobalID := startMemoryChild(
		t,
		h,
		mainClient,
		"managed",
		"worker",
		"rootowned current child scopebeacon",
	)
	firstOwner := registerMemoryCaller(t, worker, nil)
	const firstPrompt = "rootowned nested child scopebeacon"
	reviewer, firstID, _ := startMemoryChild(t, h, worker, firstOwner, "reviewer", firstPrompt)
	secondOwner := registerMemoryCaller(t, worker, nil)
	require.NotEqual(t, firstOwner, secondOwner)
	_, secondID, _ := startMemoryChild(t, h, worker, secondOwner, "reviewer", "second nested registration")
	require.Equal(t, firstID, secondID)
	for _, token := range []string{firstOwner, secondOwner} {
		callMemory(t, worker, "subagent_wait", map[string]any{
			"orchestrator_token": token, "session_ids": []string{firstID}, "timeout_seconds": 3,
		}, false)
	}
	auditor, _, _ := startMemoryChild(t, h, mainClient, "managed", "auditor", "rootowned all child")

	// Assert advertised schema narrowing and rejection of references borrowed from a broader grant.
	assertMemoryScope(t, worker, nil)
	assertMemoryScope(t, reviewer, []any{"current", "workspace"})
	assertMemoryScope(t, auditor, []any{"current", "workspace", "all"})
	callMemory(t, worker, memoryRecallTool, map[string]any{"query": "scopebeacon", "scope": []int{1}}, true)
	// Assert the registered tool accepts this spelling but the worker's grant denies the broader scope.
	callMemory(t, worker, memoryRecallTool, map[string]any{"query": "scopebeacon", "scope": "all"}, true)
	for _, denied := range []struct {
		client *mcp.ClientSession
		ref    string
	}{{worker, priorRef}, {reviewer, strangerRef}} {
		for _, tool := range []string{memoryGetTool, memoryScanTool, memorySketchTool} {
			args := map[string]any{"target_id": denied.ref}
			if tool == memoryScanTool {
				args["query"] = "scopebeacon"
			}
			callMemory(t, denied.client, tool, args, true)
		}
	}
	callMemory(t, auditor, memoryGetTool, map[string]any{"target_id": strangerRef}, false)

	// Act by revoking and restoring the auditor's grant without reconnecting.
	const (
		auditorAll  = "description: All auditor, memory_scope: all"
		auditorNone = "description: All auditor, memory_scope: none"
	)
	replaceMemoryConfig(t, h, auditorAll, auditorNone)
	scriptedHTTP[jsontext.Value](t, h, http.MethodPost, memoryReloadPath, http.StatusOK, nil)
	// Assert the next call uses the updated grant on the original connection.
	callMemory(t, auditor, memoryGetTool, map[string]any{"target_id": strangerRef}, true)
	replaceMemoryConfig(t, h, auditorNone, auditorAll)
	scriptedHTTP[jsontext.Value](t, h, http.MethodPost, memoryReloadPath, http.StatusOK, nil)
	callMemory(t, auditor, memoryGetTool, map[string]any{"target_id": strangerRef}, false)

	// Act by excluding the borrowed target's project after the opaque reference was distributed.
	otherProject := memoryProjects + "/" + url.PathEscape(otherView.Task.Project.Key)
	scriptedHTTP[webapi.WebProjectMemoryReceipt](t, h, http.MethodPut, otherProject+"/memory", http.StatusOK,
		map[string]bool{"excluded": true})
	// Assert even callers granted all cannot read an excluded reference, on the same connection.
	for _, client := range []*mcp.ClientSession{mainClient, auditor} {
		callMemory(t, client, memoryGetTool, map[string]any{"target_id": strangerRef}, true)
		callMemory(t, client, memoryScanTool, map[string]any{"target_id": strangerRef, "query": "scopebeacon"}, true)
		callMemory(t, client, memorySketchTool, map[string]any{"target_id": strangerRef}, true)
		callMemory(t, client, memoryRecallTool, map[string]any{"target_id": strangerRef, "query": "scopebeacon"}, true)
	}
	// Assert the colliding local ID is rejected and each opaque reference resolves the correct child.
	ambiguous := callMemory(t, worker, memoryGetTool, map[string]any{"target_id": firstID}, true)
	require.Contains(t, string(ambiguous), "Pass its mref_ target_id instead.")
	callMemory(t, worker, memoryRecallTool, map[string]any{"target_id": firstID, "query": "nested"}, true)
	// Act by waiting for a reviewer-filtered recall within the root to return both distinct child references.
	const secondPrompt = "second nested registration"
	type childRecall struct {
		Hits []struct {
			TargetID string `json:"target_id"`
			Subagent string `json:"subagent"`
			Snippet  string `json:"snippet"`
		} `json:"hits"`
	}
	refs := make(map[string]string)
	pollMemory(t, func() bool {
		nested := callMemory(
			t,
			worker,
			memoryRecallTool,
			map[string]any{"query": "nested", "target_id": linkedRef, "subagent": "reviewer"},
			false,
		)
		var children childRecall
		require.NoError(t, json.Unmarshal(nested, &children))
		clear(refs)
		for _, child := range children.Hits {
			require.Equal(t, "reviewer", child.Subagent)
			require.NotEmpty(t, child.TargetID)
			for _, prompt := range []string{firstPrompt, secondPrompt} {
				if strings.Contains(child.Snippet, prompt) {
					refs[prompt] = child.TargetID
				}
			}
		}
		_, hasFirst := refs[firstPrompt]
		_, hasSecond := refs[secondPrompt]
		return hasFirst && hasSecond && refs[firstPrompt] != refs[secondPrompt]
	})
	// Assert each prompt identifies its own subagent conversation and both references are readable.
	require.Contains(t, refs, firstPrompt)
	require.Contains(t, refs, secondPrompt)
	require.NotEqual(t, refs[firstPrompt], refs[secondPrompt])
	for prompt, ref := range refs {
		recovered := callMemory(t, worker, memoryGetTool, map[string]any{"target_id": ref}, false)
		require.Contains(t, string(recovered), prompt)

		// Act with the same query restricted to this child, allowing room for sibling hits if scope is wrong.
		targeted := callMemory(t, worker, memoryRecallTool, map[string]any{
			"query": "nested", "target_id": ref, "limit": 5,
		}, false)

		// Assert every hit belongs exclusively to this child, not its sibling or parent tree.
		var child childRecall
		require.NoError(t, json.Unmarshal(targeted, &child))
		require.NotEmpty(t, child.Hits)
		for _, hit := range child.Hits {
			require.Equal(t, ref, hit.TargetID)
		}
	}

	// Act with a valid scope from a caller that can specify it, and assert the two selectors conflict.
	callMemory(t, mainClient, memoryRecallTool, map[string]any{
		"query": "nested", "target_id": refs[firstPrompt], "scope": "current",
	}, true)

	// Assert settled descendants are searchable under the managed root, not their execution directory.
	pollMemory(t, func() bool {
		hits := searchMemory(t, h, "rootowned", nil).Hits
		var nestedFound bool
		for _, hit := range hits {
			if hit.SessionId == nil || !strings.Contains(hit.Snippet, "rootowned nested child") {
				continue
			}
			require.Equal(t, current, hit.TaskId)
			nestedFound = true
		}
		return nestedFound
	})
	finishHeldMemoryTurn(t, h, current)
	get := string(callMemory(t, mainClient, memoryGetTool, nil, false))
	require.Contains(t, get, `"subagent_target_id"`)
	// Act by finding the settled child-start marker with literal scan.
	scan := callMemory(t, mainClient, memoryScanTool, map[string]any{
		"query": "subagent_start\n" + workerID, "block_type": "tool_call",
	}, false)
	// Assert the marker exposes a child reference on the wire.
	var markers struct {
		Hits []struct {
			SubagentTargetID string `json:"subagent_target_id"`
		} `json:"hits"`
	}
	require.NoError(t, json.Unmarshal(scan, &markers))
	require.NotEmpty(t, markers.Hits)
	require.NotEmpty(t, markers.Hits[0].SubagentTargetID)
	get = string(callMemory(t, mainClient, memoryGetTool, map[string]any{"target_id": workerID, "tail": 1}, false))
	require.Contains(t, get, "rootowned current child")

	// Arrange an idle direct session stream and capture its initial reference.
	const sessionWatcher = "memory-reload-session"
	_, err := openRawSSE(t.Context(), h, wire.OpenRequest{
		Name: sessionWatcher,
		Request: wire.Request{
			Method:  http.MethodGet,
			Path:    "/api/v1/web/stream",
			Task:    "",
			Part:    "",
			Query:   url.Values{"session": {workerGlobalID}},
			Headers: map[string]string{"Accept": "text/event-stream"},
		},
	})
	require.NoError(t, err)
	initialRef := readSessionUpdatedRef(t, h, sessionWatcher)
	// Assert the marker and the durable child session use the same reference.
	require.NotNil(t, initialRef)
	require.Equal(t, *initialRef, markers.Hits[0].SubagentTargetID)
	assertMemoryRecallRootSelection(
		t,
		mainClient,
		linkedRef,
		branch,
		priorRef,
		[]string{*initialRef, refs[firstPrompt]},
	)

	// Act by disabling memory and reloading the configuration.
	replaceMemoryConfig(t, h, memoryOn, memoryOff)
	scriptedHTTP[jsontext.Value](t, h, http.MethodPost, memoryReloadPath, http.StatusOK, nil)
	// Assert the live session projection drops its reference.
	disabledRef := readSessionUpdatedRef(t, h, sessionWatcher)
	require.Nil(t, disabledRef)

	// Act by re-enabling memory and reloading the configuration.
	replaceMemoryConfig(t, h, memoryOff, memoryOn)
	scriptedHTTP[jsontext.Value](t, h, http.MethodPost, memoryReloadPath, http.StatusOK, nil)
	// Assert the live session projection restores the original reference.
	restoredRef := readSessionUpdatedRef(t, h, sessionWatcher)
	require.NotNil(t, restoredRef)
	require.Equal(t, *initialRef, *restoredRef)

	// Act by settling a subagent under a standalone registration in an included checkout.
	standalone := connectMemoryMCP(t, h, false)
	standaloneToken := registerMemoryCaller(t, standalone, map[string]any{"cwd": linked})
	outside, outsideID, outsideGlobalID := startMemoryChild(
		t,
		h,
		standalone,
		standaloneToken,
		"auditor",
		"standalonebeacon",
	)
	callMemory(t, standalone, "subagent_wait", map[string]any{
		"orchestrator_token": standaloneToken, "session_ids": []string{outsideID}, "timeout_seconds": 3,
	}, false)

	// Assert neither the standalone connection nor its child can access memory and global Exact omits it.
	callMemory(t, standalone, memorySessionsTool, nil, true)
	callMemory(t, outside, memorySessionsTool, nil, true)
	require.Empty(t, searchMemory(t, h, "standalonebeacon", url.Values{"exact": {"true"}}).Hits)
	detail := scriptedHTTP[webapi.SessionDetailResponse](
		t,
		h,
		http.MethodGet,
		"/api/v1/sessions/"+outsideGlobalID,
		http.StatusOK,
		nil,
	)
	require.Nil(t, detail.Session.MemoryRef)

	// Arrange new callers without reusing the completed compaction fixture's FIFO.
	require.NoError(t, os.Remove(filepath.Join(h.dir, "manual-compact")))
	subdir := filepath.Join(linked, "docs")
	require.NoError(t, os.Mkdir(subdir, 0o700))
	launchMemoryChat(t, h, subdir, "subdir")
	subdirClient := connectMemoryMCP(t, h, true)
	launchMemoryChat(t, h, main, "main-caller")
	checkoutClient := connectMemoryMCP(t, h, true)

	// Act and assert: both callers find the same persisted workspace turn, but only the main caller sees another worktree.
	assertMemoryWireProvenance(t, subdirClient, linkedRef, linkedQuery, branch, false)
	assertMemoryWireProvenance(t, checkoutClient, linkedRef, linkedQuery, branch, true)
	assertMemoryWireProvenance(t, subdirClient, priorRef, "scopebeacon prior checkout", "", false)
}

// assertMemoryRecallRootSelection contrasts selecting one root tree and excluding it from workspace recall.
func assertMemoryRecallRootSelection(
	t *testing.T, client *mcp.ClientSession, target, branch, prior string, children []string,
) {
	t.Helper()
	const (
		query       = "scopebeacon"
		workspace   = "workspace"
		branchKey   = "branch"
		worktreeKey = "other_worktree"
		projectKey  = "project"
		targetKey   = "target_id"
		snippetKey  = "snippet"
	)
	type recallPage struct {
		Hits []map[string]any `json:"hits"`
	}
	// Arrange the root and its expected matching descendants.
	remaining := map[string]bool{target: true}
	for _, child := range children {
		remaining[child] = true
	}

	// Act by selecting the managed root via its public reference.
	var selected recallPage
	raw := callMemory(t, client, memoryRecallTool, map[string]any{
		"query": query, targetKey: target, "limit": 10,
	}, false)
	require.NoError(t, json.Unmarshal(raw, &selected))

	// Assert the tree contains the root, direct worker and nested reviewer, with the root's checkout provenance.
	for _, hit := range selected.Hits {
		ref, ok := hit[targetKey].(string)
		require.True(t, ok, "recall hit lacks a target reference: %v", hit)
		require.Contains(t, remaining, ref)
		remaining[ref] = false
		require.Equal(t, branch, hit[branchKey])
		require.NotContains(t, hit, worktreeKey)
		require.NotContains(t, hit, projectKey)
	}
	for ref, missing := range remaining {
		require.False(t, missing, "missing recall hits for %s", ref)
	}

	// Act by excluding the caller's root and querying the same term across the workspace.
	var excluded recallPage
	raw = callMemory(t, client, memoryRecallTool, map[string]any{
		"query": query, "scope": workspace, "exclude_current": true,
	}, false)
	require.NoError(t, json.Unmarshal(raw, &excluded))

	// Assert only the archived chat's two passages remain, both from the main checkout, not a linked worktree.
	var snippets []string
	for _, hit := range excluded.Hits {
		require.Equal(t, prior, hit[targetKey])
		require.NotContains(t, hit, branchKey)
		require.NotContains(t, hit, worktreeKey)
		snippet, ok := hit[snippetKey].(string)
		require.True(t, ok, "recall hit lacks a snippet: %v", hit)
		snippets = append(snippets, snippet)
	}
	require.ElementsMatch(t, []string{"scopebeacon prior checkout", "scopebeacon recent prior passage"}, snippets)
}

// assertMemoryWireProvenance checks matching memory outputs without depending on list order.
func assertMemoryWireProvenance(
	t *testing.T, client *mcp.ClientSession, target, query, branch string, other bool,
) {
	t.Helper()
	check := func(fields map[string]any) {
		t.Helper()
		if branch == "" {
			require.NotContains(t, fields, "branch")
		} else {
			require.Equal(t, branch, fields["branch"])
		}
		if other {
			require.Equal(t, true, fields["other_worktree"])
		} else {
			require.NotContains(t, fields, "other_worktree")
		}
		require.NotContains(t, fields, "physical_cwd")
		require.NotContains(t, fields, "checkout_path")
	}
	for _, tool := range []struct {
		name string
		list string
		args map[string]any
	}{
		{name: memoryRecallTool, list: "hits", args: map[string]any{"query": query, "scope": "workspace"}},
		{name: memorySessionsTool, list: "sessions", args: map[string]any{"scope": "workspace"}},
		{name: memoryGetTool, list: "", args: map[string]any{"target_id": target}},
		{name: memorySketchTool, list: "", args: map[string]any{"target_id": target}},
	} {
		var fields map[string]any
		require.NoError(t, json.Unmarshal(callMemory(t, client, tool.name, tool.args, false), &fields))
		if tool.list == "" {
			check(fields)
			continue
		}
		var found bool
		for _, value := range fields[tool.list].([]any) {
			entry := value.(map[string]any)
			if entry["target_id"] == target {
				check(entry)
				found = true
			}
		}
		require.True(t, found, "%s did not return workspace target %s", tool.name, target)
	}
}

// registerMemoryCaller obtains a fresh public registration for the bound caller.
func registerMemoryCaller(t *testing.T, client *mcp.ClientSession, args map[string]any) string {
	t.Helper()
	var reply struct {
		Token string `json:"orchestrator_token"`
	}
	require.NoError(t, json.Unmarshal(callMemory(t, client, "init", args, false), &reply))
	require.NotEmpty(t, reply.Token)
	return reply.Token
}

// memoryGit runs Git only against a case-owned checkout.
func memoryGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	_, err := harness.GitOutput(t.Context(), dir, args...)
	require.NoError(t, err)
}

// memoryTarget discovers a usable opaque reference through recall, not from an internal identifier.
func memoryTarget(t *testing.T, client *mcp.ClientSession, query string) string {
	t.Helper()
	var result struct {
		Hits []struct {
			TargetID string `json:"target_id"`
		} `json:"hits"`
	}
	raw := callMemory(t, client, memoryRecallTool, map[string]any{"query": query, "scope": "all"}, false)
	require.NoError(t, json.Unmarshal(raw, &result))
	require.NotEmpty(t, result.Hits)
	return result.Hits[0].TargetID
}

// startMemoryChild returns a bound client and both the caller-local and global IDs.
func startMemoryChild(
	t *testing.T,
	h *runtimeCase,
	parent *mcp.ClientSession,
	token, role, prompt string,
) (*mcp.ClientSession, string, string) {
	t.Helper()
	gate, err := h.pi.Gate(t.Context(), struct {
		BeforeAck string `json:"before_ack"`
	}{BeforeAck: "control"})
	require.NoError(t, err)
	cwd := gate.(map[string]any)["cwd"].(string)
	raw := callMemory(t, parent, "subagent_start", map[string]any{
		"subagent": role, "orchestrator_token": token, "description": role, "cwd": cwd, "prompt": prompt,
	}, false)
	var reply struct {
		SessionID string `json:"session_id"`
	}
	require.NoError(t, json.Unmarshal(raw, &reply))
	require.NotEmpty(t, reply.SessionID)
	id, err := os.ReadFile(filepath.Join(cwd, "session-id"))
	require.NoError(t, err)
	child := mcptest.ConnectHTTP(t, h.daemon.Endpoint(), mcptest.HTTPBinding{
		Proof:     "",
		Delegated: string(id),
	})
	return child, reply.SessionID, string(id)
}

// assertMemoryScope inspects argument schema only, never tool descriptions or wording.
func assertMemoryScope(t *testing.T, client *mcp.ClientSession, values []any) {
	t.Helper()
	tools, err := client.ListTools(t.Context(), nil)
	require.NoError(t, err)
	for _, tool := range tools.Tools {
		if tool.Name == memoryRecallTool {
			schema := tool.InputSchema.(map[string]any)
			properties := schema["properties"].(map[string]any)
			const excludeCurrent = "exclude_current"
			if values == nil {
				require.NotContains(t, properties, "scope")
				require.NotContains(t, properties, excludeCurrent)
			} else {
				require.Equal(t, values, properties["scope"].(map[string]any)["enum"])
				require.Contains(t, properties, excludeCurrent)
				require.Equal(t, "boolean", properties[excludeCurrent].(map[string]any)["type"])
			}
			return
		}
	}
	t.Fatal("memory recall tool not advertised")
}

// readSessionUpdatedRef waits for the next session_updated SSE frame and returns its optional memory_ref.
func readSessionUpdatedRef(t *testing.T, h *runtimeCase, name string) *string {
	t.Helper()
	raw, err := h.streams.Read(t.Context(), wire.StreamRead{
		Name:            name,
		Count:           1,
		Event:           "session_updated",
		Match:           nil,
		AllowEOF:        false,
		AllowTruncation: false,
	})
	require.NoError(t, err)
	encoded, err := json.Marshal(raw)
	require.NoError(t, err)
	var decoded struct {
		Frames []struct {
			Data webapi.WebSessionDetail `json:"data"`
		} `json:"frames"`
	}
	require.NoError(t, json.Unmarshal(encoded, &decoded))
	require.Len(t, decoded.Frames, 1)
	return decoded.Frames[0].Data.MemoryRef
}
