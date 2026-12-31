package submission

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/infra/driver/common"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/launch"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
)

// CatalogProbeTimeout and wire constants govern stateless Pi model catalog probing.
const (
	CatalogProbeTimeout = 15 * time.Second
	probeProcessName    = "Pi"
	probeProtocolName   = "RPC"
	probeRequestID      = "1"
	probeCloseWarnMsg   = "Pi catalog probe process teardown failed"
	probeCloseErrKey    = "error"
)

// probeOutcome carries the matched JSONL response line or terminal I/O error from the probe reader.
type probeOutcome struct {
	// line holds the matched get_available_models response frame.
	line []byte
	// err holds any process write, read, or premature exit error.
	err error
}

// ProbeCatalog queries available models from a bare Pi RPC process without creating session state.
func ProbeCatalog(
	ctx context.Context,
	executable string,
	env map[string]string,
	extraArgs []string,
	model string,
) (chat.CatalogSnapshot, error) {
	probeArgs := launch.BuildProbeArgs(extraArgs, model)
	process, err := proc.StartProcess(ctx, probeProcessName, probeProtocolName, executable, "", probeArgs, env, nil)
	if err != nil {
		if process != nil {
			err = errors.Join(err, process.Close())
		}
		return chat.CatalogSnapshot{}, RedactError(err, "", env, extraArgs)
	}
	readCh := make(chan probeOutcome, 1)
	go func() {
		readCh <- exchangeProbe(ctx, process)
	}()

	var (
		outcome  probeOutcome
		closeErr error
	)
	select {
	case outcome = <-readCh:
		closeErr = process.Close()
	case <-ctx.Done():
		closeErr = process.Close()
		<-readCh
		stderr := RedactDiagnostic(strings.TrimSpace(process.Stderr()), "", env, extraArgs)
		cancelErr := joinDiagnostic(ctx.Err(), stderr)
		if closeErr != nil {
			cancelErr = errors.Join(cancelErr, RedactError(closeErr, "", env, extraArgs))
		}
		return chat.CatalogSnapshot{}, cancelErr
	}
	stderr := RedactDiagnostic(strings.TrimSpace(process.Stderr()), "", env, extraArgs)
	if outcome.err != nil {
		probeErr := RedactError(outcome.err, "", env, extraArgs)
		if stderr != "" && !strings.Contains(probeErr.Error(), stderr) {
			probeErr = joinDiagnostic(probeErr, stderr)
		}
		if closeErr != nil {
			probeErr = errors.Join(probeErr, RedactError(closeErr, "", env, extraArgs))
		}
		return chat.CatalogSnapshot{}, probeErr
	}
	snap, decodeErr := decodeProbeResponse(outcome.line)
	if decodeErr != nil {
		probeErr := RedactError(decodeErr, "", env, extraArgs)
		if stderr != "" && !strings.Contains(probeErr.Error(), stderr) {
			probeErr = joinDiagnostic(probeErr, stderr)
		}
		if closeErr != nil {
			probeErr = errors.Join(probeErr, RedactError(closeErr, "", env, extraArgs))
		}
		return chat.CatalogSnapshot{}, probeErr
	}
	if closeErr != nil {
		slog.WarnContext(ctx, probeCloseWarnMsg, probeCloseErrKey, RedactError(closeErr, "", env, extraArgs))
	}
	return snap, nil
}

// exchangeProbe writes get_available_models and reads stdout until the matching response frame arrives.
func exchangeProbe(ctx context.Context, process *proc.Process) probeOutcome {
	req := framing.Command{
		Type:              getModels,
		ID:                probeRequestID,
		Message:           nil,
		Images:            nil,
		Provider:          "",
		ModelID:           "",
		Level:             "",
		StreamingBehavior: "",
	}
	frame, err := json.Marshal(req)
	if err != nil {
		return probeOutcome{
			line: nil,
			err:  fmt.Errorf("encode Pi %s probe: %w", getModels, err),
		}
	}
	frame = append(frame, '\n')
	if _, writeErr := process.Input.Write(frame); writeErr != nil {
		return probeOutcome{
			line: nil,
			err:  process.ExitCause(ctx, writeErr),
		}
	}
	for line, readErr := range common.StdoutLines(process.Output) {
		if readErr != nil {
			return probeOutcome{
				line: nil,
				err:  process.ExitCause(ctx, readErr),
			}
		}
		record, ok := framing.DecodeEnvelope(line)
		if !ok || record.Type != framing.EventResponse || record.ID != probeRequestID {
			continue
		}
		return probeOutcome{
			line: slices.Clone(line),
			err:  nil,
		}
	}
	exitErr := process.ExitCause(ctx, nil)
	if exitErr == nil {
		exitErr = errors.New("pi catalog probe exited without responding")
	}
	return probeOutcome{
		line: nil,
		err:  exitErr,
	}
}

// decodeProbeResponse validates the get_available_models RPC reply and projects it to a CatalogSnapshot.
func decodeProbeResponse(line []byte) (chat.CatalogSnapshot, error) {
	if ackErr := decodeAcknowledgment(line, "", getModels, false); ackErr != nil {
		return chat.CatalogSnapshot{}, fmt.Errorf("run Pi %s: %w", getModels, ackErr)
	}
	var envelope struct {
		// Data carries the raw get_available_models payload object.
		Data jsontext.Value `json:"data"`
	}
	if err := json.Unmarshal(line, &envelope); err != nil {
		return chat.CatalogSnapshot{}, fmt.Errorf("decode Pi %s: %w", getModels, err)
	}
	var payload struct {
		// Models lists available model descriptors returned by Pi.
		Models []nativeModel `json:"models"`
	}
	if err := json.Unmarshal(envelope.Data, &payload); err != nil {
		return chat.CatalogSnapshot{}, fmt.Errorf("decode Pi %s: %w", getModels, err)
	}
	return catalogFromModels(payload.Models)
}

// catalogFromModels converts Pi model descriptors into an authoritative CatalogSnapshot.
func catalogFromModels(native []nativeModel) (chat.CatalogSnapshot, error) {
	models := make([]chat.Model, 0, len(native))
	images := make(map[string]chat.ImageLimits, len(native))
	for _, m := range native {
		if m.ID == "" || m.Provider == "" {
			continue
		}
		name := m.name()
		thinking := m.thinking()
		images[name] = m.imageLimits()
		models = append(models, chat.Model{
			Name:      name,
			Thinking:  thinking,
			ModelOnly: len(thinking) == 0,
		})
	}
	if len(models) == 0 {
		return chat.CatalogSnapshot{}, errors.New("pi catalog probe returned no models")
	}
	return chat.CatalogSnapshot{
		Models:     models,
		Images:     images,
		ImageKnown: true,
	}, nil
}
