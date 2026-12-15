//go:build integration

package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestInvalidWorkflowFiles rejects incomplete graphs and malformed authoring data at startup.
func TestInvalidWorkflowFiles(t *testing.T) {
	t.Parallel()
	// Arrange one valid branching graph and independently damage each rule.
	const graph = `description: Work
prompt: Follow
stages:
 - {id: a, initial: true, goal: Start, prompt: Think}
 - {id: b, goal: First, prompt: Test}
 - {id: c, goal: Second, prompt: Run}
 - {id: d, final: true, goal: End, prompt: Finish}
transitions:
 - {from: a, to: b, type: advance, grounds: [{id: small, when: Local}]}
 - {from: a, to: c, type: advance, grounds: [{id: large, when: Shared}]}
 - {from: b, to: d, type: advance}
 - {from: c, to: d, type: advance}
 - {from: d, to: b, type: rework, grounds: [{id: bad, when: Broken}]}
`
	for _, tc := range []struct{ name, from, to, cause string }{
		{"second document", "Work", "Work\n---", "one YAML"},
		{"unknown", "Work", "Work\nmodel: other", "model"},
		{"duplicate", "Work", "Work\ndescription: Twice", "description"},
		{"numeric description", "Work", "42", "description"},
		{"missing description", "description: Work", "", "description"},
		{"blank prompt", "Follow", "'  '", "prompt"},
		{"absolute", "Think", "'{{/missing}}'", "absolute"},
		{"empty", "Think", "'{{ }}'", "empty"},
		{"unclosed", "Think", "'{{open'", "unclosed"},
		{"missing fragment", "Think", "'{{unknown.txt}}'", "unknown.txt"},
		{"blank expansion", "Think", "'{{blank.txt}}'", "prompt"},
		{"binary", "Think", "'{{binary.txt}}'", "UTF-8"},
		{"null list", "stages:", "stages: null\nother:", "stages"},
		{"marker", "initial: true", "initial: 'true'", "initial"},
		{"unknown stage field", "Think", "Think, tools: []", "tools"},
		{"missing stage id", "id: a, ", "", "id"},
		{"missing goal", "goal: Start, ", "", "goal"},
		{"missing prompt", ", prompt: Think", "", "prompt"},
		{"duplicate stage", "id: b", "id: a", "duplicate"},
		{"zero initial", "initial: true", "initial: false", "initial"},
		{"two initial", "id: b", "id: b, initial: true", "initial"},
		{"no final", "final: true", "final: false", "final"},
		{"nonterminal final", "id: b", "id: b, final: true", "final"},
		{"nonfinal dead end", " - {from: b, to: d, type: advance}", "", "advance"},
		{"unreachable", " - {from: a, to: c, type: advance, grounds: [{id: large, when: Shared}]}", "", "unreachable"},
		{"cycle", "from: c, to: d", "from: c, to: a", "cycle"},
		{
			"isolated cycle", "transitions:",
			" - {id: e, goal: X, prompt: Test}\ntransitions:\n - {from: e, to: e, type: advance}", "cycle",
		},
		{"unresolved source", "from: b", "from: z", "z"},
		{"unresolved target", "to: b", "to: z", "z"},
		{"duplicate destination", "to: c", "to: b", "duplicate"},
		{"bad edge", "type: advance", "type: stop", "type"},
		{"branch", ", grounds: [{id: small, when: Local}]", "", "grounds"},
		{"rework", ", grounds: [{id: bad, when: Broken}]", "", "grounds"},
		{"self rework", "from: d, to: b", "from: d, to: d", "ancestor"},
		{"side rework", "from: d, to: b", "from: c, to: b", "ancestor"},
		{"duplicate ground", "when: Local}", "when: Local}, {id: small, when: Same}", "duplicate"},
		{"missing explanation", ", when: Local", "", "when"},
		{"unknown choice field", "when: Local", "when: Local, hook: x", "hook"},
		{"null grounds", "[{id: small, when: Local}]", "null", "grounds"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			const mode = 0o600
			cfg := filepath.Join(dir, "service.conf")
			require.NoError(t, os.WriteFile(cfg, []byte("workflows_dir: ."), mode))
			require.NoError(t, os.WriteFile(filepath.Join(dir, "blank.txt"), []byte(" \n"), mode))
			require.NoError(t, os.WriteFile(filepath.Join(dir, "binary.txt"), []byte{0xff}, mode))
			data := strings.Replace(graph, tc.from, tc.to, 1)
			require.NoError(t, os.WriteFile(filepath.Join(dir, "test.yml"), []byte(data), mode))
			// Act through the startup configuration loader.
			_, err := Load(cfg, nil, nil, nil)
			// Assert the source and specific cause reach the operator.
			require.ErrorContains(t, err, "test.yml")
			require.ErrorContains(t, err, tc.cause)
		})
	}
}
