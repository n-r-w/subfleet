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
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/tests/internal/harness"
)

// The lexical fixture distinguishes literal metacharacters, the opening line, and the editable title.
const (
	memoryRegexLiteral = "err[42]: foo.*bar"
	memoryOpening      = "🚀 first diagnostic"
	memoryOpeningQuery = "first diagnostic"
	memoryGetTool      = "memory_get"
	memoryScanTool     = "memory_scan"
	memorySessionsTool = "memory_sessions"
	memorySketchTool   = "memory_sketch"
	memoryOn           = "memory:\n  enabled: true\n"
	memoryOff          = "memory:\n  enabled: false\n"
)

// TestMemoryPreCompaction verifies lexical-only recall, paging within a turn, and literal self-scan after compaction.
func TestMemoryPreCompaction(t *testing.T) {
	t.Parallel()
	// Arrange long opening and closing turns with no configured outbound providers.
	h := newMemoryDaemon(t, "")
	require.NoError(t, os.WriteFile(filepath.Join(h.dir, "manual-compact"), nil, 0o600))
	startMemoryDaemon(t, h)
	task := launchMemoryChat(t, h, h.dir, "launch")
	// Place the literal across the preferred split near rune 1200 and keep the block above the chunk cap.
	opening := memoryOpening + " " + strings.Repeat("boundary prose ", 78) + memoryRegexLiteral +
		strings.Repeat(" tail", 110)
	sendMemoryTurn(t, h, task, "opening", opening)
	// Repeated scattered terms outrank the single exact phrase in a later passage.
	const question = "Разрешаешь установку зависимостей"
	middle := strings.Repeat("зависимостей установку разрешаешь ", 22) +
		strings.Repeat(" independent observation", 52) + " " + question + "?"
	sendMemoryTurn(t, h, task, "middle", middle)
	before := sendMemoryTurn(t, h, task, "closing", "Conclusion "+strings.Repeat("closing prose ", 100))
	awaitMemoryStatus(t, h, memoryReady)
	client := connectMemoryMCP(t, h, true)
	path := memoryTasks + "/" + task
	const editedTitle = "Retitled diagnostic record"
	scriptedHTTP[operator.WebReceipt](t, h, http.MethodPatch, path, http.StatusAccepted,
		operator.WebTitle{
			OperationId: "rename",
			Title:       editedTitle,
		})
	pollMemory(t, func() bool {
		view := scriptedHTTP[operator.WebTaskResponse](t, h, http.MethodGet, path, http.StatusOK, nil)
		return view.Task.Title == editedTitle
	})
	require.NotNil(t, before.Chat.Controls)
	require.True(t, before.Chat.Controls.CanCompact)

	// Act with a sketch budget too small for the final reply's last word.
	tinySketch := callMemory(t, client, memorySketchTool, map[string]any{"max_chars": 15}, false)
	// Assert the closing entry still carries the final reply's last source character.
	var tiny memorySketchPayload
	require.NoError(t, json.Unmarshal(tinySketch, &tiny))
	require.NotEmpty(t, tiny.Entries)
	closing := tiny.Entries[len(tiny.Entries)-1]
	require.Equal(t, tiny.TotalTurns, closing.Turn)
	require.Equal(t, memory.BlockAssistant, closing.BlockType)
	require.True(t, strings.HasSuffix(closing.Excerpt, "y"))

	// Act by using the native compaction route before asking each of the five memory tools for history.
	scriptedHTTP[operator.WebReceipt](t, h, http.MethodPost, path+"/compact", http.StatusAccepted,
		map[string]any{
			"operation_id": "compact", "epoch": before.Chat.Epoch,
			"capability_revision": before.Chat.Controls.CapabilityRevision,
		})
	pollMemory(t, func() bool {
		state := scriptedHTTP[map[string]any](
			t,
			h,
			http.MethodGet,
			"/api/v1/web/operations/compact",
			http.StatusOK,
			nil,
		)
		return state["disposition"] == "completed"
	})

	// Assert the scan finds the exact pre-compaction text, not a regex interpretation.
	scan := callMemory(t, client, memoryScanTool, map[string]any{"query": memoryRegexLiteral}, false)
	require.Contains(t, string(scan), memoryRegexLiteral)
	require.Contains(t, string(scan), `"total_matches":1`)
	require.Contains(t, string(scan), `"turn":1`)
	scan = callMemory(t, client, memoryScanTool, map[string]any{"query": "err4: fooZbar"}, false)
	require.Contains(t, string(scan), `"total_matches":0`)

	// Act by looking up the same passage in Global Search.
	hits := searchMemory(t, h, memoryRegexLiteral, url.Values{"exact": {"true"}}).Hits
	// Assert clipping is marked and the wire range highlights the match.
	require.Len(t, hits, 1)
	hit := hits[0]
	require.Equal(t, task, hit.TaskId)
	require.True(t, strings.HasPrefix(hit.Snippet, "…boundary prose "))
	require.True(t, strings.HasSuffix(hit.Snippet, " tail…"))
	require.Len(t, hit.MatchRanges, 1)
	rangeOnWire := hit.MatchRanges[0]
	units := utf16.Encode([]rune(hit.Snippet))
	require.LessOrEqual(t, rangeOnWire.End, len(units))
	require.Equal(t, memoryRegexLiteral, string(utf16.Decode(units[rangeOnWire.Start:rangeOnWire.End])))

	// Act with an exact query that the highest-scoring passage only matches by individual terms.
	questionHits := searchMemory(t, h, question, nil).Hits
	questionRecall := callMemory(t, client, memoryRecallTool, map[string]any{"query": question}, false)

	// Assert each surface quotes the question rather than the scattered terms.
	require.NotEmpty(t, questionHits)
	require.Contains(t, questionHits[0].Snippet, question)
	require.Contains(t, string(questionRecall), question)

	// Act with a case variant longer than the overlap, spanning both indexed passages.
	phrase := strings.Repeat("boundary prose ", 13) + memoryRegexLiteral
	query := strings.ToUpper(phrase)
	ranked := searchMemory(t, h, query, nil)
	rawRecall := callMemory(t, client, memoryRecallTool, map[string]any{"query": query}, false)

	// Assert both ranked searches show the original literal and Workbench highlights it in full.
	var result providerRecallPayload
	require.NoError(t, json.Unmarshal(rawRecall, &result))
	require.NotEmpty(t, result.Hits)
	assert.Contains(t, result.Hits[0].Snippet, phrase)
	require.NotEmpty(t, ranked.Hits)
	rankedHit := ranked.Hits[0]
	assert.Contains(t, rankedHit.Snippet, phrase)
	require.Len(t, rankedHit.MatchRanges, 1)
	span := rankedHit.MatchRanges[0]
	require.Equal(t, phrase, string(utf16.Decode(utf16.Encode([]rune(rankedHit.Snippet))[span.Start:span.End])))

	// Assert Get continues inside the first turn and reassembles its complete original prompt.
	var replay strings.Builder
	var totalTurns int
	args := map[string]any{"from": 1, "to": 1, "max_chars": 600}
	for range 6 {
		raw := callMemory(t, client, memoryGetTool, args, false)
		var page struct {
			NextCursor string `json:"next_cursor"`
			// TotalTurns counts all readable turns independently of the page.
			TotalTurns int `json:"total_turns"`
			Turns      []struct {
				Turn   int64 `json:"turn"`
				Blocks []struct {
					BlockType string `json:"block_type"`
					Text      string `json:"text"`
				} `json:"blocks"`
			} `json:"turns"`
		}
		require.NoError(t, json.Unmarshal(raw, &page))
		require.Len(t, page.Turns, 1)
		require.EqualValues(t, 1, page.Turns[0].Turn)
		totalTurns = page.TotalTurns
		for _, block := range page.Turns[0].Blocks {
			if block.BlockType == "user" {
				replay.WriteString(block.Text)
			}
		}
		if page.NextCursor == "" {
			break
		}
		args = map[string]any{"cursor": page.NextCursor, "max_chars": 600}
	}
	require.Equal(t, opening, replay.String())
	require.Contains(t, args, "cursor")

	// Arrange date-only bounds from the durable listing's timestamp, independent of the test clock.
	sessions := callMemory(t, client, memorySessionsTool, nil, false)
	var listing struct {
		Sessions []struct {
			Title     string    `json:"title"`
			UpdatedAt time.Time `json:"updated_at"`
		} `json:"sessions"`
	}
	require.NoError(t, json.Unmarshal(sessions, &listing))
	require.Len(t, listing.Sessions, 1)
	require.Equal(t, editedTitle, listing.Sessions[0].Title)
	day := listing.Sessions[0].UpdatedAt.UTC().Format(time.DateOnly)

	// Act by using a single date as both bounds for the current conversation listing.
	dated := callMemory(t, client, memorySessionsTool, map[string]any{"since": day, "until": day}, false)
	// Assert the date includes activity throughout that UTC day.
	require.Contains(t, string(dated), editedTitle)

	// Act with malformed date, invalid range and blank query inputs.
	const badDate = "private-not-a-date"
	bad := callMemory(t, client, memoryRecallTool, map[string]any{"query": memoryOpeningQuery, "until": badDate}, true)
	inverted := callMemory(
		t,
		client,
		memorySessionsTool,
		map[string]any{"since": "2030-01-02", "until": "2030-01-01"},
		true,
	)
	rangeErr := callMemory(t, client, memoryGetTool, map[string]any{"from": 2, "to": 1}, true)
	blank := callMemory(t, client, memoryScanTool, map[string]any{"query": "   "}, true)
	// Assert each error is actionable without exposing the caller's value or protocol operations.
	require.Contains(t, string(bad), "Invalid date format; use YYYY-MM-DD or RFC 3339.")
	require.NotContains(t, string(bad), badDate)
	require.Contains(t, string(inverted), "until must not be earlier than since.")
	require.Contains(t, string(rangeErr), "to must be greater than or equal to from.")
	require.Contains(t, string(blank), "query must not be blank.")

	// Act by sketching and recalling the original conversation after compaction.
	const sketchBudget = 400
	sketch := callMemory(t, client, memorySketchTool, map[string]any{"max_chars": sketchBudget}, false)
	recall := callMemory(t, client, memoryRecallTool, map[string]any{"query": memoryOpeningQuery}, false)

	// Assert the opening excerpt preserves the long prompt and its reply within one budget.
	require.Contains(t, string(sketch), memoryOpening)
	require.Contains(t, string(sketch), "ordinary reply")
	assertPreCompactionSketch(t, sketch, totalTurns, sketchBudget)
	require.Contains(t, string(recall), memoryOpeningQuery)
}

