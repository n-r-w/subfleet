//go:build integration

package app

import (
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/infra/mcpwire"
)

// File Viewer integration paths, media types, and security policy expectations.
const (
	viewerHTML    = "text/html; charset=utf-8"
	viewerHTMLCSP = "sandbox allow-scripts; frame-ancestors 'self'"
	viewerAPI     = "/api/v1/web/files/"
	viewerSession = "/api/v1/sessions/"
	viewerSandbox = "default-src 'none'; sandbox"
	viewerSVG     = "default-src 'none'; img-src 'none'; style-src 'unsafe-inline'; sandbox"
	viewerPDF     = "default-src 'none'; script-src 'none'; style-src 'unsafe-inline'; " +
		"object-src 'self'; frame-ancestors 'none'"
	viewerBinary      = "application/octet-stream"
	viewerLimit       = 2 << 20
	viewerSource      = "source.go#L2-L3"
	viewerBlameStatus = "/blame/status"
	viewerBlame       = "/blame"
)

type viewerArtifact struct {
	target, body string
	kind         operator.WebFilePreviewKind
	media, csp   string
}

type viewerEndpoint struct {
	base, host string
	client     *http.Client
}

// TestWebFileViewer follows live transcript grants through preview, download and restart on both listeners.
func TestWebFileViewer(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"local", "lan"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			// Arrange real artifacts, a synthetic provider tree and a durable state directory shared across starts.
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			cwd, data, outside := t.TempDir(), t.TempDir(), t.TempDir()
			report := filepath.Join(data, "brain", "report.md")
			secret := filepath.Join(data, "synthetic.secret")
			require.NoError(t, os.Mkdir(filepath.Dir(report), 0o700))
			require.NoError(t, os.WriteFile(secret, []byte("synthetic only"), 0o600))
			require.NoError(t, os.Symlink(secret, filepath.Join(cwd, "alias.txt")))
			require.NoError(t, os.Symlink(data, filepath.Join(cwd, "provider-folder")))
			require.NoError(t, os.Mkdir(filepath.Join(cwd, "folder"), 0o700))
			// The Git marker resolves into the synthetic provider tree.
			require.NoError(t, os.Symlink(secret, filepath.Join(cwd, "folder", ".git")))
			require.NoError(t, os.Symlink("deleted.txt", filepath.Join(cwd, "linked.txt")))
			require.NoError(t, os.Symlink("absent.txt", filepath.Join(cwd, "broken.txt")))
			for _, name := range []string{"deleted.txt", "private.txt", "replaced.txt"} {
				require.NoError(t, os.WriteFile(filepath.Join(cwd, name), []byte("temporary"), 0o600))
			}
			reportBody := "# Report\n[next](next.md) ![local](local.png) [sample](../synthetic.secret)"
			require.NoError(t, os.WriteFile(filepath.Join(data, "brain", "next.md"), []byte("# Next"), 0o600))
			require.NoError(
				t,
				os.WriteFile(filepath.Join(data, "brain", "local.png"), []byte("\x89PNG\r\n\x1a\n"), 0o600),
			)
			promptURI := "file://" + filepath.Join(outside, "input.md") + "#L1"
			require.NoError(t, os.WriteFile(filepath.Join(outside, "input.md"), []byte("input"), 0o600))
			require.NoError(t, os.WriteFile(filepath.Join(cwd, "tool.txt"), []byte("tool"), 0o600))
			active := viewerArtifact{
				target: filepath.Join(outside, "active.html"),
				body:   "<script>document.title = 'Preview'</script>",
				kind:   operator.WebFilePreviewHTML,
				media:  viewerBinary,
				csp:    viewerSandbox,
			}
			artifacts := []viewerArtifact{
				{
					viewerSource,
					"package main\n// example\nfunc main() {}",
					operator.WebFilePreviewText,
					viewerBinary,
					viewerSandbox,
				},
				{"file://" + report, reportBody, operator.WebFilePreviewMarkdown, viewerBinary, viewerSandbox},
				active,
				{"empty.txt", "", operator.WebFilePreviewText, viewerBinary, viewerSandbox},
				{"empty.HTM", "", operator.WebFilePreviewHTML, viewerBinary, viewerSandbox},
				{
					"large.html",
					strings.Repeat("x", viewerLimit+1),
					operator.WebFilePreviewOversized,
					viewerBinary,
					viewerSandbox,
				},
				{"binary.html", "<p>\x00", operator.WebFilePreviewBinary, viewerBinary, viewerSandbox},
				{"image.png", "\x89PNG\r\n\x1a\n", operator.WebFilePreviewImage, "image/png", viewerSandbox},
				{
					"image.svg",
					`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`,
					operator.WebFilePreviewImage,
					"image/svg+xml",
					viewerSVG,
				},
				{"report.pdf", "%PDF-1.7\n%%EOF", operator.WebFilePreviewPDF, "application/pdf", viewerPDF},
				{
					"large.txt",
					strings.Repeat("a", viewerLimit+1),
					operator.WebFilePreviewOversized,
					viewerBinary,
					viewerSandbox,
				},
				{"archive.docx", "PK\x03\x04\x00\xff", operator.WebFilePreviewBinary, viewerBinary, viewerSandbox},
			}
			targets := []string{
				"deleted.txt",
				"replaced.txt",
				"private.txt",
				"folder",
				"alias.txt",
				secret,
				"linked.txt",
				"broken.txt",
				"absent.txt",
			}
			for _, a := range artifacts {
				require.NoError(t, os.WriteFile(viewerPath(cwd, a.target), []byte(a.body), 0o600))
				targets = append(targets, a.target)
			}
			var answer strings.Builder
			for _, target := range append(targets, "https://example.com", "#summary") {
				fmt.Fprintf(&answer, "[artifact](%s)\n", target)
			}
			answer.WriteString("See `./source.go#L2-L3` and ./empty.txt")
			targets = append(targets, "./source.go#L2-L3", "./empty.txt")
			bin := writeViewerPi(t, answer.String())
			web := ""
			if mode == "lan" {
				web = "  web: {host: 0.0.0.0, port: 0}\n"
			}
			yaml := fmt.Sprintf(`server:
  port: 0
  state_dir: %q
%sbackends:
  fake: {type: pi, bin: %q}
  fixture: {type: acp, profile: antigravity, env: {GEMINI_CLI_HOME: %q}}
agents:
  worker: {backend: fake, description: Test worker}
`, t.TempDir(), web, bin, data)
			path := prepareWebMonitorConfig(t, yaml)
			var id, old, oldHTML string
			// Act on the running daemon, closing all clients before stopping it.
			func() {
				daemon, stop := startConfiguredWebMonitorDaemon(t, ctx, path)
				defer stop()
				endpoint := viewerAddress(t, daemon, mode)
				var links map[string]string
				id, links = liveViewerLinks(t, ctx, daemon, endpoint, cwd, promptURI, targets)
				checkBrowserParity(t, endpoint, cwd, data)
				old = links[viewerSource]
				oldHTML = links[active.target]
				// Act on candidate links before attempting to open any of them.
				query := "/api/v1/web/file-availability?token=" + strings.Join([]string{
					old, links["linked.txt"], links["broken.txt"], links["folder"], links["replaced.txt"],
					links["alias.txt"], links["absent.txt"], "unknown",
				}, "&token=")
				_, body := viewerRequest(t, endpoint, http.MethodGet, query, nil, http.StatusOK)
				// Assert only regular files and allowed symlinks are clickable, and only unknown grants are expired.
				var availability operator.WebFileAvailability
				require.NoError(t, json.Unmarshal(body, &availability))
				require.ElementsMatch(
					t,
					[]string{old, links["linked.txt"], links["replaced.txt"], links["alias.txt"]},
					availability.Available,
				)
				require.Equal(t, []string{"unknown"}, availability.Expired)
				// Assert the standalone tab resolves and the LAN listener still excludes privileged routes.
				headers, _ := viewerRequest(t, endpoint, http.MethodGet, "/files/"+old, nil, http.StatusOK)
				require.Contains(t, headers.Get("Content-Type"), "text/html")
				if mode == "lan" {
					for _, route := range []string{mcpwire.Path, "/api/v1/hooks/session-start", "/api/v1/hooks/restore"} {
						viewerRequest(t, endpoint, http.MethodPost, route, nil, http.StatusNotFound)
					}
				}
				// Act and assert each authorized preview and raw byte representation.
				for _, a := range artifacts {
					t.Run(
						filepath.Base(a.target),
						func(t *testing.T) { checkViewerArtifact(t, endpoint, id, cwd, links[a.target], a) },
					)
				}
				// Act by checking Git eligibility on the readable transcript grant.
				_, statusBody := viewerRequest(
					t,
					endpoint,
					http.MethodGet,
					viewerAPI+old+viewerBlameStatus,
					nil,
					http.StatusOK,
				)
				// Assert the non-Git status is independent of file access.
				var availabilityStatus operator.WebFileBlameStatusResponse
				require.NoError(t, json.Unmarshal(statusBody, &availabilityStatus))
				require.Equal(t, operator.WebFileBlameNotInRepository, availabilityStatus.Status)
				require.Nil(t, availabilityStatus.HeadOid)
				// Act on an unsupported artifact with a legitimate transcript grant.
				_, blameBody := viewerRequest(
					t,
					endpoint,
					http.MethodGet,
					viewerAPI+links["large.txt"]+viewerBlame,
					nil,
					http.StatusUnprocessableEntity,
				)
				// Assert the source kind failed without invalidating the grant context.
				var blameError operator.WebFileBlameErrorDetail
				require.NoError(t, json.Unmarshal(blameBody, &blameError))
				require.Equal(t, operator.WebFileBlameErrorUnsupportedFile, blameError.Code)
				require.Equal(t, new(filepath.Join(cwd, "large.txt")), blameError.Path)
				// Act and assert browser admission, literal dot segments, and file type rejections on the listener.
				viewerRequest(
					t,
					endpoint,
					http.MethodPost,
					"/api/v1/reload",
					http.Header{"Origin": {"null"}},
					http.StatusForbidden,
				)
				viewerRequest(t, endpoint, http.MethodGet, viewerAPI+"/preview", nil, http.StatusBadRequest)
				for _, token := range []string{".", ".."} {
					_, body := viewerRequest(
						t,
						endpoint,
						http.MethodGet,
						viewerAPI+token+"/preview",
						nil,
						http.StatusNotFound,
					)
					var detail operator.WebFileErrorDetail
					require.NoError(t, json.Unmarshal(body, &detail))
					require.Equal(t, operator.WebFileErrorGrantInvalid, detail.Code)
				}
				for target, status := range map[string]int{
					viewerSource:  http.StatusUnsupportedMediaType,
					"large.txt":   http.StatusUnsupportedMediaType,
					"binary.html": http.StatusUnsupportedMediaType,
					"large.html":  http.StatusRequestEntityTooLarge,
				} {
					h, _ := viewerRequest(t, endpoint, http.MethodGet, viewerAPI+links[target]+"/preview", nil, status)
					require.Equal(t, headers.Get("Content-Security-Policy"), h.Get("Content-Security-Policy"))
				}
				// Act after the grants were issued, changing the backing files on disk.
				require.NoError(t, os.Remove(filepath.Join(cwd, "deleted.txt")))
				require.NoError(t, os.Remove(filepath.Join(cwd, "replaced.txt")))
				require.NoError(t, os.Mkdir(filepath.Join(cwd, "replaced.txt"), 0o700))
				require.NoError(t, os.Chmod(filepath.Join(cwd, "private.txt"), 0))
				// Assert only legitimate grants disclose the originating path and session.
				for _, failure := range []struct {
					name   string
					status int
					code   string
				}{
					{"deleted.txt", http.StatusNotFound, "file_not_found"},
					{"folder", http.StatusUnprocessableEntity, "non_regular_file"},
					{"replaced.txt", http.StatusUnprocessableEntity, "non_regular_file"},
					{"private.txt", http.StatusForbidden, "permission_denied"},
				} {
					if failure.name == "private.txt" && os.Geteuid() == 0 {
						continue
					}
					path := filepath.Join(cwd, failure.name)
					checkViewerError(t, endpoint, links[failure.name], failure.status, failure.code, id, path)
				}
				tampered := "A" + old[1:]
				if tampered == old {
					tampered = "B" + old[1:]
				}
				for _, invalid := range []string{strings.Repeat("A", len(old)), tampered, "not!valid"} {
					checkViewerError(t, endpoint, invalid, 404, "grant_invalid", "", "")
				}
			}()
			// Act by restarting against the same SQLite history without replaying the agent.
			daemon, stop := startConfiguredWebMonitorDaemon(t, ctx, path)
			defer stop()
			endpoint := viewerAddress(t, daemon, mode)
			// Assert the old source and HTML grants fail after the restart.
			checkViewerError(t, endpoint, old, 404, "grant_invalid", "", "")
			checkViewerError(t, endpoint, oldHTML, 404, "grant_invalid", "", "")

			// Act by probing Git eligibility with the old source grant.
			_, oldBlame := viewerRequest(
				t,
				endpoint,
				http.MethodGet,
				viewerAPI+old+viewerBlameStatus,
				nil,
				http.StatusNotFound,
			)
			// Assert the invalid grant exposes neither path nor origin.
			var blameError operator.WebFileBlameErrorDetail
			require.NoError(t, json.Unmarshal(oldBlame, &blameError))
			require.Equal(t, operator.WebFileBlameErrorGrantInvalid, blameError.Code)
			require.Nil(t, blameError.Path)
			require.Nil(t, blameError.Origin)
			// Act by obtaining fresh grants from the persisted history.
			detail := viewerSnapshot(t, endpoint, id)
			fresh := viewerLinks(t, sessionViewerEntries(detail.History), promptURI, targets)
			// Assert the new grants restore access to the original files.
			require.NotEqual(t, old, fresh[viewerSource])
			checkViewerArtifact(t, endpoint, id, cwd, fresh[viewerSource], artifacts[0])
			require.NotEqual(t, oldHTML, fresh[active.target])
			checkViewerArtifact(t, endpoint, id, cwd, fresh[active.target], active)
		})
	}
}

