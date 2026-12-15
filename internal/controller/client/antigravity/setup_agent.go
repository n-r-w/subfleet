package antigravity

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/n-r-w/subfleet/internal/controller/client"
)

const (
	// agentsSubDir is Antigravity's custom agent definitions directory under the config directory.
	agentsSubDir = "agents"

	// agentFileExtension is the filename extension for Antigravity custom agent definitions.
	agentFileExtension = ".md"

	// defaultOrchestratorAgentName is the fallback agent filename when config does not specify one.
	defaultOrchestratorAgentName = "subfleet"

	// orchestratorFrontMatterDelimiter frames Antigravity YAML frontmatter blocks.
	orchestratorFrontMatterDelimiter = "---\n"

	// orchestratorOwnershipMarker identifies agent files managed by subfleet setup.
	orchestratorOwnershipMarker = "<!-- managed by subfleet setup; do not edit manually -->"
)

// orchestratorFrontMatter represents the YAML header of an Antigravity orchestrator agent file.
type orchestratorFrontMatter struct {
	Name        string    `yaml:"name"`
	Description string    `yaml:"description"`
	MainAgent   bool      `yaml:"mainAgent"`
	Subagent    bool      `yaml:"subagent"`
	Tools       *[]string `yaml:"tools,omitempty"`
}

// plannedAgentInstall holds pre-validated install state for an orchestrator agent file.
type plannedAgentInstall struct {
	path     string
	original []byte
	rendered []byte
	existed  bool
}

// plannedAgentUninstall holds pre-validated uninstall state for managed orchestrator agent files.
type plannedAgentUninstall struct {
	managedPaths []string
	targetPath   string
	configured   bool
}

// renderOrchestratorAgent formats an Antigravity agent Markdown definition with ownership marker.
func renderOrchestratorAgent(agent client.OrchestratorAgent) (string, error) {
	var tools *[]string
	if configuredTools, ok := agent.Tools.Get(); ok {
		copied := append([]string{}, configuredTools...)
		tools = &copied
	}
	matter := orchestratorFrontMatter{
		Name:        agent.Name,
		Description: agent.Description,
		MainAgent:   true,
		Subagent:    false,
		Tools:       tools,
	}
	header, err := yaml.Marshal(matter)
	if err != nil {
		return "", fmt.Errorf("encode Antigravity orchestrator agent header: %w", err)
	}
	content := orchestratorFrontMatterDelimiter + string(header) + orchestratorFrontMatterDelimiter +
		orchestratorOwnershipMarker + "\n"
	if body := strings.TrimSpace(agent.Body); body != "" {
		content += "\n" + body + "\n"
	}
	return content, nil
}

// hasOwnershipMarker reports whether content contains the exact Subfleet setup ownership marker line.
func hasOwnershipMarker(content []byte) bool {
	for line := range strings.SplitSeq(string(content), "\n") {
		if strings.TrimSuffix(line, "\r") == orchestratorOwnershipMarker {
			return true
		}
	}
	return false
}

// orchestratorAgentPath returns the target Markdown path for an orchestrator agent name.
func orchestratorAgentPath(configDir, name string) string {
	return filepath.Join(configDir, agentsSubDir, name+agentFileExtension)
}

// prepareOrchestratorAgentInstall validates target ownership and renders the agent file before any writes.
func prepareOrchestratorAgentInstall(configDir string, agent client.OrchestratorAgent) (plannedAgentInstall, error) {
	path := orchestratorAgentPath(configDir, agent.Name)
	var (
		original []byte
		existed  bool
	)
	info, statErr := os.Lstat(path)
	switch {
	case statErr == nil:
		if !info.Mode().IsRegular() {
			return plannedAgentInstall{}, fmt.Errorf(
				"agent file %s is not a regular file managed by Subfleet; remove or rename it, "+
					"or set a different orchestrator.agent_name",
				path,
			)
		}
		data, readErr := os.ReadFile(path) //nolint:gosec // Path is within resolved client config dir.
		if readErr != nil {
			return plannedAgentInstall{}, fmt.Errorf("read %s: %w", path, readErr)
		}
		if !hasOwnershipMarker(data) {
			return plannedAgentInstall{}, fmt.Errorf(
				"agent file %s exists and is not managed by Subfleet; remove or rename it, "+
					"or set a different orchestrator.agent_name",
				path,
			)
		}
		original = data
		existed = true
	case errors.Is(statErr, os.ErrNotExist):
		existed = false
	default:
		return plannedAgentInstall{}, fmt.Errorf("stat %s: %w", path, statErr)
	}

	rendered, err := renderOrchestratorAgent(agent)
	if err != nil {
		return plannedAgentInstall{}, err
	}
	return plannedAgentInstall{
		path:     path,
		original: original,
		rendered: []byte(rendered),
		existed:  existed,
	}, nil
}