// memorySketchPayload decodes the public overview fields checked by the history scenario.
type memorySketchPayload struct {
	// TotalTurns counts the same history as memory_get.
	TotalTurns int `json:"total_turns"`
	// Entries contain the chronological conversation excerpts.
	Entries []struct {
		// Turn is the one-based ordinal in the history.
		Turn int `json:"turn"`
		// BlockType identifies the representative block.
		BlockType memory.BlockKind `json:"block_type"`
		// Excerpt is the budgeted turn text.
		Excerpt string `json:"excerpt"`
	} `json:"entries"`
}

// assertPreCompactionSketch checks that the public overview balances the opening and preserves Get's numbering.
func assertPreCompactionSketch(t *testing.T, raw jsontext.Value, totalTurns, budget int) {
	t.Helper()
	var sketch memorySketchPayload
	require.NoError(t, json.Unmarshal(raw, &sketch))
	require.Positive(t, totalTurns)
	require.Equal(t, totalTurns, sketch.TotalTurns)
	require.NotEmpty(t, sketch.Entries)
	require.Equal(t, 1, sketch.Entries[0].Turn)
	require.Contains(t, sketch.Entries[0].Excerpt, memoryOpening)
	require.Contains(t, sketch.Entries[0].Excerpt, "ordinary reply")
	var previous, runes int
	for _, entry := range sketch.Entries {
		require.True(t, entry.BlockType.IsProse())
		require.Greater(t, entry.Turn, previous)
		require.LessOrEqual(t, entry.Turn, totalTurns)
		previous = entry.Turn
		runes += utf8.RuneCountInString(entry.Excerpt)
	}
	require.LessOrEqual(t, runes, budget)
}