func viewerPath(cwd, target string) string {
	path, _, _ := strings.Cut(strings.TrimPrefix(target, "file://"), "#")
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(cwd, path)
}

func viewerAddress(t *testing.T, daemon *Service, mode string) viewerEndpoint {
	t.Helper()
	if mode == "local" {
		return viewerEndpoint{
			base:   "http://" + daemon.Addr(),
			host:   "",
			client: newTestHTTPClient(t),
		}
	}
	require.Equal(t, config.WebModeLAN, daemon.WebMode())
	_, port, err := net.SplitHostPort(daemon.WebAddr())
	require.NoError(t, err)
	return viewerEndpoint{
		base:   "http://" + net.JoinHostPort(config.Loopback, port),
		host:   net.JoinHostPort("192.168.1.42", port),
		client: newTestHTTPClient(t),
	}
}

func viewerRequest(
	t *testing.T,
	e viewerEndpoint,
	method, path string,
	headers http.Header,
	status int,
) (http.Header, []byte) {
	t.Helper()
	resp := doHTTPRequest(t, t.Context(), e.client, method, e.base+path, e.host, headers)
	defer closeBody(t, resp)
	require.Equal(t, status, resp.StatusCode, "%s %s", method, path)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.Header, body
}

func viewerSnapshot(t *testing.T, e viewerEndpoint, id string) operator.SessionDetailResponse {
	t.Helper()
	_, body := viewerRequest(t, e, http.MethodGet, viewerSession+id, nil, 200)
	var detail operator.SessionDetailResponse
	require.NoError(t, json.Unmarshal(body, &detail))
	require.Equal(t, id, detail.Session.Id)
	return detail
}

