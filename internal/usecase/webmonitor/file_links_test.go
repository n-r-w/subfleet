//go:build !integration

package webmonitor

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	webcontroller "github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/pkg/projection/transcript"
	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
)

func sessionOrigin(id string) webcontroller.FileOrigin {
	return webcontroller.FileOrigin{
		Kind: webcontroller.FileOriginSession,
		ID:   id,
	}
}

func fileEntry(kind transcript.EntryKind, body string, args []transcript.ToolArgument) transcript.Entry {
	return transcript.Entry{
		NestedTools:    nil,
		ToolBackground: false,
		Index:          0,
		Kind:           kind,
		Hidden:         false,
		TurnNumber:     1,
		CreatedAt:      time.Time{},
		CompletedAt:    mo.None[time.Time](),
		Settlement:     "",
		EventKind:      "",
		Outcome:        "",
		ToolName:       "",
		ToolServer:     "",
		WorkflowCall:   mo.None[subfleetmcp.WorkflowCall](),
		ToolState:      "",
		Text:           body,
		Detail:         "",
		Subject:        "",
		SoleResult:     false,
		Result:         "",
		ToolArgs:       args,
		Workflow:       mo.None[workflow.Event](),
		Subagent:       mo.None[transcript.SubagentCall](),
		Status:         transcript.StatusSuccess,
	}
}

// TestAnswerLinks preserves local links, images and literal code spans without scanning labels or code blocks.
func TestAnswerLinks(t *testing.T) {
	t.Parallel()
	// Arrange GFM links, duplicate destinations, unsafe schemes, and code.
	grants := NewMockFileGrantIssuer(gomock.NewController(t))
	entry := fileEntry(transcript.Answer, `[x](foo\(1\)&amp;x.go#L10C1-L20C5) [r](README.md:4:2) [s](/a%20b:5-8)
<file://localhost/tmp/a%20b#l7-9> [r](README.md:4:2) [denied](/private)
[p](50%_report.md) [doc](../notes#intro)
[p](//host/path) [bad](file://remote/etc/passwd) [mail](mailto:a) [label.md](https://a) [f](#here)
![img.md]( /tmp/a820.png) ![relative](assets/x.png) <img src="local.png"> ![remote](https://example.com/a.png)
<a href="https://example.com">README.md</a> <a href="https://example.com"><code>hidden.md</code></a>
<a href="https://example.com">`+"`also-hidden.go`"+`</a> after.go README.md
`+"\n`[no](code)`\n\n```\n[f](fake)\n```\n\n    [code](ignored)", nil)
	for _, path := range []string{
		"/cwd/foo(1)&x.go", "/cwd/README.md", "/a b", "/tmp/a b", "/cwd/50%_report.md", "/notes",
		"/tmp/a820.png", "/cwd/assets/x.png", "/cwd/local.png", "/cwd/after.go", "/cwd/README.md", "/cwd/[no](code)",
	} {
		grants.EXPECT().IssueGrant(sessionOrigin("s"), path).Return("token")
	}
	grants.EXPECT().IssueGrant(sessionOrigin("s"), "/private").Return("")
	// Act through the same mapper used for snapshots and patches.
	got := New(
		nil,
		nil,
		nil,
		grants,
		"",
		mo.None[string](),
		nil,
		nil,
		nil,
		nil,
		nil,
	).mapTranscriptEntry(&entry, "s", "/cwd")
	// Assert locator parsing never changes copyable Markdown.
	require.Equal(t, entry.Text, got.Text)
	require.Equal(t, []webcontroller.TranscriptFileLink{
		{RawTarget: "foo(1)&x.go#L10C1-L20C5", Token: "token", LineStart: mo.Some(10), LineEnd: mo.Some(20)},
		{RawTarget: "README.md:4:2", Token: "token", LineStart: mo.Some(4), LineEnd: mo.None[int]()},
		{RawTarget: "/a%20b:5-8", Token: "token", LineStart: mo.Some(5), LineEnd: mo.Some(8)},
		{RawTarget: "file://localhost/tmp/a%20b#l7-9", Token: "token", LineStart: mo.Some(7), LineEnd: mo.Some(9)},
		{RawTarget: "50%_report.md", Token: "token", LineStart: mo.None[int](), LineEnd: mo.None[int]()},
		{RawTarget: "../notes#intro", Token: "token", LineStart: mo.None[int](), LineEnd: mo.None[int]()},
		{RawTarget: "/tmp/a820.png", Token: "token", LineStart: mo.None[int](), LineEnd: mo.None[int]()},
		{RawTarget: "assets/x.png", Token: "token", LineStart: mo.None[int](), LineEnd: mo.None[int]()},
		{RawTarget: "local.png", Token: "token", LineStart: mo.None[int](), LineEnd: mo.None[int]()},
		{RawTarget: "after.go", Token: "token", LineStart: mo.None[int](), LineEnd: mo.None[int]()},
		{RawTarget: "README.md", Token: "token", LineStart: mo.None[int](), LineEnd: mo.None[int]()},
		{RawTarget: "[no](code)", Token: "token", LineStart: mo.None[int](), LineEnd: mo.None[int]()},
	}, got.FileLinks)
}

