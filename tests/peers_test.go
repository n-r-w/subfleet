//go:build integration

package tests

import (
	"os"
	"testing"

	"github.com/n-r-w/subfleet/tests/internal/fixtures/acp"
	"github.com/n-r-w/subfleet/tests/internal/fixtures/antigravity"
	"github.com/n-r-w/subfleet/tests/internal/fixtures/codex"
	quotafixture "github.com/n-r-w/subfleet/tests/internal/fixtures/quota"
)

// TestCodexFixturePeer dispatches the private app-server subprocess.
func TestCodexFixturePeer(t *testing.T) {
	if os.Getenv("CODEX_FIXTURE_PEER") != "1" {
		t.Skip("subprocess entry point")
	}
	t.Parallel()
	if os.Getenv("MANAGED_CLIENT") != "" {
		codex.RunManagedPeer(t)
		return
	}
	codex.RunPeer(t)
}

// TestAntigravityFixturePeer dispatches the private terminal peer subprocess.
func TestAntigravityFixturePeer(t *testing.T) {
	if os.Getenv("AGY_FIXTURE_PEER") != "1" {
		t.Skip("subprocess entry point")
	}
	t.Parallel()
	antigravity.RunPeer(t)
}

// TestAntigravityFixtureDecoy dispatches a decoy on the private terminal server.
func TestAntigravityFixtureDecoy(t *testing.T) {
	if os.Getenv("AGY_FIXTURE_DECOY") != "1" {
		t.Skip("subprocess entry point")
	}
	t.Parallel()
	antigravity.RunDecoy(t)
}

// TestAntigravityFixtureChild dispatches the child used to observe group termination.
func TestAntigravityFixtureChild(t *testing.T) {
	if os.Getenv(antigravity.ChildDispatchEnv) != "1" {
		t.Skip("subprocess entry point")
	}
	t.Parallel()
	antigravity.RunChild(t)
}

// TestACPFixturePeer dispatches the private standard ACP peer subprocess.
func TestACPFixturePeer(t *testing.T) {
	if os.Getenv(acp.PeerDispatchEnv) != "1" {
		t.Skip("subprocess entry point")
	}
	t.Parallel()
	acp.RunPeer(t)
}

// TestACPFixtureChild dispatches the detached child used to observe ACP process-tree teardown.
func TestACPFixtureChild(t *testing.T) {
	if os.Getenv(acp.ChildDispatchEnv) != "1" {
		t.Skip("subprocess entry point")
	}
	t.Parallel()
	acp.RunChild(t)
}

// TestACPAntigravityFixturePeer dispatches the controlled Antigravity ACP peer subprocess.
func TestACPAntigravityFixturePeer(t *testing.T) {
	if os.Getenv(acp.AntigravityPeerDispatchEnv) != "1" {
		t.Skip("subprocess entry point")
	}
	t.Parallel()
	acp.RunAntigravityPeer(t)
}

// TestCodexQuotaFixturePeer dispatches the controlled Codex quota probe and passive-push subprocess.
func TestCodexQuotaFixturePeer(t *testing.T) {
	if os.Getenv(quotafixture.CodexPeerDispatchEnv) != "1" {
		t.Skip("subprocess entry point")
	}
	t.Parallel()
	quotafixture.RunCodexPeer(t)
}