// prepareOrchestratorAgentUninstall checks target conflict and discovers all Subfleet-managed agent files.
func prepareOrchestratorAgentUninstall(configDir string, opts client.SetupOptions) (plannedAgentUninstall, error) {
	targetPath := orchestratorAgentPath(configDir, resolveUninstallTargetName(opts))
	if err := validateUninstallTarget(targetPath); err != nil {
		return plannedAgentUninstall{}, err
	}

	managedPaths, err := discoverManagedAgentFiles(filepath.Join(configDir, agentsSubDir))
	if err != nil {
		return plannedAgentUninstall{}, err
	}

	return plannedAgentUninstall{
		managedPaths: managedPaths,
		targetPath:   targetPath,
		configured:   opts.OrchestratorAgent.IsPresent(),
	}, nil
}

// resolveUninstallTargetName determines the target agent name checked for foreign-file conflict on uninstall.
func resolveUninstallTargetName(opts client.SetupOptions) string {
	if agent, ok := opts.OrchestratorAgent.Get(); ok && strings.TrimSpace(agent.Name) != "" {
		return agent.Name
	}
	return defaultOrchestratorAgentName
}

// validateUninstallTarget fails when targetPath exists without Subfleet's ownership marker.
func validateUninstallTarget(targetPath string) error {
	info, statErr := os.Lstat(targetPath)
	switch {
	case statErr == nil:
		if !info.Mode().IsRegular() {
			return fmt.Errorf("refusing to remove %s: file is not a regular file managed by Subfleet", targetPath)
		}
		data, readErr := os.ReadFile(targetPath) //nolint:gosec // Path is within resolved client config dir.
		if readErr != nil {
			return fmt.Errorf("read %s: %w", targetPath, readErr)
		}
		if !hasOwnershipMarker(data) {
			return fmt.Errorf(
				"refusing to remove %s: file is not managed by Subfleet; remove or rename it manually, "+
					"or set a different orchestrator.agent_name",
				targetPath,
			)
		}
		return nil
	case errors.Is(statErr, os.ErrNotExist):
		return nil
	default:
		return fmt.Errorf("stat %s: %w", targetPath, statErr)
	}
}

// discoverManagedAgentFiles returns sorted regular Markdown files in agentsDir carrying the ownership marker.
func discoverManagedAgentFiles(agentsDir string) ([]string, error) {
	entries, err := os.ReadDir(agentsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read %s: %w", agentsDir, err)
	}

	var managedPaths []string
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), agentFileExtension) {
			continue
		}
		candidate := filepath.Join(agentsDir, entry.Name())
		data, readErr := os.ReadFile(candidate) //nolint:gosec // Direct child of resolved agentsDir.
		if readErr != nil {
			return nil, fmt.Errorf("read %s: %w", candidate, readErr)
		}
		if hasOwnershipMarker(data) {
			managedPaths = append(managedPaths, candidate)
		}
	}
	return managedPaths, nil
}

// applyOrchestratorAgentUninstall removes discovered managed agent files or reports dry-run/unchanged status.
func applyOrchestratorAgentUninstall(plan plannedAgentUninstall, dryRun bool, out io.Writer) error {
	if len(plan.managedPaths) == 0 {
		if plan.configured {
			reportAction(out, plan.targetPath, actionUnchanged, dryRun)
		}
		return nil
	}
	for _, path := range plan.managedPaths {
		if dryRun {
			reportAction(out, path, actionRemove, true)
			continue
		}
		if err := os.Remove(path); err != nil {
			return fmt.Errorf("remove %s: %w", path, err)
		}
		reportAction(out, path, actionRemove, false)
	}
	return nil
}