// TestPlainFileLinks checks the same prose and inline path boundaries in prompts and answers.
func TestPlainFileLinks(t *testing.T) {
	t.Parallel()
	for _, kind := range []transcript.EntryKind{transcript.Prompt, transcript.Answer} {
		t.Run(string(kind), func(t *testing.T) {
			t.Parallel()
			// Arrange raw paths, locators, a delimited dotfile, and ineligible bare lookalikes.
			body := "See `AGENTS.md`\u00a0.golangci.yml (Makefile), Dockerfile; [id]/page.tsx foo(1).go " +
				"`/tmp/50%_report.md` reports/a%20b.md file:///tmp/a%20b.md#L10 /tmp/myscript:42 " +
				"`web/styles.css:10-20` /src/main.go#L10-L20 `internal/service.go:142:3` denied.md\n" +
				"/home/user/repo github.com/n-r-w/subfleet/README.md example.dev/a.go v1.8.5 0.1.0 " +
				"127.0.0.1:7337 foo/bar FRQ.01 .md `.pdf` *.md config/agents/*.md docs/.../prd.md " +
				"https://example.com/a.md profile:///tmp/a.md //host/a.md #readme.md mailto:test.md " +
				strings.Repeat("x", 4096) + ".go\n\n```go\nignored.go\n```\n\n    indented.go\n"
			entry := fileEntry(kind, body, nil)
			grants := NewMockFileGrantIssuer(gomock.NewController(t))
			want := []struct {
				raw, path  string
				start, end int
			}{
				{"AGENTS.md", "/cwd/AGENTS.md", 0, 0},
				{".golangci.yml", "/cwd/.golangci.yml", 0, 0},
				{"Makefile", "/cwd/Makefile", 0, 0},
				{"Dockerfile", "/cwd/Dockerfile", 0, 0},
				{"[id]/page.tsx", "/cwd/[id]/page.tsx", 0, 0},
				{"foo(1).go", "/cwd/foo(1).go", 0, 0},
				{"/tmp/50%_report.md", "/tmp/50%_report.md", 0, 0},
				{"reports/a%20b.md", "/cwd/reports/a%20b.md", 0, 0},
				{"file:///tmp/a%20b.md#L10", "/tmp/a b.md", 10, 0},
				{"/tmp/myscript:42", "/tmp/myscript", 42, 0},
				{"web/styles.css:10-20", "/cwd/web/styles.css", 10, 20},
				{"/src/main.go#L10-L20", "/src/main.go", 10, 20},
				{"internal/service.go:142:3", "/cwd/internal/service.go", 142, 0},
				{".pdf", "/cwd/.pdf", 0, 0},
			}
			for _, ref := range want {
				grants.EXPECT().IssueGrant(sessionOrigin("s"), ref.path).Return(ref.path)
			}
			grants.EXPECT().IssueGrant(sessionOrigin("s"), "/cwd/denied.md").Return("")
			// Act through the snapshot and live patch mapper.
			got := New(
				nil,
				nil,
				nil,
				grants,
				"",
				mo.None[string](),
				nil,
				nil,
				nil,
				nil,
				nil,
			).mapTranscriptEntry(&entry, "s", "/cwd")
			// Assert original tokens, resolved paths and ranges stay paired in encounter order.
			require.Equal(t, body, got.Text)
			require.Len(t, got.FileLinks, len(want))
			for i, ref := range want {
				require.Equal(t, webcontroller.TranscriptFileLink{
					RawTarget: ref.raw,
					Token:     ref.path,
					LineStart: mo.EmptyableToOption(ref.start),
					LineEnd:   mo.EmptyableToOption(ref.end),
				}, got.FileLinks[i])
			}
		})
	}
}