func liveViewerLinks(
	t *testing.T,
	ctx context.Context,
	daemon *Service,
	e viewerEndpoint,
	cwd, promptURI string,
	targets []string,
) (string, map[string]string) {
	t.Helper()
	// Arrange a session through an alias, then move the alias away from its physical checkout.
	alias := filepath.Join(t.TempDir(), "workspace")
	require.NoError(t, os.Symlink(cwd, alias))
	session := connectTestMCP(t, ctx, "http://"+daemon.Addr()+mcpwire.Path)
	defer func() { _ = session.Close() }()
	owner := callMCPTool(t, ctx, session, "init", map[string]any{})["orchestrator_token"]
	started := callMCPTool(t, ctx, session, "subagent_start", map[string]any{
		"orchestrator_token": owner,
		"subagent":           "worker",
		"cwd":                alias,
		"prompt":             "ready",
		"description":        "Viewer test",
	})
	id, ok := started["session_id"].(string)
	require.True(t, ok)
	wait := func() {
		callMCPTool(
			t,
			ctx,
			session,
			"subagent_wait",
			map[string]any{"orchestrator_token": owner, "session_ids": []string{id}},
		)
	}
	wait()
	require.NoError(t, os.Remove(alias))
	require.NoError(t, os.Symlink(t.TempDir(), alias))
	before := viewerSnapshot(t, e, id)
	require.Equal(t, alias, before.Session.Cwd)
	require.Equal(t, cwd, before.Session.PhysicalCwd)
	url := fmt.Sprintf("%s/api/v1/web/stream?session=%s&after_seq=%d", e.base, id, before.LastEventSeq)
	resp, reader := openSSEStream(t, ctx, url, e.host, nil)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	requireSSEConnected(t, reader)
	// Act by sending the file-bearing turn while SSE is open.
	callMCPTool(
		t,
		ctx,
		session,
		"subagent_send",
		map[string]any{
			"orchestrator_token": owner,
			"session_id":         id,
			"message":            "inspect " + promptURI + " bare.txt `./image.png`",
		},
	)
	wait()
	var live []operator.SessionTranscriptEntry
	answered := false
	for !answered {
		frame := readSSEFrame(t, reader)
		if frame.event != "transcript_patches" {
			continue
		}
		require.Greater(t, parsePatchSeq(t, frame), before.LastEventSeq)
		var update operator.WebStreamTranscriptPatches
		require.NoError(t, json.Unmarshal([]byte(frame.data), &update))
		for _, patch := range update.Patches {
			live = append(live, sessionViewerEntry(patch.Entry))
			if patch.Entry.Kind == operator.TranscriptEntryAnswer {
				answered = true
			}
		}
	}
	// Assert live grants work before any snapshot can issue them, including prompt and tool references.
	links := viewerLinks(t, live, promptURI, targets)
	home, err := os.UserHomeDir()
	require.NoError(t, err)
	for target, expected := range map[string]string{promptURI: "input", "tool.txt": "tool", viewerSource: "package main"} {
		_, body := viewerRequest(t, e, http.MethodGet, viewerAPI+links[target], nil, 200)
		var preview operator.WebFileResponse
		require.NoError(t, json.Unmarshal(body, &preview))
		require.Equal(t, operator.WebFileOrigin{
			Kind: operator.WebFileOriginSession,
			Id:   id,
		}, preview.Origin)
		require.Equal(t, viewerPath(cwd, target), preview.Path)
		require.Equal(t, new(filepath.Clean(home)), preview.HomePath)
		require.NotNil(t, preview.Text)
		require.Contains(t, *preview.Text, expected)
	}
	// Act and assert the session snapshot exposes the same deduplicated capabilities.
	detail := viewerSnapshot(t, e, id)
	require.Equal(t, new(filepath.Clean(home)), detail.HomePath)
	require.Equal(t, links, viewerLinks(t, sessionViewerEntries(detail.History), promptURI, targets))
	return id, links
}

