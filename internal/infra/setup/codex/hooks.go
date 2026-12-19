package codex

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	infrasetup "github.com/n-r-w/subfleet/internal/infra/setup"
	setupuc "github.com/n-r-w/subfleet/internal/usecase/setup"
	codexuc "github.com/n-r-w/subfleet/internal/usecase/setup/codex"
)

const (
	// hooksRootKey is the top-level hooks map key in Codex's hooks.json.
	hooksRootKey = "hooks"

	// hookCommandType is Codex's shell command hook handler type.
	hookCommandType = "command"

	// jsonIndent formats generated JSON files with two-space indentation.
	jsonIndent = "  "
)

// codexHookGroup represents one matcher group inside an event array of Codex's hooks.json.
type codexHookGroup struct {
	// Matcher is an optional regex pattern selecting which tool calls trigger Hooks.
	Matcher string `json:"matcher,omitempty"`
	// Hooks lists the command hook handlers in this group.
	Hooks []codexCommandHook `json:"hooks"`
}

// codexCommandHook represents one command hook handler in Codex's hooks.json.
type codexCommandHook struct {
	// Type identifies the hook handler kind (always "command").
	Type string `json:"type"`
	// Command is the shell command string executed for the hook.
	Command string `json:"command"`
	// Timeout is the maximum execution time in seconds.
	Timeout int `json:"timeout"`
	// AdditionalContextLimit optionally caps extra context bytes returned by the hook.
	AdditionalContextLimit *int `json:"additionalContextLimit,omitempty"`
}

// rawHookHandler inspects the type and command of an existing hook handler entry.
type rawHookHandler struct {
	// Type identifies the existing handler kind.
	Type string `json:"type"`
	// Command is the existing handler's shell command string.
	Command string `json:"command"`
}

// PlanHooksInstall reads path and computes updated hooks.json bytes with Subfleet hooks upserted.
func (*Store) PlanHooksInstall(path string, spec codexuc.HooksSpec) (codexuc.HooksPlan, error) {
	original, existed, err := readHooksFile(path)
	if err != nil {
		return codexuc.HooksPlan{}, err
	}
	plan, err := planHooksInstall(filepath.Base(path), original, existed, spec)
	if err != nil {
		return codexuc.HooksPlan{}, err
	}
	plan.Path = path
	return plan, nil
}

// PlanHooksUninstall reads path and computes updated hooks.json bytes with Subfleet hooks removed.
func (*Store) PlanHooksUninstall(path string, spec codexuc.HooksSpec) (codexuc.HooksPlan, error) {
	original, existed, err := readHooksFile(path)
	if err != nil {
		return codexuc.HooksPlan{}, err
	}
	plan, err := planHooksUninstall(filepath.Base(path), original, existed, spec)
	if err != nil {
		return codexuc.HooksPlan{}, err
	}
	plan.Path = path
	return plan, nil
}

// readHooksFile reads path if present and returns its bytes and existence flag.
func readHooksFile(path string) (raw []byte, existed bool, err error) {
	content, readErr := os.ReadFile(path) //nolint:gosec // Path is within resolved Codex config dir.
	if errors.Is(readErr, os.ErrNotExist) {
		return nil, false, nil
	}
	if readErr != nil {
		return nil, false, fmt.Errorf("read %s: %w", path, readErr)
	}
	return content, true, nil
}

// planHooksInstall computes updated hooks.json bytes with Subfleet hooks updated in-place or appended.
func planHooksInstall(
	fileName string,
	original []byte,
	existed bool,
	spec codexuc.HooksSpec,
) (codexuc.HooksPlan, error) {
	doc, err := parseJSONObject(fileName, original)
	if err != nil {
		return codexuc.HooksPlan{}, err
	}
	hooksMap, err := readHooksMap(fileName, doc)
	if err != nil {
		return codexuc.HooksPlan{}, err
	}

	for _, event := range spec.Events {
		desired, marshalErr := marshalHookGroup(buildHookGroup(event.Group))
		if marshalErr != nil {
			return codexuc.HooksPlan{}, marshalErr
		}
		if upsertErr := upsertEventHookGroup(
			fileName, hooksMap, event.EventKey, event.MatchSubcmd, desired,
		); upsertErr != nil {
			return codexuc.HooksPlan{}, upsertErr
		}
	}

	hooksRaw, err := json.Marshal(hooksMap, json.Deterministic(true))
	if err != nil {
		return codexuc.HooksPlan{}, fmt.Errorf("encode %s map: %w", hooksRootKey, err)
	}
	doc[hooksRootKey] = jsontext.Value(hooksRaw)

	updated, err := marshalFormattedJSON(doc)
	if err != nil {
		return codexuc.HooksPlan{}, fmt.Errorf("format %s: %w", fileName, err)
	}
	return codexuc.HooksPlan{
		Path:     "",
		Original: original,
		Updated:  updated,
		Existed:  existed,
		Changed:  !existed || !bytes.Equal(original, updated),
	}, nil
}

