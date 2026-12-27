//go:build integration

package pi

import (
	_ "embed"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/tests/internal/harness"
)

// scriptedProvider supplies model responses exclusively over a case-local callback.
//
//go:embed scripted-provider.ts
var scriptedProvider []byte

// scriptedCommand supplies a standalone command source for the real coordinator.
//
//go:embed scripted-command.ts
var scriptedCommand []byte

// reverseExtensions deliberately reverses the two extension entries for one test launch.
//
//go:embed reverse-extensions.mjs
var reverseExtensions []byte

// ModelPath identifies a provider call; ShellPath identifies a running shell child.
const (
	ModelPath  = "/model"
	ChildPath  = "/child"
	ShellPath  = "/shell"
	InputPath  = "/input"
	QueuedPath = "/queued"
)

// ScriptCall captures the input at the point where a provider or shell is awaiting a reply.
type ScriptCall struct {
	// Path identifies the callback source.
	Path string
	// Session distinguishes delegated model calls when several children share a callback channel.
	Session string
	// Input contains the provider context or an empty shell body.
	Input jsontext.Value
	// Canceled closes if the process abandons the request before receiving its reply.
	Canceled <-chan struct{}
	// reply carries the test's response back to the waiting process.
	reply chan any
}

// Reply releases the blocked callback with the given JSON value.
func (c ScriptCall) Reply(value any) { c.reply <- value }

// Scripted connects a real Pi process to case-owned, signal-gated inputs.
type Scripted struct {
	// ModelCalls delivers provider callbacks in arrival order.
	ModelCalls <-chan ScriptCall
	// ChildCalls delivers delegated model callbacks independently of the parent.
	ChildCalls <-chan ScriptCall
	// ShellCalls delivers subprocess callbacks independently of provider requests.
	ShellCalls <-chan ScriptCall
	// InputCalls gates intercepted native Steer inputs before they enter the queue.
	InputCalls <-chan ScriptCall
	// QueuedCalls signals that the native input hook has returned and the queue was updated.
	QueuedCalls <-chan ScriptCall
	// Command runs an ordinary shell child that waits for its own callback reply.
	Command string
	// SpillDir isolates Pi's model-facing output files from daemon temporary files.
	SpillDir string
	// Environment supplies only the variables needed by the daemon and its child processes.
	Environment []string
}

// WriteScriptedChildMCP connects the delegated provider fixture to the same daemon through stdio.
func WriteScriptedChildMCP(dir, binary, endpoint string) error {
	data, err := json.Marshal([]string{binary, "mcp", "--url", endpoint})
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "child-mcp.json"), data, 0o600)
}

// InstallScripted configures the production daemon to launch isolated Pi without provider credentials.
func InstallScripted(t *testing.T, dir string, paired, reverse bool) Scripted {
	t.Helper()
	return installScripted(t, dir, paired, reverse, false)
}

// InstallScriptedMemory configures the production daemon with session memory enabled for managed and delegated Pi.
func InstallScriptedMemory(t *testing.T, dir string) Scripted {
	t.Helper()
	return installScripted(t, dir, false, false, true)
}

