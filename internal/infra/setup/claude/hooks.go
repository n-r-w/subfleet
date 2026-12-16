package claude

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"

	infrasetup "github.com/n-r-w/subfleet/internal/infra/setup"
	claudeuc "github.com/n-r-w/subfleet/internal/usecase/setup/claude"
)

const (
	// hooksRootKey is the top-level hooks map key in Claude Code's settings.json.
	hooksRootKey = "hooks"

	// hookCommandType is Claude Code's shell command hook handler type.
	hookCommandType = "command"
)

// claudeHookGroup represents one matcher group inside an event array of Claude Code's settings.json.
type claudeHookGroup struct {
	Matcher string              `json:"matcher,omitempty"`
	Hooks   []claudeCommandHook `json:"hooks"`
}

// claudeCommandHook represents one shell command hook handler in Claude Code's settings.json.
type claudeCommandHook struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
}

// rawHookHandler inspects the type and command of an existing hook handler entry.
type rawHookHandler struct {
	Type    string `json:"type"`
	Command string `json:"command"`
}

// PlanHooksInstall reads settings.json and computes updated bytes with Subfleet hooks upserted.
func (*Store) PlanHooksInstall(path string, spec claudeuc.HooksInstallSpec) (claudeuc.FilePlan, error) {
	original, existed, err := readOptionalFile(path)
	if err != nil {
		return claudeuc.FilePlan{}, err
	}
	plan, err := planHooksInstall(path, original, existed, spec)
	if err != nil {
		return claudeuc.FilePlan{}, err
	}
	plan.Path = path
	return plan, nil
}

// PlanHooksUninstall reads settings.json and computes updated bytes with Subfleet hooks removed.
func (*Store) PlanHooksUninstall(path string, spec claudeuc.HooksUninstallSpec) (claudeuc.FilePlan, error) {
	original, existed, err := readOptionalFile(path)
	if err != nil {
		return claudeuc.FilePlan{}, err
	}
	plan, err := planHooksUninstall(path, original, existed, spec)
	if err != nil {
		return claudeuc.FilePlan{}, err
	}
	plan.Path = path
	return plan, nil
}

// planHooksInstall computes updated settings.json bytes with Subfleet hooks updated in-place or appended.
func planHooksInstall(
	fileName string,
	original []byte,
	existed bool,
	spec claudeuc.HooksInstallSpec,
) (claudeuc.FilePlan, error) {
	doc, err := parseJSONObject(fileName, original)
	if err != nil {
		return claudeuc.FilePlan{}, err
	}
	hooksMap, err := readHooksMap(fileName, doc)
	if err != nil {
		return claudeuc.FilePlan{}, err
	}

	for _, hook := range spec.Hooks {
		desired, marshalErr := marshalHookGroup(buildHookGroup(hook))
		if marshalErr != nil {
			return claudeuc.FilePlan{}, marshalErr
		}
		if upsertErr := upsertEventHookGroup(
			fileName, hooksMap, hook.EventKey, hook.MatchSubcmd, desired,
		); upsertErr != nil {
			return claudeuc.FilePlan{}, upsertErr
		}
	}

	hooksRaw, err := json.Marshal(hooksMap, json.Deterministic(true))
	if err != nil {
		return claudeuc.FilePlan{}, fmt.Errorf("encode %s map: %w", hooksRootKey, err)
	}
	doc[hooksRootKey] = jsontext.Value(hooksRaw)

	updated, err := marshalFormattedJSON(doc)
	if err != nil {
		return claudeuc.FilePlan{}, fmt.Errorf("format %s: %w", fileName, err)
	}
	return claudeuc.FilePlan{
		Path:    fileName,
		Existed: existed,
		Changed: !existed || !bytes.Equal(original, updated),
		Updated: updated,
	}, nil
}