// TestMemoryFindAndProjectPolicy checks local Find independently of the global index and caller tool discovery.
func TestMemoryFindAndProjectPolicy(t *testing.T) {
	t.Parallel()
	for _, git := range []bool{false, true} {
		name := "directory"
		if git {
			name = "git"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Arrange a real non-Git or Git project and a managed chat with an older searchable entry.
			h := newMemoryDaemon(t, memoryOn)
			if git {
				_, err := harness.GitOutput(t.Context(), h.dir, "init")
				require.NoError(t, err)
			}
			startMemoryDaemon(t, h)
			task := launchMemoryChat(t, h, h.dir, "launch")
			sendMemoryTurn(t, h, task, "opening", memoryOpening)
			view := sendMemoryTurn(t, h, task, "latest", "a later turn")
			key := view.Task.Project.Key
			projectPath := memoryProjects + "/" + url.PathEscape(key)
			client := connectMemoryMCP(t, h, true)
			awaitMemoryStatus(t, h, memoryReady)
			// Assert the Operator reference reads settled turns through MCP.
			require.NotNil(t, view.Task.MemoryRef)
			read := callMemory(
				t,
				client,
				memoryGetTool,
				map[string]any{"target_id": *view.Task.MemoryRef, "from": 1, "to": 1},
				false,
			)
			require.Contains(t, string(read), memoryOpeningQuery)
			tools, err := client.ListTools(t.Context(), nil)
			require.NoError(t, err)
			count := 0
			for _, tool := range tools.Tools {
				if strings.HasPrefix(tool.Name, "memory_") {
					count++
				}
			}
			require.Equal(t, 5, count)

			// Act by finding the old entry in an active chat.
			query := url.Values{"task_id": {task}, "q": {memoryOpeningQuery}}
			findPath := memoryFindPath + "?" + query.Encode()
			found := scriptedHTTP[webapi.WebConversationFindResponse](
				t,
				h,
				http.MethodGet,
				findPath,
				http.StatusOK,
				nil,
			)
			require.Equal(t, 1, found.TotalEntries)
			require.Len(t, found.Matches, 1)
			require.Equal(t, []webapi.WebMemoryMatchRange{{Start: 3, End: 19}}, found.Matches[0].MatchRanges)

			// Act by excluding the project while deliberately retaining the authenticated connection.
			before := scriptedHTTP[[]webapi.WebProject](t, h, http.MethodGet, memoryProjects, http.StatusOK, nil)
			require.Len(t, before, 1)
			receipt := scriptedHTTP[webapi.WebProjectMemoryReceipt](t, h, http.MethodPut, projectPath+"/memory",
				http.StatusOK, map[string]bool{"excluded": true})
			require.True(t, receipt.Excluded)

			// Assert every public readback agrees and derived global search and tools stop exposing it.
			listed := scriptedHTTP[[]webapi.WebProject](t, h, http.MethodGet, memoryProjects, http.StatusOK, nil)
			require.Len(t, listed, 1)
			require.Equal(t, key, listed[0].Key)
			require.Equal(t, git, listed[0].IsGit)
			require.True(t, listed[0].MemoryExcluded)
			current := scriptedHTTP[operator.WebTaskResponse](
				t,
				h,
				http.MethodGet,
				memoryTasks+"/"+task,
				http.StatusOK,
				nil,
			)
			require.True(t, current.Task.Project.MemoryExcluded)
			require.Nil(t, current.Task.MemoryRef)
			summary := scriptedHTTP[webapi.WebProjectSummary](
				t,
				h,
				http.MethodGet,
				projectPath+"/summary",
				http.StatusOK,
				nil,
			)
			require.True(t, summary.Project.MemoryExcluded)
			require.Equal(t, before[0].Explicit, listed[0].Explicit)
			status := scriptedHTTP[webapi.WebMemoryStatusResponse](t, h, http.MethodGet,
				memoryStatusPath+"?"+url.Values{"project_key": {key}}.Encode(), http.StatusOK, nil)
			require.NotNil(t, status.Project)
			require.Zero(t, status.Project.ChunksCount)
			out := searchMemory(t, h, memoryOpeningQuery, nil)
			require.Empty(t, out.Hits)
			require.True(t, out.ExcludedProjectsOmitted)
			tools, err = client.ListTools(t.Context(), nil)
			require.NoError(t, err)
			for _, tool := range tools.Tools {
				require.False(t, strings.HasPrefix(tool.Name, "memory_"))
			}
			callMemory(t, client, memorySessionsTool, nil, true)
			callMemory(t, client, memoryRecallTool, map[string]any{"query": 23}, true)
			// Assert exclusion also denies a valid recall invocation on the same connection.
			callMemory(t, client, memoryRecallTool, map[string]any{"query": memoryOpeningQuery}, true)
			require.Equal(
				t,
				found,
				scriptedHTTP[webapi.WebConversationFindResponse](t, h, http.MethodGet, findPath, http.StatusOK, nil),
			)

			// Act by disabling the global service. Assert Find still returns identical cursors and ranges.
			replaceMemoryConfig(t, h, memoryOn, memoryOff)
			scriptedHTTP[jsontext.Value](t, h, http.MethodPost, memoryReloadPath, http.StatusOK, nil)
			require.Equal(
				t,
				found,
				scriptedHTTP[webapi.WebConversationFindResponse](t, h, http.MethodGet, findPath, http.StatusOK, nil),
			)

			// Act by re-enabling both policies. Assert durable history is backfilled without any new chat turn.
			receipt = scriptedHTTP[webapi.WebProjectMemoryReceipt](t, h, http.MethodPut, projectPath+"/memory",
				http.StatusOK, map[string]bool{"excluded": false})
			require.False(t, receipt.Excluded)
			// Assert global disablement alone hides an otherwise eligible reference.
			disabled := scriptedHTTP[operator.WebTaskResponse](
				t,
				h,
				http.MethodGet,
				memoryTasks+"/"+task,
				http.StatusOK,
				nil,
			)
			require.Nil(t, disabled.Task.MemoryRef)
			replaceMemoryConfig(t, h, memoryOff, memoryOn)
			scriptedHTTP[jsontext.Value](t, h, http.MethodPost, memoryReloadPath, http.StatusOK, nil)
			awaitMemoryStatus(t, h, memoryReady)
			hits := searchMemory(t, h, memoryOpeningQuery, nil).Hits
			require.NotEmpty(t, hits)
			require.Equal(t, *view.Task.MemoryRef, hits[0].MemoryRef)
		})
	}
}

