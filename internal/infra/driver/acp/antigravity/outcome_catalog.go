package antigravity

import (
	"errors"
	"strings"

	"github.com/n-r-w/subfleet/internal/infra/driver/common"
)

const (
	loadCodeAssistMarker      = ":loadCodeAssist"
	tlsHandshakeTimeoutMarker = "TLS handshake timeout"
	modelCatalogTimeoutErr    = "model catalog unavailable: TLS handshake timeout"
)

// modelCatalogStartupError reports a TLS timeout logged while Antigravity loads its model configuration.
func modelCatalogStartupError(logPath string, logOffset int64) error {
	for line := range strings.Lines(common.ReadLogTail(logPath, logOffset, 0)) {
		if strings.Contains(line, loadCodeAssistMarker) && strings.Contains(line, tlsHandshakeTimeoutMarker) {
			return errors.New(modelCatalogTimeoutErr)
		}
	}
	return nil
}
