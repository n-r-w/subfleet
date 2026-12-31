//go:build integration

package codex

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/n-r-w/subfleet/tests/internal/harness"
)

// Catalog releases let a case switch the effective model's image modality across launches.
const (
	catalogFIFO   = "managed-codex-catalog"
	catalogText   = "t"
	catalogVision = "v"
	catalogFail   = "f"
)

// managedLifecycleFile opts a case into the managed lifecycle peer and its full catalog.
const managedLifecycleFile = "managed-codex-lifecycle"

// Case-local catalog files and probe logs configure dynamic model discovery for workbench scenarios.
const (
	managedProbeCatalogFile = "managed-codex-probe.json"
	managedLiveCatalogFile  = "managed-codex-live-catalog.json"
	managedProbesDir        = "probes"
	managedCodexProbeLog    = "codex.log"
	managedCompletePrefix   = "complete:"
)

// managedCatalogSpec defines an optional dynamic model catalog or error reply for a case peer.
type managedCatalogSpec struct {
	// Error causes model/list to return a JSON-RPC error after expanding environment variables.
	Error string `json:"error"`
	// Models lists the selectable models returned by model/list.
	Models []managedCatalogModelSpec `json:"models"`
}

// managedCatalogModelSpec describes one model entry in a dynamic case catalog file.
type managedCatalogModelSpec struct {
	// Model is the model identifier reported to Subfleet.
	Model string `json:"model"`
	// Modalities lists supported input modalities such as text and image.
	Modalities []string `json:"modalities"`
	// Efforts lists supported reasoning effort levels.
	Efforts []string `json:"efforts"`
}

// loadManagedCatalogSpec reads an optional case-local catalog spec from CODEX_HOME.
func loadManagedCatalogSpec(t *testing.T, home, name string) (managedCatalogSpec, bool) {
	t.Helper()
	if home == "" {
		return managedCatalogSpec{
			Error:  "",
			Models: nil,
		}, false
	}
	raw, err := os.ReadFile(filepath.Join(home, name))
	if errors.Is(err, os.ErrNotExist) {
		return managedCatalogSpec{
			Error:  "",
			Models: nil,
		}, false
	}
	require.NoError(t, err)
	var spec managedCatalogSpec
	require.NoError(t, json.Unmarshal(raw, &spec))
	return spec, true
}

// managedCatalogSpecPayload converts a dynamic catalog spec into a model/list JSON-RPC result.
func managedCatalogSpecPayload(spec managedCatalogSpec) map[string]any {
	data := make([]any, 0, len(spec.Models))
	for _, m := range spec.Models {
		modalities := m.Modalities
		if len(modalities) == 0 {
			modalities = []string{"text"}
		}
		data = append(data, managedCatalogModel(m.Model, modalities, m.Efforts...))
	}
	return map[string]any{"data": data}
}

// managedCatalogSupports reports whether spec advertises the requested model and optional reasoning effort.
func managedCatalogSupports(spec managedCatalogSpec, model, effort string) bool {
	for _, m := range spec.Models {
		if m.Model != model {
			continue
		}
		return effort == "" || slices.Contains(m.Efforts, effort)
	}
	return false
}

// resolveManagedStartSelection validates an optional launch override against the case's live catalog file.
func resolveManagedStartSelection(
	t *testing.T,
	home string,
	params map[string]any,
) (model, effort, rejectReason string) {
	t.Helper()
	model, effort = managedFixtureModel, "high"
	liveSpec, hasLive := loadManagedCatalogSpec(t, home, managedLiveCatalogFile)
	if !hasLive {
		return model, effort, ""
	}
	reqModel, _ := params["model"].(string)
	if reqModel == "" {
		return model, effort, ""
	}
	reqEffort := ""
	if cfg, ok := params["config"].(map[string]any); ok {
		reqEffort, _ = cfg["model_reasoning_effort"].(string)
	}
	if !managedCatalogSupports(liveSpec, reqModel, reqEffort) {
		return "", "", "unsupported model " + reqModel
	}
	return reqModel, reqEffort, ""
}