// sessionViewerEntries collects embedded entries without changing history order.
func sessionViewerEntries(rows []operator.WebSessionActivity) []operator.SessionTranscriptEntry {
	var entries []operator.SessionTranscriptEntry
	for _, row := range rows {
		if row.Entry != nil {
			entries = append(entries, *row.Entry)
		}
	}
	return entries
}

// sessionViewerEntry adapts the fields compared by the file viewer parity check.
func sessionViewerEntry(entry operator.TranscriptEntry) operator.SessionTranscriptEntry {
	return operator.SessionTranscriptEntry{
		NestedTools:         nil,
		ToolBackground:      nil,
		ToolPayloadDeferred: nil,
		ToolPreview:         nil,
		CompletedAt:         nil,
		CreatedAt:           time.Time{},
		Detail:              nil,
		EventKind:           nil,
		FileLinks:           entry.FileLinks,
		Hidden:              false,
		Kind:                entry.Kind,
		Outcome:             nil,
		Result:              nil,
		Settlement:          nil,
		Status:              "",
		Subagent:            nil,
		Subject:             nil,
		Text:                nil,
		ToolArgs:            entry.ToolArgs,
		ToolName:            nil,
		ToolServer:          nil,
		ToolState:           nil,
		TurnNumber:          entry.TurnNumber,
		Workflow:            nil,
		WorkflowCall:        nil,
	}
}

