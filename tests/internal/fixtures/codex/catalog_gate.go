//go:build integration

package codex

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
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
