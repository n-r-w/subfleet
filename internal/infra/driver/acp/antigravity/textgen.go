package antigravity

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	policy "github.com/n-r-w/subfleet/internal/domain/config"
	infraag "github.com/n-r-w/subfleet/internal/infra/antigravity"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/submission"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
)

// Filename template, description, and log stem for isolated one-shot Antigravity text generation runs.
const (
	textGenAgentPattern     = "subfleet-titlegen-*" + infraag.DefinitionExtension
	textGenAgentDescription = "Isolated one-shot text generation without tools."
	textGenLogStem          = "textgen"
)

// textGenSession owns one-shot Antigravity diagnostic log and ephemeral tools:[] agent definition cleanup.
type textGenSession struct {
	// base reuses Antigravity turn filtering, stream prefix holding, and outcome classification.
	base *launchSession
	// agentName is the ephemeral agent identifier passed via --agent.
	agentName string
	// agentPath is the unique .md definition file removed when this run finishes.
	agentPath string
}

// One-shot Antigravity sessions implement base ACP session hooks and warning-prefix stream filtering.
var (
	_ acp.Session      = (*textGenSession)(nil)
	_ acp.StreamFilter = (*textGenSession)(nil)
)

// LaunchArgs builds agy acp CLI arguments without --dangerously-skip-permissions.
func (s *textGenSession) LaunchArgs() ([]string, error) {
	return buildTextGenLaunchArgs(s.base.ctx, s.agentName, s.base.logPath)
}

// BeforeTurn snapshots the private diagnostic log byte offset before dispatching the one-shot prompt.
func (s *textGenSession) BeforeTurn() {
	s.base.BeforeTurn()
}

// StreamPrefix holds back potential warning lines until full block classification.
func (s *textGenSession) StreamPrefix(text string) int {
	return s.base.StreamPrefix(text)
}

// NewBlockFilter constructs the turn-scoped Antigravity notice filter.
func (s *textGenSession) NewBlockFilter() updates.BlockFilter {
	return s.base.NewBlockFilter()
}

// ClassifyTurn classifies the one-shot turn outcome using filtered text and the private diagnostic log.
func (s *textGenSession) ClassifyTurn(in submission.TurnInput) submission.TurnOutcome {
	return s.base.ClassifyTurn(in)
}

// Close removes only the ephemeral agent definition and private diagnostic log created by this run.
func (s *textGenSession) Close() error {
	var agentErr error
	if s.agentPath != "" {
		if err := os.Remove(s.agentPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			agentErr = fmt.Errorf("remove Antigravity one-shot agent file %q: %w", s.agentPath, err)
		}
	}
	return errors.Join(agentErr, s.base.Close())
}

// ValidateTextGen rejects Antigravity launches whose extra_args or settings conflict with isolated one-shot runs.
func (p *profile) ValidateTextGen(backend policy.Backend) error {
	if err := validateTextGenExtraArgs(backend.ExtraArgs); err != nil {
		return err
	}
	if _, err := p.AgentsDir(backend.Settings); err != nil {
		return err
	}
	return nil
}

// PrepareTextGen allocates a private diagnostic log and a disjoint ephemeral tools:[] agent definition file.
func (p *profile) PrepareTextGen(ctx acp.LaunchContext) (acp.Session, error) {
	if err := validateTextGenExtraArgs(ctx.Snapshot.ExtraArgs); err != nil {
		return nil, err
	}
	agentsDir, err := p.AgentsDir(ctx.Snapshot.BackendSettings)
	if err != nil {
		return nil, err
	}
	agentName, agentPath, err := createEphemeralNoToolsAgent(agentsDir)
	if err != nil {
		return nil, err
	}
	logPath, logCleanup, err := prepareLogFile(p.logsDir, textGenLogStem)
	if err != nil {
		_ = os.Remove(agentPath)
		return nil, err
	}
	return &textGenSession{
		base: &launchSession{
			ctx:           ctx,
			logPath:       logPath,
			logCleanup:    logCleanup,
			logOffset:     0,
			openLogOffset: 0,
			rawTexts:      nil,
			keptTexts:     nil,
			blockFences: fenceTracker{
				char:   0,
				length: 0,
			},
			verificationRetry:         defaultVerificationRetry(),
			lastTransientVerification: false,
		},
		agentName: agentName,
		agentPath: agentPath,
	}, nil
}

// validateTextGenExtraArgs rejects transport flags and one-shot conflicting flags before the "--" delimiter.
func validateTextGenExtraArgs(extraArgs []string) error {
	if err := validateExtraArgs(extraArgs); err != nil {
		return err
	}
	if hasFlag(extraArgs, agentFlag) {
		return fmt.Errorf("extra_args flag %q is not allowed for Antigravity one-shot text generation", agentFlag)
	}
	if hasFlag(extraArgs, skipPermsFlag) {
		return fmt.Errorf("extra_args flag %q is not allowed for Antigravity one-shot text generation", skipPermsFlag)
	}
	return nil
}

// createEphemeralNoToolsAgent atomically creates a unique tools:[] Markdown definition inside agentsDir.
func createEphemeralNoToolsAgent(agentsDir string) (agentName, agentPath string, err error) {
	if mkdirErr := os.MkdirAll(agentsDir, logDirPerm); mkdirErr != nil {
		return "", "", fmt.Errorf("create Antigravity agents directory %q: %w", agentsDir, mkdirErr)
	}
	file, err := os.CreateTemp(agentsDir, textGenAgentPattern)
	if err != nil {
		return "", "", fmt.Errorf("create Antigravity one-shot agent file in %q: %w", agentsDir, err)
	}
	agentPath = filepath.Clean(file.Name())
	cleanup := func() {
		_ = file.Close()
		_ = os.Remove(agentPath)
	}
	agentName = strings.TrimSuffix(filepath.Base(agentPath), infraag.DefinitionExtension)
	emptyTools := []string{}
	content, err := infraag.RenderAgentDefinition(infraag.AgentDefinition{
		Name:          agentName,
		Description:   textGenAgentDescription,
		Tools:         &emptyTools,
		HeaderComment: "",
		Body:          "",
	})
	if err != nil {
		cleanup()
		return "", "", err
	}
	if chmodErr := file.Chmod(logFilePerm); chmodErr != nil {
		cleanup()
		return "", "", fmt.Errorf("set Antigravity one-shot agent file mode %q: %w", agentPath, chmodErr)
	}
	if _, writeErr := file.WriteString(content); writeErr != nil {
		cleanup()
		return "", "", fmt.Errorf("write Antigravity one-shot agent file %q: %w", agentPath, writeErr)
	}
	if closeErr := file.Close(); closeErr != nil {
		_ = os.Remove(agentPath)
		return "", "", fmt.Errorf("close Antigravity one-shot agent file %q: %w", agentPath, closeErr)
	}
	return agentName, agentPath, nil
}
