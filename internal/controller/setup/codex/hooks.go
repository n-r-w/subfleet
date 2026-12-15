package codex

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"strings"

	hookcodex "github.com/n-r-w/subfleet/internal/controller/hook/codex"
)

const (
	// hooksConfigFileName stores Codex CLI lifecycle hooks under CODEX_HOME.
	hooksConfigFileName = "hooks.json"

	// hooksRootKey is the top-level hooks map key in Codex's hooks.json.
	hooksRootKey = "hooks"

	// Codex hooks.json event keys.
	eventKeySessionStart = "SessionStart"
	eventKeyPostToolUse  = "PostToolUse"

	// Codex hook command properties.
	hookCommandType               = "command"
	hookTimeoutSeconds            = 10
	sessionStartAdditionalLimit   = 0
	postToolMatcher               = "^mcp__subfleet__"
	managedByHooksFlag            = "--managed-by-hooks"
	subfleetSessionStartSubcmd    = " hook " + hookcodex.ClientName + " " + hookcodex.EventSessionStart
	subfleetPostToolSubcmd        = " hook " + hookcodex.ClientName + " " + hookcodex.EventPostTool
	hookManagedSubcommandTemplate = "%s" + subfleetSessionStartSubcmd + " " + managedByHooksFlag
	hookPostToolTemplate          = "%s" + subfleetPostToolSubcmd
	jsonIndent                    = "  "
)

// codexHookGroup represents one matcher group inside an event array of Codex's hooks.json.
type codexHookGroup struct {
	Matcher string             `json:"matcher,omitempty"`
	Hooks   []codexCommandHook `json:"hooks"`
}

// codexCommandHook represents one command hook handler in Codex's hooks.json.
type codexCommandHook struct {
	Type                   string `json:"type"`
	Command                string `json:"command"`
	Timeout                int    `json:"timeout"`
	AdditionalContextLimit *int   `json:"additionalContextLimit,omitempty"`
}

// rawHookHandler inspects the type and command of an existing hook handler entry.
type rawHookHandler struct {
	Type    string `json:"type"`
	Command string `json:"command"`
}