// planHooksUninstall computes updated settings.json bytes with all Subfleet hook handlers removed.
func planHooksUninstall(
	fileName string,
	original []byte,
	existed bool,
	spec claudeuc.HooksUninstallSpec,
) (claudeuc.FilePlan, error) {
	if !existed {
		return claudeuc.FilePlan{
			Path:    fileName,
			Existed: false,
			Changed: false,
			Updated: nil,
		}, nil
	}
	doc, err := parseJSONObject(fileName, original)
	if err != nil {
		return claudeuc.FilePlan{}, err
	}
	if _, hasHooks := doc[hooksRootKey]; !hasHooks {
		return claudeuc.FilePlan{
			Path:    fileName,
			Existed: true,
			Changed: false,
			Updated: nil,
		}, nil
	}
	hooksMap, err := readHooksMap(fileName, doc)
	if err != nil {
		return claudeuc.FilePlan{}, err
	}

	removedAny := false
	for _, event := range spec.Events {
		removed, rmErr := removeEventSubfleetHooks(fileName, hooksMap, event.EventKey, event.MatchSubcmd)
		if rmErr != nil {
			return claudeuc.FilePlan{}, rmErr
		}
		if removed {
			removedAny = true
		}
	}
	if !removedAny {
		return claudeuc.FilePlan{
			Path:    fileName,
			Existed: true,
			Changed: false,
			Updated: nil,
		}, nil
	}

	if len(hooksMap) == 0 {
		delete(doc, hooksRootKey)
	} else {
		hooksRaw, marshalErr := json.Marshal(hooksMap, json.Deterministic(true))
		if marshalErr != nil {
			return claudeuc.FilePlan{}, fmt.Errorf("encode %s map: %w", hooksRootKey, marshalErr)
		}
		doc[hooksRootKey] = jsontext.Value(hooksRaw)
	}

	updated, err := marshalFormattedJSON(doc)
	if err != nil {
		return claudeuc.FilePlan{}, fmt.Errorf("format %s: %w", fileName, err)
	}
	return claudeuc.FilePlan{
		Path:    fileName,
		Existed: true,
		Changed: true,
		Updated: updated,
	}, nil
}

// buildHookGroup converts a use-case HookSpec into Claude Code's settings.json matcher group DTO.
func buildHookGroup(spec claudeuc.HookSpec) claudeHookGroup {
	cmd := infrasetup.ShellQuoteCommand(spec.BinaryPath)
	if len(spec.Args) > 0 {
		cmd += " " + strings.Join(spec.Args, " ")
	}
	return claudeHookGroup{
		Matcher: spec.Matcher,
		Hooks: []claudeCommandHook{
			{
				Type:    hookCommandType,
				Command: cmd,
				Timeout: spec.Timeout,
			},
		},
	}
}

// upsertEventHookGroup updates the first Subfleet-only group in-place, strips duplicates/mixed entries, or appends.
func upsertEventHookGroup(
	fileName string,
	hooksMap map[string]jsontext.Value,
	eventKey, subcmd string,
	desiredGroup jsontext.Value,
) error {
	groups, err := readEventGroups(fileName, hooksMap, eventKey)
	if err != nil {
		return err
	}
	out := make([]jsontext.Value, 0, len(groups)+1)
	replaced := false
	for _, rawGroup := range groups {
		cleaned, matched, dropped, cleanErr := stripSubfleetFromGroup(rawGroup, subcmd)
		if cleanErr != nil {
			return fmt.Errorf("parse %s group in %s: %w", eventKey, fileName, cleanErr)
		}
		if !matched {
			out = append(out, rawGroup)
			continue
		}
		if dropped {
			if !replaced {
				out = append(out, desiredGroup)
				replaced = true
			}
			continue
		}
		out = append(out, cleaned)
	}
	if !replaced {
		out = append(out, desiredGroup)
	}
	encoded, err := json.Marshal(out, json.Deterministic(true))
	if err != nil {
		return fmt.Errorf("encode %s groups: %w", eventKey, err)
	}
	hooksMap[eventKey] = jsontext.Value(encoded)
	return nil
}

// removeEventSubfleetHooks strips all Subfleet handlers for eventKey and deletes the event key when empty.
func removeEventSubfleetHooks(
	fileName string,
	hooksMap map[string]jsontext.Value,
	eventKey, subcmd string,
) (bool, error) {
	if _, ok := hooksMap[eventKey]; !ok {
		return false, nil
	}
	groups, err := readEventGroups(fileName, hooksMap, eventKey)
	if err != nil {
		return false, err
	}
	out := make([]jsontext.Value, 0, len(groups))
	removedAny := false
	for _, rawGroup := range groups {
		cleaned, matched, dropped, cleanErr := stripSubfleetFromGroup(rawGroup, subcmd)
		if cleanErr != nil {
			return false, fmt.Errorf("parse %s group in %s: %w", eventKey, fileName, cleanErr)
		}
		if !matched {
			out = append(out, rawGroup)
			continue
		}
		removedAny = true
		if !dropped {
			out = append(out, cleaned)
		}
	}
	if !removedAny {
		return false, nil
	}
	if len(out) == 0 {
		delete(hooksMap, eventKey)
		return true, nil
	}
	encoded, err := json.Marshal(out, json.Deterministic(true))
	if err != nil {
		return false, fmt.Errorf("encode %s groups: %w", eventKey, err)
	}
	hooksMap[eventKey] = jsontext.Value(encoded)
	return true, nil
}