// installScripted writes the scripted Pi configuration, provider extension, and callback server.
func installScripted(t *testing.T, dir string, paired, reverse, memoryEnabled bool) Scripted {
	t.Helper()
	cli := os.Getenv("SUBFLEET_TEST_PI_CLI")
	if cli == "" {
		var err error
		cli, err = exec.LookPath("pi")
		if err != nil {
			t.Skip("Pi CLI is not installed")
		}
	}
	cli, err := filepath.Abs(cli)
	require.NoError(t, err)
	require.FileExists(t, cli)
	modelCalls, childCalls, shellCalls := make(
		chan ScriptCall,
		32,
	), make(
		chan ScriptCall,
		32,
	), make(
		chan ScriptCall,
		32,
	)
	inputCalls, queuedCalls := make(chan ScriptCall, 1), make(chan ScriptCall, 1)
	routes := map[string]chan ScriptCall{
		ModelPath:  modelCalls,
		ChildPath:  childCalls,
		ShellPath:  shellCalls,
		InputPath:  inputCalls,
		QueuedPath: queuedCalls,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A recycled loopback port can still attract requests for a previous listener.
		calls, known := routes[r.URL.Path]
		if !known || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		input, readErr := io.ReadAll(r.Body)
		if readErr != nil {
			http.Error(w, readErr.Error(), http.StatusBadRequest)
			return
		}
		reply := make(chan any, 1)
		call := ScriptCall{
			Path:     r.URL.Path,
			Session:  r.Header.Get("X-Fixture-Session"),
			Input:    input,
			Canceled: r.Context().Done(),
			reply:    reply,
		}
		select {
		case calls <- call:
		case <-r.Context().Done():
			return
		case <-t.Context().Done():
			return
		}
		select {
		case value := <-reply:
			w.Header().Set("Content-Type", "application/json")
			_ = json.MarshalWrite(w, value)
		case <-r.Context().Done():
		case <-t.Context().Done():
		}
	}))
	t.Cleanup(server.Close)

	provider := filepath.Join(dir, "scripted-provider.ts")
	require.NoError(t, os.WriteFile(provider, scriptedProvider, 0o600))
	extensions := fmt.Sprintf("[%q]", provider)
	command := ""
	if paired {
		command = os.Getenv("SUBFLEET_TEST_PI_BACKGROUND_TOOLS")
		if command == "" {
			command = filepath.Join(dir, "scripted-command.ts")
			require.NoError(t, os.WriteFile(command, scriptedCommand, 0o600))
		} else {
			command, err = filepath.Abs(command)
			require.NoError(t, err)
			require.FileExists(t, command)
		}
		extensions = fmt.Sprintf("[%q, %q]", provider, command)
	}
	binary := cli
	if reverse {
		binary = filepath.Join(dir, "reverse-extensions.mjs")
		require.NoError(t, os.WriteFile(binary, reverseExtensions, 0o700))
	}
	const baseConfig = `server: {port: 0, state_dir: state}
backends:
  root:
    type: pi
    bin: %q
    session_dir: native
    managed_extensions: %s
    extra_args: [--provider, subfleet-fixture]
  child:
    type: pi
    bin: %q
    session_dir: child-native
    extra_args: [--provider, subfleet-fixture, --no-extensions, --extension, %q]
agents:
  worker: {backend: child, model: scripted, description: Scripted worker, agents: [helper]}
  helper: {backend: child, model: scripted, description: Scripted helper}
orchestrator:
  agents: [worker]
  managed: {coding: {backend: root, model: scripted, max_wait_seconds: 1}}
`
	const memoryConfig = `server: {port: 0, state_dir: state}
memory: {enabled: true}
backends:
  root:
    type: pi
    bin: %q
    session_dir: native
    managed_extensions: %s
    extra_args: [--provider, subfleet-fixture]
  child:
    type: pi
    bin: %q
    session_dir: child-native
    extra_args: [--provider, subfleet-fixture, --no-extensions, --extension, %q]
agents:
  worker: {backend: child, model: scripted, description: Scripted worker, memory_scope: current}
  helper: {backend: child, model: scripted, description: Scripted helper}
orchestrator:
  agents: [worker, helper]
  managed: {coding: {backend: root, model: scripted, max_wait_seconds: 1}}
`
	cfgTemplate := baseConfig
	if memoryEnabled {
		cfgTemplate = memoryConfig
	}
	require.NoError(t, harness.WriteConfig(dir, fmt.Sprintf(cfgTemplate, binary, extensions, cli, provider)))
	spill := filepath.Join(dir, "spill")
	require.NoError(t, os.Mkdir(spill, 0o700))
	agentDir := filepath.Join(dir, "agent")
	require.NoError(t, os.Mkdir(agentDir, 0o700))
	const settings = `{"retry":{"enabled":true,"baseDelayMs":10,"maxRetries":1}}`
	require.NoError(t, os.WriteFile(filepath.Join(agentDir, "settings.json"), []byte(settings), 0o600))
	environment := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + dir,
		"XDG_CONFIG_HOME=" + filepath.Join(dir, "config"),
		"XDG_CACHE_HOME=" + filepath.Join(dir, "cache"),
		"PI_CODING_AGENT_DIR=" + agentDir,
		"PI_AGENT_SUITE_DIR=" + filepath.Join(
			dir,
			"suite",
		),
		"PI_OFFLINE=0",
		"PI_SKIP_VERSION_CHECK=1",
		"JITI_FS_CACHE=0",
		"GORACE=atexit_sleep_ms=0",
		"SUBFLEET_FIXTURE_URL=" + server.URL,
		"SUBFLEET_FIXTURE_PI=" + cli,
		"SUBFLEET_FIXTURE_COMMAND=" + command,
		"SUBFLEET_FIXTURE_SPILL_DIR=" + spill,
		"SUBFLEET_FIXTURE_MCP=" + filepath.Join(dir, "child-mcp.json"),
	}
	if coverage, ok := os.LookupEnv("SUBFLEET_TEST_CLIENT_COVERDIR"); ok {
		environment = append(environment, "GOCOVERDIR="+coverage)
	}
	const shell = `exec node -e 'fetch(process.env.SUBFLEET_FIXTURE_URL+"/shell",{method:"POST"})` +
		`.then(r=>r.json()).then(({output,code})=>{process.stdout.write(output);process.exitCode=code})'`
	return Scripted{
		ModelCalls:  modelCalls,
		ChildCalls:  childCalls,
		ShellCalls:  shellCalls,
		InputCalls:  inputCalls,
		QueuedCalls: queuedCalls,
		Command:     shell,
		SpillDir:    spill,
		Environment: environment,
	}
}