func viewerLinks(
	t *testing.T,
	entries []operator.SessionTranscriptEntry,
	promptURI string,
	targets []string,
) map[string]string {
	t.Helper()
	tokens := map[string]string{}
	for _, entry := range entries {
		if entry.TurnNumber != 2 {
			continue
		}
		switch {
		case entry.Kind == operator.TranscriptEntryPrompt:
			require.NotNil(t, entry.FileLinks)
			require.Len(t, *entry.FileLinks, 3)
			link := (*entry.FileLinks)[0]
			require.Equal(t, promptURI, link.RawTarget)
			require.Equal(t, new(1), link.LineStart)
			tokens[promptURI] = link.Token
			for i, target := range []string{"bare.txt", "./image.png"} {
				plain := (*entry.FileLinks)[i+1]
				require.Equal(t, target, plain.RawTarget)
				require.NotEmpty(t, plain.Token)
				tokens[target] = plain.Token
			}
		case entry.Kind == operator.TranscriptEntryTool:
			require.NotNil(t, entry.ToolArgs)
			args := map[string]string{}
			for _, arg := range *entry.ToolArgs {
				args[arg.Key] = arg.Value
				if arg.Key != "path" {
					require.Nil(t, arg.FileLinks)
					continue
				}
				require.NotNil(t, arg.FileLinks)
				require.Len(t, *arg.FileLinks, 1)
				link := (*arg.FileLinks)[0]
				require.Equal(t, "tool.txt", link.RawTarget)
				tokens[link.RawTarget] = link.Token
			}
			require.Equal(
				t,
				map[string]string{"path": "tool.txt", "Query": "foo/bar", "CommandLine": "git diff source.go"},
				args,
			)
		case entry.Kind == operator.TranscriptEntryAnswer:
			require.NotNil(t, entry.FileLinks)
			var got []string
			for _, link := range *entry.FileLinks {
				got = append(got, link.RawTarget)
				tokens[link.RawTarget] = link.Token
				if link.RawTarget == viewerSource {
					require.Equal(t, new(2), link.LineStart)
					require.Equal(t, new(3), link.LineEnd)
				}
			}
			// The external URL and in-document anchor must have no grants.
			require.ElementsMatch(t, targets, got)
		}
	}
	for _, target := range append(targets, promptURI, "tool.txt") {
		require.NotEmpty(t, tokens[target], target)
	}
	return tokens
}

