//go:build !integration

package config

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/config/fields"
)

// TestWorktreeServerYAML checks defaults, path resolution, strict strings and branch-prefix validation.
func TestWorktreeServerYAML(t *testing.T) {
	t.Parallel()
	// Arrange candidate documents that exercise worktree settings before the catalog is published.
	cases := []struct {
		name, source, dir, prefix, invalid string
	}{
		{"defaults under state", "server: {state_dir: state}", "/isolated-config/state/worktrees", "wt/", ""},
		{
			"config-relative",
			"server: {state_dir: state, worktrees_dir: './shared/../trees', worktree_branch_prefix: 'dev/wt/'}",
			"/isolated-config/trees",
			"dev/wt/",
			"",
		},
		{"absolute", "server: {worktrees_dir: '/var/../trees'}", "/trees", "wt/", ""},
		{
			"merge and alias",
			"root: &r /trees\nsettings: &s {worktrees_dir: *r, worktree_branch_prefix: 'custom/'}\nserver: {<<: *s}",
			"/trees",
			"custom/",
			"",
		},
		{"blank directory", "server: {worktrees_dir: ' '}", "", "", "worktrees_dir"},
		{"null directory", "server: {worktrees_dir: null}", "", "", "worktrees_dir"},
		{"non-string directory", "server: {worktrees_dir: 42}", "", "", "worktrees_dir"},
		{"blank prefix", "server: {worktree_branch_prefix: ''}", "", "", "worktree_branch_prefix"},
		{"bad prefix", "server: {worktree_branch_prefix: 'a.lock/b/'}", "", "", "worktree_branch_prefix"},
		{"null prefix", "server: {worktree_branch_prefix: null}", "", "", "worktree_branch_prefix"},
		{"non-string prefix", "server: {worktree_branch_prefix: true}", "", "", "worktree_branch_prefix"},
		{"unknown key", "server: {worktrees_dirs: worktrees}", "", "", "worktrees_dirs"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Act by decoding and validating an effective daemon config.
			doc := defaultDocument()
			require.NoError(t, fields.Decode(strings.NewReader(tc.source), &doc))
			cfg, err := doc.validate("/isolated-config", decoders{})
			// Assert resolved settings or rejection of the invalid key.
			if tc.invalid != "" {
				require.ErrorContains(t, err, tc.invalid)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.dir, cfg.WorktreesDir)
			require.Equal(t, tc.prefix, cfg.WorktreeBranchPrefix)
		})
	}
}