// TestPromptLinks ignores longer schemes and punctuation outside explicit URLs.
func TestPromptLinks(t *testing.T) {
	t.Parallel()
	// Arrange repeated references and a bare path.
	grants := NewMockFileGrantIssuer(gomock.NewController(t))
	grants.EXPECT().IssueGrant(sessionOrigin("s"), "/a b").Return("one")
	grants.EXPECT().IssueGrant(sessionOrigin("s"), "/z").Return("two")
	grants.EXPECT().IssueGrant(sessionOrigin("s"), "/tmp/x.txt").Return("short")
	grants.EXPECT().IssueGrant(sessionOrigin("s"), "/tmp/x.txt.old").Return("long")
	grants.EXPECT().IssueGrant(sessionOrigin("s"), "/tmp/a.md").Return("wrapped")
	entry := fileEntry(
		transcript.Prompt,
		"foo /foo (file:///a%20b#L10-L14), file:///a%20b#L10-L14; FILE:///z:8.!?: "+
			"profile:///tmp/readme.md file:///tmp/x.txt\u00a0next [file:///tmp/x.txt] "+
			"(file:///tmp/a.md) \"file:///tmp/x.txt.old\"",
		nil,
	)
	// Act on the plain prompt.
	got := New(
		nil,
		nil,
		nil,
		grants,
		"",
		mo.None[string](),
		nil,
		nil,
		nil,
		nil,
		nil,
	).mapTranscriptEntry(&entry, "s", "/cwd")
	// Assert only distinct explicit references are linked.
	require.Equal(t, entry.Text, got.Text)
	require.Equal(t, []webcontroller.TranscriptFileLink{
		{RawTarget: "file:///a%20b#L10-L14", Token: "one", LineStart: mo.Some(10), LineEnd: mo.Some(14)},
		{RawTarget: "FILE:///z:8", Token: "two", LineStart: mo.Some(8), LineEnd: mo.None[int]()},
		{RawTarget: "file:///tmp/x.txt", Token: "short", LineStart: mo.None[int](), LineEnd: mo.None[int]()},
		{RawTarget: "file:///tmp/a.md", Token: "wrapped", LineStart: mo.None[int](), LineEnd: mo.None[int]()},
		{RawTarget: "file:///tmp/x.txt.old", Token: "long", LineStart: mo.None[int](), LineEnd: mo.None[int]()},
	}, got.FileLinks)
}

// TestToolLinks scopes grants to path arguments and explicit URIs, including formatted JSON.
func TestToolLinks(t *testing.T) {
	t.Parallel()
	// Arrange scalar, structured and excluded arguments with literal and URL-encoded percent escapes.
	grants := NewMockFileGrantIssuer(gomock.NewController(t))
	entry := fileEntry(transcript.Tool, "", []transcript.ToolArgument{
		{Key: "File_Path", Value: "50%20report.md:5"},
		{Key: "target-files", Value: "[\n \"x\", \"/z\", \"x\"\n]"},
		{Key: "paths", Value: `["new.go#L2","with \"quotes\".go"]`},
		{Key: "Query", Value: "file:///x%20y"},
		{Key: "path", Value: "[id]/page.tsx"},
		{Key: "file", Value: "[notes].md"},
		{Key: "files", Value: "[bad"},
		{Key: "CommandLine", Value: "cat /token"},
		{Key: "working_directory", Value: "/tmp"},
		{Key: "url", Value: "a/b"},
		{Key: "Path", Value: "https://example.org"},
		{Key: "file", Value: "a\nb"},
		{Key: "path", Value: `""`},
		{Key: "files", Value: "[1, 2]"},
		{Key: "files", Value: `[{"a": 1}]`},
		{Key: "path", Value: "[id]/page.tsx\n"},
		{Key: "path", Value: strings.Repeat("x", 4097)},
		{Key: "path", Value: "javascript:x"},
		{Key: "path", Value: "/trailing\n"},
		{Key: "filepaths", Value: `["","\r","*","https://example.org"]`},
		{Key: "changes", Value: `[{"path":"ignored.go"},{"kind":"edit"}]`},
	})
	for _, path := range []string{
		"/cwd/50%20report.md", "/cwd/x", "/z", "/cwd/new.go", `/cwd/with "quotes".go`, "/x y",
		"/cwd/[id]/page.tsx", "/cwd/[notes].md", "/cwd/[bad",
	} {
		grants.EXPECT().IssueGrant(sessionOrigin("s"), path).Return(path)
	}
	// Act on the projected tool call.
	got := New(
		nil,
		nil,
		nil,
		grants,
		"",
		mo.None[string](),
		nil,
		nil,
		nil,
		nil,
		nil,
	).mapTranscriptEntry(&entry, "s", "/cwd")
	// Assert the original argument text and individual link scope are preserved.
	require.Empty(t, got.FileLinks)
	require.Len(t, got.ToolArgs, len(entry.ToolArgs))
	for i, arg := range got.ToolArgs {
		require.Equal(t, entry.ToolArgs[i].Value, arg.Value)
		if i >= 7 {
			require.Empty(t, arg.FileLinks)
		}
	}
	require.Equal(t, mo.Some(5), got.ToolArgs[0].FileLinks[0].LineStart)
	require.Len(t, got.ToolArgs[1].FileLinks, 2)
	require.Len(t, got.ToolArgs[2].FileLinks, 2)
	require.Equal(t, "new.go#L2", got.ToolArgs[2].FileLinks[0].RawTarget)
	require.Equal(t, `with "quotes".go`, got.ToolArgs[2].FileLinks[1].RawTarget)
	require.Equal(t, "/x y", got.ToolArgs[3].FileLinks[0].Token)
	for i, path := range []string{"[id]/page.tsx", "[notes].md", "[bad"} {
		require.Len(t, got.ToolArgs[i+4].FileLinks, 1)
		require.Equal(t, path, got.ToolArgs[i+4].FileLinks[0].RawTarget)
	}
}