// recordManagedProbe appends a marker line when the case prepared a probes observation directory.
func recordManagedProbe(t *testing.T, home string) {
	t.Helper()
	if home == "" {
		return
	}
	probesDir := filepath.Join(home, managedProbesDir)
	info, err := os.Stat(probesDir)
	if err != nil || !info.IsDir() {
		return
	}
	f, err := os.OpenFile(
		filepath.Join(probesDir, managedCodexProbeLog),
		os.O_CREATE|os.O_APPEND|os.O_WRONLY,
		0o600,
	)
	require.NoError(t, err)
	_, err = f.WriteString("probe\n")
	require.NoError(t, errors.Join(err, f.Close()))
}

// awaitCatalogGate blocks on the case's catalog FIFO when present and returns the release signal.
func awaitCatalogGate(t *testing.T, home string) (string, bool) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(home, catalogFIFO), os.O_RDWR, 0)
	if errors.Is(err, os.ErrNotExist) {
		return "", false
	}
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, f.Close()) })
	require.NoError(t, f.SetReadDeadline(time.Now().Add(harness.Timeout)))
	var signal [1]byte
	_, err = io.ReadFull(f, signal[:])
	require.NoError(t, err)
	return string(signal[:]), true
}

// managedFixtureModels name the two models used to exercise selection and image delivery.
const (
	managedFixtureModel   = "fixture"
	managedAlternateModel = "alt"
)

// openCatalogGate enables explicit model discovery releases for this case.
func (h *Fixture) openCatalogGate() error {
	path := filepath.Join(h.dir, catalogFIFO)
	if err := unix.Mkfifo(path, 0o600); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	h.t.Cleanup(func() { require.NoError(h.t, f.Close()) })
	h.catalogGate = f
	return nil
}

// ReleaseCatalog supplies one discovery reply, even if the native peer is still opening.
func (h *Fixture) ReleaseCatalog(_ context.Context, in struct {
	// Vision enables image input on the discovered model.
	Vision bool `json:"vision"`
	// Fail terminates discovery before the peer can accept input.
	Fail bool `json:"fail"`
},
) (any, error) {
	if h.catalogGate == nil {
		return nil, errors.New("managed Codex catalog gate was not prepared")
	}
	signal := catalogText
	if in.Fail {
		signal = catalogFail
	} else if in.Vision {
		signal = catalogVision
	}
	if err := h.catalogGate.SetWriteDeadline(time.Now().Add(harness.Timeout)); err != nil {
		return nil, err
	}
	_, err := h.catalogGate.WriteString(signal)
	return nil, err
}

// managedCatalog preserves the empty default unless the case requests a controlled catalog.
func managedCatalog(t *testing.T) map[string]any {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(os.Getenv("CODEX_HOME"), catalogFIFO), os.O_RDWR, 0)
	if errors.Is(err, os.ErrNotExist) {
		_, lifecycleErr := os.Stat(filepath.Join(os.Getenv("CODEX_HOME"), managedLifecycleFile))
		if errors.Is(lifecycleErr, os.ErrNotExist) {
			return map[string]any{"data": []any{}}
		}
		require.NoError(t, lifecycleErr)
		return map[string]any{"data": []any{
			managedCatalogModel(managedFixtureModel, []string{"text", "image"}, "high", "low"),
			managedCatalogModel(managedAlternateModel, []string{"text"}, "medium"),
		}}
	}
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, f.Close()) })
	require.NoError(t, f.SetReadDeadline(time.Now().Add(harness.Timeout)))
	var signal [1]byte
	_, err = io.ReadFull(f, signal[:])
	require.NoError(t, err)
	if string(signal[:]) == catalogFail {
		return nil
	}
	modalities := []string{"text"}
	if string(signal[:]) == catalogVision {
		modalities = append(modalities, "image")
	}
	return map[string]any{"data": []any{managedCatalogModel(managedFixtureModel, modalities, "high")}}
}

// managedCatalogModel encodes one model entry for a model/list reply.
func managedCatalogModel(model string, modalities []string, efforts ...string) map[string]any {
	supported := make([]map[string]string, 0, len(efforts))
	for _, effort := range efforts {
		supported = append(supported, map[string]string{"reasoningEffort": effort})
	}
	return map[string]any{"model": model, "inputModalities": modalities, "supportedReasoningEfforts": supported}
}