// TestMemoryFindReadableToolArguments verifies durable Find and settled indexing use the same readable marker.
func TestMemoryFindReadableToolArguments(t *testing.T) {
	t.Parallel()
	// Arrange a real daemon with a peer that emits a tool and holds the turn open.
	h := newMemoryDaemon(t, memoryOn)
	require.NoError(t, os.WriteFile(filepath.Join(h.dir, "manual-compact"), nil, 0o600))
	startMemoryDaemon(t, h)
	task := launchMemoryChat(t, h, h.dir, "launch-readable")
	beginHeldMemoryTurn(t, h, task)
	const selector = "selector: catalogneedle"
	find := func(query string) webapi.WebConversationFindResponse {
		params := url.Values{"task_id": {task}, "q": {query}}
		return scriptedHTTP[webapi.WebConversationFindResponse](t, h, http.MethodGet,
			memoryFindPath+"?"+params.Encode(), http.StatusOK, nil)
	}

	// Act by searching the durable transcript before settlement.
	found := find(selector)

	// Assert argument labels, newlines and empty values are searchable and the secret is not.
	require.Equal(t, 1, found.TotalEntries)
	require.Len(t, found.Matches, 1)
	entry := found.Matches[0]
	require.Equal(t, webapi.WebMemoryBlockKind(memory.BlockToolCall), entry.BlockKind)
	require.Contains(
		t,
		entry.Snippet,
		"arg: \"\"\nquery: first line\nsecond line\nsecret: [protocol field omitted]\n"+selector,
	)
	require.Empty(t, find("sfo_test_canary").Matches)
	for _, query := range []string{`arg: ""`, "query: first line\nsecond line"} {
		match := find(query)
		require.Len(t, match.Matches, 1)
		require.Equal(t, entry.AnchorCursor, match.Matches[0].AnchorCursor)
		require.NotEmpty(t, match.Matches[0].MatchRanges)
	}

	// Act by settling the turn and waiting for the global index to publish its tool hit.
	finishHeldMemoryTurn(t, h, task)
	filters := url.Values{"block_kind": {"tool_call"}}
	var indexed []webapi.WebMemorySearchHit
	pollMemory(t, func() bool {
		indexed = searchMemory(t, h, selector, filters).Hits
		return len(indexed) > 0
	})

	// Assert indexed text and navigation coordinates agree with direct Find.
	require.Len(t, indexed, 1)
	require.Equal(t, entry.AnchorCursor, indexed[0].AnchorCursor)
	require.Equal(t, entry.Snippet, indexed[0].Snippet)
	require.Equal(t, entry.MatchRanges, indexed[0].MatchRanges)

	// Act by excluding the project and assert Find still reads the original durable history.
	view := scriptedHTTP[operator.WebTaskResponse](t, h, http.MethodGet, memoryTasks+"/"+task, http.StatusOK, nil)
	project := memoryProjects + "/" + url.PathEscape(view.Task.Project.Key) + "/memory"
	scriptedHTTP[webapi.WebProjectMemoryReceipt](
		t,
		h,
		http.MethodPut,
		project,
		http.StatusOK,
		map[string]bool{"excluded": true},
	)
	require.Equal(t, found, find(selector))

	// Act by disabling memory while making the project eligible again. Assert Find is still independent.
	replaceMemoryConfig(t, h, memoryOn, memoryOff)
	scriptedHTTP[jsontext.Value](t, h, http.MethodPost, memoryReloadPath, http.StatusOK, nil)
	scriptedHTTP[webapi.WebProjectMemoryReceipt](
		t,
		h,
		http.MethodPut,
		project,
		http.StatusOK,
		map[string]bool{"excluded": false},
	)
	require.Equal(t, found, find(selector))
}