// stripSubfleetFromGroup removes matching Subfleet handlers from a group, reporting whether any matched or emptied it.
func stripSubfleetFromGroup(
	rawGroup jsontext.Value,
	subcmd string,
) (cleaned jsontext.Value, matched, dropped bool, err error) {
	groupObj := make(map[string]jsontext.Value)
	if unmarshalErr := json.Unmarshal(rawGroup, &groupObj); unmarshalErr != nil {
		return nil, false, false, unmarshalErr
	}
	if groupObj == nil {
		return nil, false, false, errors.New("expected JSON object, got null")
	}
	rawHandlers, hasHandlers := groupObj[hooksRootKey]
	if !hasHandlers || len(bytes.TrimSpace(rawHandlers)) == 0 {
		return rawGroup, false, false, nil
	}
	var handlers []jsontext.Value
	if unmarshalErr := json.Unmarshal(rawHandlers, &handlers); unmarshalErr != nil {
		return nil, false, false, unmarshalErr
	}
	kept := make([]jsontext.Value, 0, len(handlers))
	for _, rawHandler := range handlers {
		var h rawHookHandler
		if unmarshalErr := json.Unmarshal(rawHandler, &h); unmarshalErr != nil {
			return nil, false, false, unmarshalErr
		}
		if h.Type == hookCommandType && commandHasSubcommand(h.Command, subcmd) {
			matched = true
			continue
		}
		kept = append(kept, rawHandler)
	}
	if !matched {
		return rawGroup, false, false, nil
	}
	if len(kept) == 0 {
		return nil, true, true, nil
	}
	encodedHandlers, err := json.Marshal(kept, json.Deterministic(true))
	if err != nil {
		return nil, false, false, err
	}
	groupObj[hooksRootKey] = jsontext.Value(encodedHandlers)
	encodedGroup, err := json.Marshal(groupObj, json.Deterministic(true))
	if err != nil {
		return nil, false, false, err
	}
	return jsontext.Value(encodedGroup), true, false, nil
}

// commandHasSubcommand reports whether command contains subcmd as a token-bounded subcommand.
func commandHasSubcommand(command, subcmd string) bool {
	rest := command
	for {
		idx := strings.Index(rest, subcmd)
		if idx < 0 {
			return false
		}
		after := rest[idx+len(subcmd):]
		if after == "" || after[0] == ' ' || after[0] == '\t' {
			return true
		}
		rest = rest[idx+1:]
	}
}

// readHooksMap decodes the top-level "hooks" object from doc or returns an empty map if absent.
func readHooksMap(fileName string, doc map[string]jsontext.Value) (map[string]jsontext.Value, error) {
	rawHooks, ok := doc[hooksRootKey]
	if !ok || len(bytes.TrimSpace(rawHooks)) == 0 {
		return make(map[string]jsontext.Value), nil
	}
	hooksMap := make(map[string]jsontext.Value)
	if err := json.Unmarshal(rawHooks, &hooksMap); err != nil {
		return nil, fmt.Errorf("parse %s in %s: %w", hooksRootKey, fileName, err)
	}
	if hooksMap == nil {
		return nil, fmt.Errorf("parse %s in %s: expected JSON object, got null", hooksRootKey, fileName)
	}
	return hooksMap, nil
}

// readEventGroups decodes one event's array of matcher groups from hooksMap.
func readEventGroups(fileName string, hooksMap map[string]jsontext.Value, eventKey string) ([]jsontext.Value, error) {
	rawGroups, ok := hooksMap[eventKey]
	if !ok || len(bytes.TrimSpace(rawGroups)) == 0 {
		return nil, nil
	}
	var groups []jsontext.Value
	if err := json.Unmarshal(rawGroups, &groups); err != nil {
		return nil, fmt.Errorf("parse %s.%s in %s: %w", hooksRootKey, eventKey, fileName, err)
	}
	return groups, nil
}

// marshalHookGroup encodes a single matcher group deterministically.
func marshalHookGroup(group claudeHookGroup) (jsontext.Value, error) {
	raw, err := json.Marshal(group, json.Deterministic(true))
	if err != nil {
		return nil, fmt.Errorf("encode hook group: %w", err)
	}
	return jsontext.Value(raw), nil
}