// checkViewerArtifact verifies inspection and byte-serving contracts for one granted file.
func checkViewerArtifact(t *testing.T, e viewerEndpoint, id, cwd, token string, a viewerArtifact) {
	t.Helper()
	// Act and assert preview metadata, including presence of empty text versus omitted binary data.
	path := viewerAPI + token
	_, body := viewerRequest(t, e, http.MethodGet, path, nil, 200)
	var preview operator.WebFileResponse
	require.NoError(t, json.Unmarshal(body, &preview))
	require.Equal(t, operator.WebFileOrigin{
		Kind: operator.WebFileOriginSession,
		Id:   id,
	}, preview.Origin)
	require.Equal(t, viewerPath(cwd, a.target), preview.Path)
	require.Equal(t, int64(len(a.body)), preview.Size)
	require.Equal(t, a.kind, preview.PreviewKind)
	if a.kind == operator.WebFilePreviewText || a.kind == operator.WebFilePreviewMarkdown ||
		a.kind == operator.WebFilePreviewHTML {
		require.Equal(t, &a.body, preview.Text)
		require.Equal(t, new(fmt.Sprintf("%x", sha256.Sum256([]byte(a.body)))), preview.ContentHash)
	} else {
		require.Nil(t, preview.Text)
		require.Nil(t, preview.ContentHash)
	}
	if a.kind == operator.WebFilePreviewOversized {
		require.Equal(t, new(int64(viewerLimit)), preview.PreviewLimitBytes)
	}
	if a.kind == operator.WebFilePreviewMarkdown {
		// Assert relative links include the parent directory sample.
		require.NotNil(t, preview.FileLinks)
		links := *preview.FileLinks
		require.Len(t, links, 3)
		require.Equal(t, "next.md", links[0].RawTarget)
		require.Equal(t, "local.png", links[1].RawTarget)
		require.Equal(t, "../synthetic.secret", links[2].RawTarget)
		_, sample := viewerRequest(t, e, http.MethodGet, viewerAPI+links[2].Token+"/content", nil, 200)
		require.Equal(t, "synthetic only", string(sample))
		// Act by following the relative reference outside the session working directory.
		_, next := viewerRequest(t, e, http.MethodGet, viewerAPI+links[0].Token, nil, 200)
		var child operator.WebFileResponse
		require.NoError(t, json.Unmarshal(next, &child))
		// Assert the child inherits the session and resolves beside the report.
		require.Equal(t, preview.Origin, child.Origin)
		require.Equal(t, filepath.Join(filepath.Dir(preview.Path), "next.md"), child.Path)
		require.Equal(t, new("# Next"), child.Text)
		// Act by loading the image through its granted content URL.
		headers, image := viewerRequest(t, e, http.MethodGet, viewerAPI+links[1].Token+"/content", nil, 200)
		// Assert the original bytes and isolation headers reach the browser.
		require.Equal(t, "image/png", headers.Get("Content-Type"))
		require.Equal(t, viewerSandbox, headers.Get("Content-Security-Policy"))
		require.Equal(t, "\x89PNG\r\n\x1a\n", string(image))
	}
	if a.kind == operator.WebFilePreviewHTML {
		require.Equal(t, viewerHTML, preview.MediaType)
		require.Equal(t, new("xml"), preview.Language)
		require.Nil(t, preview.FileLinks)
		checkViewerHTML(t, e, path, a.body)
	}
	if a.target == viewerSource {
		require.Equal(t, new("go"), preview.Language)
	}
	// Act and assert full, header-only and partial reads use the same isolation policy.
	for _, download := range []bool{false, true} {
		url := path + "/content?download=" + strconv.FormatBool(download)
		media, csp, disposition := a.media, a.csp, "inline"
		if download || media == viewerBinary {
			media, csp, disposition = viewerBinary, viewerSandbox, "attachment"
		}
		check := func(h http.Header) {
			require.Equal(t, media, h.Get("Content-Type"))
			require.Equal(t, csp, h.Get("Content-Security-Policy"))
			require.True(t, strings.HasPrefix(h.Get("Content-Disposition"), disposition+";"))
			require.Equal(t, "nosniff", h.Get("X-Content-Type-Options"))
			require.Equal(t, "no-store", h.Get("Cache-Control"))
		}
		h, data := viewerRequest(t, e, http.MethodGet, url, nil, 200)
		check(h)
		require.Equal(t, a.body, string(data))
		h, data = viewerRequest(t, e, http.MethodHead, url, nil, 200)
		check(h)
		require.Empty(t, data)
		require.Equal(t, strconv.Itoa(len(a.body)), h.Get("Content-Length"))
		if len(a.body) >= 4 {
			h, data = viewerRequest(t, e, http.MethodGet, url, http.Header{"Range": {"bytes=1-3"}}, 206)
			check(h)
			require.Equal(t, a.body[1:4], string(data))
			require.Equal(t, fmt.Sprintf("bytes 1-3/%d", len(a.body)), h.Get("Content-Range"))
		}
	}
}