// TestMemoryArchiveDeletion verifies an exact unloaded archived cursor and the three permanent delete routes.
//
//nolint:paralleltest,tparallel // Emptying the shared daemon's archive must not race the other deletion routes.
func TestMemoryArchiveDeletion(t *testing.T) {
	t.Parallel()
	// Arrange one observer outside the projects under deletion. Run the destructive archive-wide operation serially.
	h := newMemoryDaemon(t, "")
	startMemoryDaemon(t, h)
	observerDir := filepath.Join(h.dir, "observer")
	require.NoError(t, os.Mkdir(observerDir, 0o700))
	launchMemoryChat(t, h, observerDir, "observer")
	observer := connectMemoryMCP(t, h, true)
	require.NoError(t, os.WriteFile(filepath.Join(h.dir, "manual-compact"), nil, 0o600))
	for _, route := range []string{"task", "project", "archive"} {
		t.Run(route, func(t *testing.T) {
			// Arrange a settled managed chat whose first match is absent from the latest one-entry window.
			cwd := filepath.Join(h.dir, route)
			require.NoError(t, os.Mkdir(cwd, 0o700))
			task := launchMemoryChat(t, h, cwd, "launch-"+route)
			path := memoryTasks + "/" + task
			sendMemoryTurn(t, h, task, "opening-"+route, memoryDecision)
			beginHeldMemoryTurn(t, h, task)
			parent := connectMemoryMCP(t, h, true)
			const childMarker = "archivedchildbeacon"
			_, child, _ := startMemoryChild(t, h, parent, "managed", "worker", childMarker)
			callMemory(t, parent, "subagent_wait", map[string]any{
				"orchestrator_token": "managed", "session_ids": []string{child}, "timeout_seconds": 3,
			}, false)
			finishHeldMemoryTurn(t, h, task)
			view := scriptedHTTP[operator.WebTaskResponse](t, h, http.MethodGet, path, http.StatusOK, nil)
			var childAddress string
			pollMemory(t, func() bool {
				for _, hit := range searchMemory(t, h, childMarker, nil).Hits {
					if hit.SessionId != nil {
						childAddress = *hit.SessionId
						return true
					}
				}
				return false
			})
			childRef := memoryTarget(t, observer, childMarker)
			require.Contains(
				t,
				string(callMemory(t, observer, memoryGetTool, map[string]any{"target_id": childRef}, false)),
				childMarker,
			)
			search := searchMemory(t, h, memoryLiteral, nil)
			require.Len(t, search.Hits, 1)
			cursor := search.Hits[0].AnchorCursor

			// Act by archiving; assert search retains the hit and the exact cursor is addressable.
			scriptedHTTP[webapi.WebTaskLifecycleResult](t, h, http.MethodPost, path+"/archive", http.StatusOK,
				map[string]bool{"stop_active": false})
			archived := searchMemory(t, h, memoryLiteral, nil)
			require.Len(t, archived.Hits, 1)
			require.True(t, archived.Hits[0].Archived)
			require.Equal(t, cursor, archived.Hits[0].AnchorCursor)
			archivedChild := callMemory(
				t,
				observer,
				memoryRecallTool,
				map[string]any{"query": childMarker, "scope": "all"},
				false,
			)
			require.Contains(t, string(archivedChild), childRef)
			require.Empty(t, searchMemory(t, h, memoryLiteral, url.Values{"include_archived": {"false"}}).Hits)
			latest := scriptedHTTP[operator.WebTaskResponse](t, h, http.MethodGet, path+"?limit=1", http.StatusOK, nil)
			require.NotEqual(t, cursor, latest.Timeline[0].Cursor)
			landed := scriptedHTTP[operator.WebTaskResponse](t, h, http.MethodGet,
				path+"?limit=1&around_cursor="+strconv.FormatInt(cursor, 10), http.StatusOK, nil)
			require.True(t, slices.ContainsFunc(landed.Timeline, func(row operator.WebTaskActivity) bool {
				return row.Cursor == cursor && row.Chat != nil && row.Chat.Text != nil &&
					*row.Chat.Text == memoryDecision
			}))
			scriptedHTTP[jsontext.Value](t, h, http.MethodGet,
				path+"?around_cursor="+strconv.FormatInt(view.Cursor+1000, 10), http.StatusNotFound, nil)

			// Act by restoring then re-archiving, ensuring retention is not coupled to one archive transition.
			scriptedHTTP[webapi.WebTaskLifecycleResult](t, h, http.MethodPost, path+"/restore", http.StatusOK, nil)
			restored := searchMemory(t, h, memoryLiteral, nil)
			require.Len(t, restored.Hits, 1)
			require.False(t, restored.Hits[0].Archived)
			scriptedHTTP[webapi.WebTaskLifecycleResult](t, h, http.MethodPost, path+"/archive", http.StatusOK,
				map[string]bool{"stop_active": false})

			// Act by deleting at the chosen public boundary. Assert both history and global hits disappear.
			deletePath := path
			switch route {
			case "project":
				deletePath = memoryProjects + "/" + url.PathEscape(view.Task.Project.Key)
			case "archive":
				deletePath = "/api/v1/web/archive"
			}
			deleted := scriptedHTTP[webapi.WebTaskDeleteResult](t, h, http.MethodDelete, deletePath, http.StatusOK, nil)
			require.Equal(t, []string{task}, deleted.DeletedIds)
			require.Empty(t, searchMemory(t, h, memoryLiteral, nil).Hits)
			require.Empty(t, searchMemory(t, h, childMarker, nil).Hits)
			purged := callMemory(
				t,
				observer,
				memoryRecallTool,
				map[string]any{"query": childMarker, "scope": "all"},
				false,
			)
			require.NotContains(t, string(purged), childMarker)
			callMemory(t, observer, memoryGetTool, map[string]any{"target_id": childRef}, true)
			scriptedHTTP[jsontext.Value](
				t,
				h,
				http.MethodGet,
				"/api/v1/sessions/"+childAddress,
				http.StatusNotFound,
				nil,
			)
			scriptedHTTP[jsontext.Value](t, h, http.MethodGet, path, http.StatusNotFound, nil)
			// The archived peer has closed its FIFO; the next chat creates its own gate at this path.
			require.NoError(t, os.Remove(filepath.Join(h.dir, "finish")))
		})
	}
}