// plannedHooksFile holds pre-computed original and desired hooks.json bytes.
type plannedHooksFile struct {
	path     string
	original []byte
	updated  []byte
	existed  bool
	changed  bool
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
func planHooksInstall(original []byte, existed bool, binaryPath string) (plannedHooksFile, error) {
	doc, err := parseJSONObject(original)
	if err != nil {
		return plannedHooksFile{}, err
	}
	hooksMap, err := readHooksMap(doc)
	if err != nil {
		return plannedHooksFile{}, err
	}

	ssDesired, err := marshalHookGroup(buildSessionStartGroup(binaryPath))
	if err != nil {
		return plannedHooksFile{}, err
	}
	ptDesired, err := marshalHookGroup(buildPostToolGroup(binaryPath))
	if err != nil {
		return plannedHooksFile{}, err
	}

	if upsertErr := upsertEventHookGroup(
		hooksMap, eventKeySessionStart, subfleetSessionStartSubcmd, ssDesired,
	); upsertErr != nil {
		return plannedHooksFile{}, upsertErr
	}
	if upsertErr := upsertEventHookGroup(
		hooksMap, eventKeyPostToolUse, subfleetPostToolSubcmd, ptDesired,
	); upsertErr != nil {
		return plannedHooksFile{}, upsertErr
	}

	hooksRaw, err := json.Marshal(hooksMap, json.Deterministic(true))
	if err != nil {
		return plannedHooksFile{}, fmt.Errorf("encode %s map: %w", hooksRootKey, err)
	}
	doc[hooksRootKey] = jsontext.Value(hooksRaw)

	updated, err := marshalFormattedJSON(doc)
	if err != nil {
		return plannedHooksFile{}, fmt.Errorf("format %s: %w", hooksConfigFileName, err)
	}
	return plannedHooksFile{
		path:     "",
		original: original,
		updated:  updated,
		existed:  existed,
		changed:  !existed || !bytes.Equal(original, updated),
	}, nil
}

// planHooksUninstall computes updated hooks.json bytes with all Subfleet hook handlers removed.
func planHooksUninstall(original []byte, existed bool) (plannedHooksFile, error) {
	if !existed {
		return plannedHooksFile{
			path:     "",
			original: nil,
			updated:  nil,
			existed:  false,
			changed:  false,
		}, nil
	}
	doc, err := parseJSONObject(original)
	if err != nil {
		return plannedHooksFile{}, err
	}
	if _, hasHooks := doc[hooksRootKey]; !hasHooks {
		return plannedHooksFile{
			path:     "",
			original: original,
			updated:  original,
			existed:  true,
			changed:  false,
		}, nil
	}
	hooksMap, err := readHooksMap(doc)
	if err != nil {
		return plannedHooksFile{}, err
	}

	ssRemoved, err := removeEventSubfleetHooks(hooksMap, eventKeySessionStart, subfleetSessionStartSubcmd)
	if err != nil {
		return plannedHooksFile{}, err
	}
	ptRemoved, err := removeEventSubfleetHooks(hooksMap, eventKeyPostToolUse, subfleetPostToolSubcmd)
	if err != nil {
		return plannedHooksFile{}, err
	}
	if !ssRemoved && !ptRemoved {
		return plannedHooksFile{
			path:     "",
			original: original,
			updated:  original,
			existed:  true,
			changed:  false,
		}, nil
	}

	if len(hooksMap) == 0 {
		delete(doc, hooksRootKey)
	} else {
		hooksRaw, marshalErr := json.Marshal(hooksMap, json.Deterministic(true))
		if marshalErr != nil {
			return plannedHooksFile{}, fmt.Errorf("encode %s map: %w", hooksRootKey, marshalErr)
		}
		doc[hooksRootKey] = jsontext.Value(hooksRaw)
	}

	updated, err := marshalFormattedJSON(doc)
	if err != nil {
		return plannedHooksFile{}, fmt.Errorf("format %s: %w", hooksConfigFileName, err)
	}
	return plannedHooksFile{
		path:     "",
		original: original,
		updated:  updated,
		existed:  true,
		changed:  true,
	}, nil
}

// buildSessionStartGroup builds Subfleet's SessionStart matcher group for Codex hooks.json.
func buildSessionStartGroup(binaryPath string) codexHookGroup {
	limit := sessionStartAdditionalLimit
	return codexHookGroup{
		Matcher: "",
		Hooks: []codexCommandHook{
			{
				Type:                   hookCommandType,
				Command:                fmt.Sprintf(hookManagedSubcommandTemplate, shellQuoteCommand(binaryPath)),
				Timeout:                hookTimeoutSeconds,
				AdditionalContextLimit: &limit,
			},
		},
	}
}

// buildPostToolGroup builds Subfleet's PostToolUse matcher group for Codex hooks.json.
func buildPostToolGroup(binaryPath string) codexHookGroup {
	return codexHookGroup{
		Matcher: postToolMatcher,
		Hooks: []codexCommandHook{
			{
				Type:                   hookCommandType,
				Command:                fmt.Sprintf(hookPostToolTemplate, shellQuoteCommand(binaryPath)),
				Timeout:                hookTimeoutSeconds,
				AdditionalContextLimit: nil,
			},
		},
	}
}

// upsertEventHookGroup updates the first Subfleet-only group in-place, strips duplicates/mixed entries, or appends.
func upsertEventHookGroup(
	hooksMap map[string]jsontext.Value,
	eventKey, subcmd string,
	desiredGroup jsontext.Value,
) error {
	groups, err := readEventGroups(hooksMap, eventKey)
	if err != nil {
		return err
	}
	out := make([]jsontext.Value, 0, len(groups)+1)
	replaced := false
	for _, rawGroup := range groups {
		cleaned, matched, dropped, cleanErr := stripSubfleetFromGroup(rawGroup, subcmd)
		if cleanErr != nil {
			return fmt.Errorf("parse %s group in %s: %w", eventKey, hooksConfigFileName, cleanErr)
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
func removeEventSubfleetHooks(hooksMap map[string]jsontext.Value, eventKey, subcmd string) (bool, error) {
	if _, ok := hooksMap[eventKey]; !ok {
		return false, nil
	}
	groups, err := readEventGroups(hooksMap, eventKey)
	if err != nil {
		return false, err
	}
	out := make([]jsontext.Value, 0, len(groups))
	removedAny := false
	for _, rawGroup := range groups {
		cleaned, matched, dropped, cleanErr := stripSubfleetFromGroup(rawGroup, subcmd)
		if cleanErr != nil {
			return false, fmt.Errorf("parse %s group in %s: %w", eventKey, hooksConfigFileName, cleanErr)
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

// isSubfleetCommand reports whether command invokes a Subfleet Codex hook subcommand.
func isSubfleetCommand(command string) bool {
	return commandHasSubcommand(command, subfleetSessionStartSubcmd) ||
		commandHasSubcommand(command, subfleetPostToolSubcmd)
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

// parseJSONObject parses a top-level JSON object or returns an empty map when raw is empty.
func parseJSONObject(raw []byte) (map[string]jsontext.Value, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return make(map[string]jsontext.Value), nil
	}
	doc := make(map[string]jsontext.Value)
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("parse JSON object in %s: %w", hooksConfigFileName, err)
	}
	if doc == nil {
		return nil, fmt.Errorf("parse JSON object in %s: expected object, got null", hooksConfigFileName)
	}
	return doc, nil
}

// readHooksMap decodes the top-level "hooks" object from doc or returns an empty map if absent.
func readHooksMap(doc map[string]jsontext.Value) (map[string]jsontext.Value, error) {
	rawHooks, ok := doc[hooksRootKey]
	if !ok || len(bytes.TrimSpace(rawHooks)) == 0 {
		return make(map[string]jsontext.Value), nil
	}
	hooksMap := make(map[string]jsontext.Value)
	if err := json.Unmarshal(rawHooks, &hooksMap); err != nil {
		return nil, fmt.Errorf("parse %s in %s: %w", hooksRootKey, hooksConfigFileName, err)
	}
	if hooksMap == nil {
		return nil, fmt.Errorf("parse %s in %s: expected object, got null", hooksRootKey, hooksConfigFileName)
	}
	return hooksMap, nil
}

// readEventGroups decodes one event's array of matcher groups from hooksMap.
func readEventGroups(hooksMap map[string]jsontext.Value, eventKey string) ([]jsontext.Value, error) {
	rawGroups, ok := hooksMap[eventKey]
	if !ok || len(bytes.TrimSpace(rawGroups)) == 0 {
		return nil, nil
	}
	var groups []jsontext.Value
	if err := json.Unmarshal(rawGroups, &groups); err != nil {
		return nil, fmt.Errorf("parse %s.%s in %s: %w", hooksRootKey, eventKey, hooksConfigFileName, err)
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

// shellQuoteCommand quotes binaryPath only when it contains shell metacharacters or whitespace.
func shellQuoteCommand(binaryPath string) string {
	if !strings.ContainsAny(binaryPath, " \t\n'\"\\$`!&;|<>()?*[]{}~#") {
		return binaryPath
	}
	return "'" + strings.ReplaceAll(binaryPath, "'", `'\''`) + "'"
}
