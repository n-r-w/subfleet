package submission

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// Pi skill identity is private to the managed RPC adapter.
const (
	skillSource = "skill"
	skillPrefix = "/skill:"
)

// errPrivateWakeCommand identifies user input that targets the driver's cancel command.
var errPrivateWakeCommand = errors.New("cannot invoke the private Pi wake command")

// privateWake reports whether the first slash token targets the launch-private invocation.
func (m *managedSession) privateWake(text string) bool {
	return m.extension.WakeCommand != "" && strings.HasPrefix(text, "/") &&
		strings.Fields(text)[0][1:] == m.extension.WakeCommand
}

// nativeCommand describes one entry in the live get_commands inventory.
type nativeCommand struct {
	Name        string `json:"name"`        // Token without the slash.
	Source      string `json:"source"`      // Native origin.
	Description string `json:"description"` // Purpose shown in completion.
	SourceInfo  struct {
		Path string `json:"path"` // Loaded skill file when provided by Pi.
	} `json:"sourceInfo"` // Resource origin.
}

// skill requires both the correct source and an invocable name.
func (c nativeCommand) skill() bool {
	return c.Source == skillSource && strings.HasPrefix("/"+c.Name, skillPrefix) && len(c.Name) >= len(skillPrefix)
}

// nativeRegistry aggregates live model, thinking-level, and command discovery replies.
type nativeRegistry struct {
	Models   []nativeModel   `json:"models"`   // Available model descriptors.
	Levels   []string        `json:"levels"`   // Live thinking levels for the active model.
	Commands []nativeCommand `json:"commands"` // Includes templates and guarded extensions.
}

// verifyWake confirms that the reserved invocation belongs to exactly one extension entry.
func (r nativeRegistry) verifyWake(wake string) error {
	found := false
	for _, cmd := range r.Commands {
		if cmd.Name != wake || wake == "" {
			continue
		}
		if found || cmd.Source != extensionSource {
			return fmt.Errorf("conflicting private Pi wake command %q", wake)
		}
		found = true
	}
	if !found {
		return errors.New("private Pi wake command is missing")
	}
	return nil
}

// capabilities converts the discovered native inventory into a versioned chat capability snapshot.
func (r nativeRegistry) capabilities(state nativeState, revision int64, wake string) chat.Capabilities {
	// Pi echoes the user message, including base64 blocks, in its bounded output stream.
	const reservedBytes = 2 << 20
	const maxImageBytes = (framing.MaxFrameBytes - reservedBytes) / 4 * 3
	caps := chat.Capabilities{
		Compact:         true,
		ImageCounts:     map[string]int{state.Model.name(): state.Model.imageCount()},
		ImageBytes:      maxImageBytes,
		Revision:        revision,
		Steer:           false,
		SteerImages:     false,
		Effective:       mo.Some(state.selection()),
		Models:          nil,
		Commands:        nil,
		CommandsPending: false,
	}
	for _, m := range r.Models {
		if m.ID == "" || m.Provider == "" {
			continue
		}
		thinking := m.thinking()
		name := m.name()
		if name == state.Model.name() {
			// A partial picker entry must not erase live input evidence. Apply both sets of limits.
			if m.Input == nil {
				m.Input = state.Model.Input
			}
			caps.ImageCounts[name] = min(m.imageCount(), caps.ImageCounts[name])
			if len(r.Levels) > 0 {
				thinking = r.Levels
			}
		} else {
			caps.ImageCounts[name] = m.imageCount()
		}
		caps.Models = append(caps.Models, chat.Model{
			Name:      name,
			Thinking:  thinking,
			ModelOnly: len(thinking) == 0,
		})
	}
	counts := make(map[string]int)
	for _, cmd := range r.Commands {
		counts[cmd.Name]++
	}
	for _, cmd := range r.Commands {
		if cmd.Name == "" || cmd.Name == wake || cmd.Name == mcpCommand || counts[cmd.Name] != 1 {
			continue
		}
		kind := chat.Standalone
		switch {
		case cmd.skill():
			kind = chat.PromptBound
		case cmd.Source != extensionSource:
			continue
		}
		caps.Commands = append(caps.Commands, chat.Command{
			Name:        "/" + cmd.Name,
			Source:      cmd.Source,
			Description: cmd.Description,
			Kind:        kind,
		})
	}
	return caps
}

// checkManagedCommands checks each original message before grouping can hide a slash.
func (r nativeRegistry) checkManagedCommands(input uc.Input) error {
	if _, err := r.checkPrompt(input.Text, len(input.Trailing) > 0); err != nil {
		return err
	}
	for _, m := range input.Trailing {
		if _, err := r.checkPrompt(m.Text, true); err != nil {
			return err
		}
	}
	return nil
}

// checkPrompt returns the verified native skill, or an empty entry for ordinary text.
func (r nativeRegistry) checkPrompt(text string, grouped bool) (nativeCommand, error) {
	if !strings.HasPrefix(text, "/") {
		return nativeCommand{}, nil
	}
	token := strings.Fields(text)[0]
	var skill nativeCommand
	for _, cmd := range r.Commands {
		if cmd.Name != token[1:] {
			continue
		}
		if !cmd.skill() || skill.skill() {
			return nativeCommand{}, errors.New("submit Pi commands explicitly")
		}
		skill = cmd
	}
	if !skill.skill() {
		if strings.HasPrefix(text, skillPrefix) {
			return nativeCommand{}, chat.ErrStalePrompt
		}
		if r.Commands == nil {
			return nativeCommand{}, errors.New("backend Pi command inventory unavailable")
		}
		return nativeCommand{}, nil
	}
	// Pi splits skill arguments only on a literal space. A newline would pass through raw.
	if grouped || len(text) > len(token) && text[len(token)] != ' ' {
		return nativeCommand{}, errors.New("use a skill at the start of its own prompt followed by a space")
	}
	// Pi caches its inventory even when the backing file has disappeared.
	if path := skill.SourceInfo.Path; path != "" {
		if _, err := os.ReadFile(path); err != nil { //nolint:gosec // Only the live Pi registry supplies this path.
			return nativeCommand{}, fmt.Errorf("skill %s unavailable: %w", token, err)
		}
	}
	return skill, nil
}

// matchesExpansion checks the Pi skill wrapper and trimmed arguments before accepting queue evidence.
func matchesExpansion(text, path, expanded string) bool {
	const (
		start    = "<skill name=\""
		location = "\" location=\""
		end      = "\n</skill>"
	)
	token, args, _ := strings.Cut(text, " ")
	header, body, ok := strings.Cut(expanded, "\n")
	prefix := start + strings.TrimPrefix(token, skillPrefix) + location
	if !ok || !strings.HasPrefix(header, prefix) || !strings.HasSuffix(header, "\">") {
		return false
	}
	file := strings.TrimSuffix(strings.TrimPrefix(header, prefix), "\">")
	if file == "" || path != "" && file != path {
		return false
	}
	_, tail, ok := strings.Cut(body, end)
	args = strings.TrimSpace(args)
	if args != "" {
		args = "\n\n" + args
	}
	return ok && tail == args
}