// planHooksUninstall computes updated hooks.json bytes with all Subfleet hook handlers removed.
func planHooksUninstall(
	fileName string,
	original []byte,
	existed bool,
	spec codexuc.HooksSpec,
) (codexuc.HooksPlan, error) {
	if !existed {
		return codexuc.HooksPlan{
			Path:     "",
			Original: nil,
			Updated:  nil,
			Existed:  false,
			Changed:  false,
		}, nil
	}
	doc, err := parseJSONObject(fileName, original)
	if err != nil {
		return codexuc.HooksPlan{}, err
	}
	if _, hasHooks := doc[hooksRootKey]; !hasHooks {
		return codexuc.HooksPlan{
			Path:     "",
			Original: original,
			Updated:  original,
			Existed:  true,
			Changed:  false,
		}, nil
	}
	hooksMap, err := readHooksMap(fileName, doc)
	if err != nil {
		return codexuc.HooksPlan{}, err
	}

	removedAny := false
	for _, event := range spec.Events {
		removed, rmErr := removeEventSubfleetHooks(fileName, hooksMap, event.EventKey, event.MatchSubcmd)
		if rmErr != nil {
			return codexuc.HooksPlan{}, rmErr
		}
		if removed {
			removedAny = true
		}
	}
	if !removedAny {
		return codexuc.HooksPlan{
			Path:     "",
			Original: original,
			Updated:  original,
			Existed:  true,
			Changed:  false,
		}, nil
	}

	if len(hooksMap) == 0 {
		delete(doc, hooksRootKey)
	} else {
		hooksRaw, marshalErr := json.Marshal(hooksMap, json.Deterministic(true))
		if marshalErr != nil {
			return codexuc.HooksPlan{}, fmt.Errorf("encode %s map: %w", hooksRootKey, marshalErr)
		}
		doc[hooksRootKey] = jsontext.Value(hooksRaw)
	}

	updated, err := marshalFormattedJSON(doc)
	if err != nil {
		return codexuc.HooksPlan{}, fmt.Errorf("format %s: %w", fileName, err)
	}
	return codexuc.HooksPlan{
		Path:     "",
		Original: original,
		Updated:  updated,
		Existed:  true,
		Changed:  true,
	}, nil
}

// buildHookGroup converts a use-case HookGroupSpec into Codex's hooks.json DTO.
func buildHookGroup(spec codexuc.HookGroupSpec) codexHookGroup {
	hooks := make([]codexCommandHook, len(spec.Hooks))
	for i, h := range spec.Hooks {
		cmd := infrasetup.ShellQuoteCommand(h.BinaryPath)
		if len(h.Args) > 0 {
			cmd += " " + strings.Join(h.Args, " ")
		}
		var limit *int
		if v, ok := h.AdditionalContextLimit.Get(); ok {
			limit = &v
		}
		hooks[i] = codexCommandHook{
			Type:                   hookCommandType,
			Command:                cmd,
			Timeout:                h.Timeout,
			AdditionalContextLimit: limit,
		}
	}
	return codexHookGroup{
		Matcher: spec.Matcher,
		Hooks:   hooks,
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
		if h.Type == hookCommandType && setupuc.HookSubcommand(subcmd).Matches(h.Command) {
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

// parseJSONObject parses a top-level JSON object or returns an empty map when raw is empty.
func parseJSONObject(fileName string, raw []byte) (map[string]jsontext.Value, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return make(map[string]jsontext.Value), nil
	}
	doc := make(map[string]jsontext.Value)
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("parse JSON object in %s: %w", fileName, err)
	}
	if doc == nil {
		return nil, fmt.Errorf("parse JSON object in %s: expected object, got null", fileName)
	}
	return doc, nil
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
		return nil, fmt.Errorf("parse %s in %s: expected object, got null", hooksRootKey, fileName)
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
func marshalHookGroup(group codexHookGroup) (jsontext.Value, error) {
	raw, err := json.Marshal(group, json.Deterministic(true))
	if err != nil {
		return nil, fmt.Errorf("encode hook group: %w", err)
	}
	return jsontext.Value(raw), nil
}

// marshalFormattedJSON encodes a JSON object deterministically with two-space indentation and trailing newline.
func marshalFormattedJSON(doc map[string]jsontext.Value) ([]byte, error) {
	data, err := json.Marshal(doc, json.Deterministic(true), jsontext.WithIndent(jsonIndent))
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}
