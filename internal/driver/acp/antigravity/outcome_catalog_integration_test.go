//go:build integration

package antigravity

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestModelCatalogStartupError verifies detection of loadCodeAssist TLS handshake timeouts and logOffset filtering.
func TestModelCatalogStartupError(t *testing.T) {
	t.Parallel()

	// Arrange a diagnostic log file with non-matching lines first.
	logPath := filepath.Join(t.TempDir(), "agy.log")
	initial := "2026-12-11 INFO startup complete\n" +
		"2026-12-11 WARN :loadCodeAssist returned 503\n" +
		"2026-12-11 WARN unrelated TLS handshake timeout\n"
	require.NoError(t, os.WriteFile(logPath, []byte(initial), 0o600))

	// Act and assert non-matching entries, empty path, and missing files return nil.
	require.NoError(t, modelCatalogStartupError("", 0))
	require.NoError(t, modelCatalogStartupError(filepath.Join(t.TempDir(), "missing.log"), 0))
	require.NoError(t, modelCatalogStartupError(logPath, 0))

	// Arrange an appended matching :loadCodeAssist + TLS handshake timeout line.
	f, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = f.WriteString(
		"2026-12-11 ERROR POST https://example.test/v1:loadCodeAssist: net/http: TLS handshake timeout\n",
	)
	require.NoError(t, err)
	require.NoError(t, f.Close())

	// Act and assert reading from offset 0 reports the catalog TLS timeout.
	detected := modelCatalogStartupError(logPath, 0)
	require.Error(t, detected)
	require.Equal(t, modelCatalogTimeoutErr, detected.Error())

	// Arrange a new offset captured after the first failure, followed by a non-matching attempt line.
	info, err := os.Stat(logPath)
	require.NoError(t, err)
	offsetAfterFirstFailure := info.Size()

	f, err = os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = f.WriteString("2026-12-11 INFO second session/new without model option\n")
	require.NoError(t, err)
	require.NoError(t, f.Close())

	// Act and assert the older failure before logOffset is ignored on the next attempt.
	require.NoError(t, modelCatalogStartupError(logPath, offsetAfterFirstFailure))

	// Arrange a fresh matching failure appended after the second attempt's offset.
	info, err = os.Stat(logPath)
	require.NoError(t, err)
	offsetBeforeSecondFailure := info.Size()

	f, err = os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = f.WriteString("2026-12-11 ERROR :loadCodeAssist TLS handshake timeout again\n")
	require.NoError(t, err)
	require.NoError(t, f.Close())

	// Act and assert reading from the new offset detects the new failure.
	detectedAgain := modelCatalogStartupError(logPath, offsetBeforeSecondFailure)
	require.Error(t, detectedAgain)
	require.Equal(t, modelCatalogTimeoutErr, detectedAgain.Error())
}