// TestTildeHomeExpansion resolves ~/ paths against the user's home directory across all entry kinds.
func TestTildeHomeExpansion(t *testing.T) {
	t.Parallel()
	// Arrange answer, prompt, and tool references using ~/ paths.
	const home = "/injected"
	cfgPath := filepath.Join(home, ".config", "subfleet", "config.yaml")
	scriptPath := filepath.Join(home, "myscript")
	grants := NewMockFileGrantIssuer(gomock.NewController(t))
	grants.EXPECT().IssueGrant(sessionOrigin("s"), cfgPath).Return("cfg").Times(3)
	grants.EXPECT().IssueGrant(sessionOrigin("s"), scriptPath).Return("scr")

	answer := fileEntry(transcript.Answer, "See [cfg](~/.config/subfleet/config.yaml) and `~/myscript:42`.", nil)
	prompt := fileEntry(transcript.Prompt, "Check `~/.config/subfleet/config.yaml`", nil)
	tool := fileEntry(
		transcript.Tool,
		"",
		[]transcript.ToolArgument{{Key: "path", Value: "~/.config/subfleet/config.yaml"}},
	)

	svc := New(nil, nil, nil, grants, home, mo.None[string](), nil, nil, nil, nil, nil)

	// Act by mapping each entry kind.
	gotAnswer := svc.mapTranscriptEntry(&answer, "s", "/cwd")
	gotPrompt := svc.mapTranscriptEntry(&prompt, "s", "")
	gotTool := svc.mapTranscriptEntry(&tool, "s", "")

	// Assert ~/ expands to the home directory instead of joining onto cwd.
	require.Equal(t, []webcontroller.TranscriptFileLink{
		{RawTarget: "~/.config/subfleet/config.yaml", Token: "cfg", LineStart: mo.None[int](), LineEnd: mo.None[int]()},
		{RawTarget: "~/myscript:42", Token: "scr", LineStart: mo.Some(42), LineEnd: mo.None[int]()},
	}, gotAnswer.FileLinks)
	require.Equal(t, []webcontroller.TranscriptFileLink{
		{RawTarget: "~/.config/subfleet/config.yaml", Token: "cfg", LineStart: mo.None[int](), LineEnd: mo.None[int]()},
	}, gotPrompt.FileLinks)
	require.Equal(t, []webcontroller.TranscriptFileLink{
		{RawTarget: "~/.config/subfleet/config.yaml", Token: "cfg", LineStart: mo.None[int](), LineEnd: mo.None[int]()},
	}, gotTool.ToolArgs[0].FileLinks)

	// Arrange absolute, CWD-relative and home-relative targets without a usable home.
	mixed := fileEntry(transcript.Answer, "[a](/a.md) [b](b.md) [skip](~/skip.md)", nil)
	grants.EXPECT().IssueGrant(sessionOrigin("s"), "/a.md").Return("a").Times(2)
	grants.EXPECT().IssueGrant(sessionOrigin("s"), "/cwd/b.md").Return("b").Times(2)
	for _, homeDir := range []string{"", "relative"} {
		// Act with a missing or relative home.
		got := New(
			nil,
			nil,
			nil,
			grants,
			homeDir,
			mo.None[string](),
			nil,
			nil,
			nil,
			nil,
			nil,
		).mapTranscriptEntry(&mixed, "s", "/cwd")

		// Assert only the home-relative target is omitted.
		require.Len(t, got.FileLinks, 2)
		require.Equal(t, "a", got.FileLinks[0].Token)
		require.Equal(t, "b", got.FileLinks[1].Token)
	}
}