// checkViewerHTML verifies the preview remains sandboxed and ignores ranges on the wire.
func checkViewerHTML(t *testing.T, e viewerEndpoint, path, source string) {
	t.Helper()
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		// Act with a Range that would be unsatisfiable for these fixtures.
		h, body := viewerRequest(t, e, method, path+"/preview", http.Header{"Range": {"bytes=999-"}}, http.StatusOK)
		// Assert the same preview headers reach both methods without partial-content semantics.
		require.Equal(t, viewerHTML, h.Get("Content-Type"))
		require.Equal(t, viewerHTMLCSP, h.Get("Content-Security-Policy"))
		require.Equal(t, "nosniff", h.Get("X-Content-Type-Options"))
		require.Equal(t, "no-referrer", h.Get("Referrer-Policy"))
		require.Equal(t, "no-store", h.Get("Cache-Control"))
		require.Equal(t, strconv.Itoa(len(source)), h.Get("Content-Length"))
		require.True(t, strings.HasPrefix(h.Get("Content-Disposition"), "inline;"))
		require.Empty(t, h.Get("Content-Range"))
		if method == http.MethodHead {
			require.Empty(t, body)
		} else {
			require.Equal(t, source, string(body))
		}
	}
}

// checkViewerError verifies disclosure for failed grants across the file routes.
func checkViewerError(t *testing.T, e viewerEndpoint, token string, status int, code, id, path string) {
	t.Helper()
	for _, suffix := range []string{"", "/content", "/preview"} {
		// Act with the failing grant on each route.
		_, body := viewerRequest(t, e, http.MethodGet, viewerAPI+token+suffix, nil, status)
		// Assert only valid grants disclose the path and origin.
		var detail map[string]any
		require.NoError(t, json.Unmarshal(body, &detail))
		require.Equal(t, code, detail["code"])
		if code == "grant_invalid" {
			require.NotContains(t, detail, "path")
			require.NotContains(t, detail, "origin")
		} else {
			require.Equal(t, map[string]any{"kind": "session", "id": id}, detail["origin"])
			require.Equal(t, path, detail["path"])
		}
	}
}

func writeViewerPi(t *testing.T, answer string) string {
	t.Helper()
	const script = `#!/bin/sh
if [ "$1" = "--version" ]; then
  printf '1.7.0\n'
  exit 0
fi
while IFS= read -r line; do
  case "$line" in
    *'"type":"prompt"'*)
      id=$(printf '%%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
      printf '{"type":"response","id":"%%s","command":"prompt","success":true}\n' "$id"
      case "$line" in
        *'inspect file://'*)
          printf '%%s%%s%%s\n' \
            '{"type":"message_end","message":{"role":"assistant","stopReason":"toolUse","content":[' \
            '{"type":"toolCall","id":"read1","name":"read","arguments":{"path":"tool.txt","Query":"foo/bar",' \
            '"CommandLine":"git diff source.go","orchestrator_token":"synthetic-owner"}}]}}'
          cat <<'EVENTS'
{"type":"message_end","message":{"role":"toolResult","toolCallId":"read1","isError":false}}
{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":%s}],"stopReason":"stop"}}
EVENTS
          ;;
        *) printf '%%s%%s\n' '{"type":"message_end","message":{"role":"assistant",' \
             '"content":[{"type":"text","text":"ready"}],"stopReason":"stop"}}' ;;
      esac
      echo '{"type":"agent_settled"}'
      ;;
  esac
done
`
	encoded, err := json.Marshal(answer)
	require.NoError(t, err)
	bin := filepath.Join(t.TempDir(), "fake-pi")
	require.NoError(t, os.WriteFile(bin, fmt.Appendf(nil, script, encoded), 0o700))
	return bin
}
