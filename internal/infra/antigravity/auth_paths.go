package antigravity

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// Antigravity installation-root discovery flags, environment keys, and directory names.
const (
	geminiDirFlag = "--gemini-dir"
	geminiHome    = "GEMINI_CLI_HOME"
	xdgConfigHome = "XDG_CONFIG_HOME"
	xdgDataHome   = "XDG_DATA_HOME"
	lowerAppDir   = "antigravity"
	appDir        = "Antigravity"
	darwinOS      = "darwin"
	homePrefix    = "~/"
)

// ProtectedEnvAndFlagRoots returns installation-specific roots, never an entire XDG directory.
func ProtectedEnvAndFlagRoots(env map[string]string, extraArgs []string) []string {
	var roots []string
	if home := env[geminiHome]; home != "" {
		roots = append(roots, home)
	}
	for _, key := range []string{xdgConfigHome, xdgDataHome} {
		if dir := env[key]; dir != "" {
			roots = append(roots, filepath.Join(dir, lowerAppDir), filepath.Join(dir, appDir))
		}
	}
	for i, arg := range extraArgs {
		if arg == geminiDirFlag && i+1 < len(extraArgs) {
			roots = append(roots, extraArgs[i+1])
		} else if dir, ok := strings.CutPrefix(arg, geminiDirFlag+"="); ok && dir != "" {
			roots = append(roots, dir)
		}
	}
	return roots
}

// NewAuthPathDenier resolves only HOME itself, never a provider directory.
// All subsequent policy evaluations, including configuration reloads, are lexical.
func NewAuthPathDenier(extraRoots func() []string) func(string) bool {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return func(string) bool { return true }
	}
	realHome, err := filepath.EvalSymlinks(home)
	if err != nil {
		return func(string) bool { return true }
	}
	env := map[string]string{
		geminiHome: os.Getenv(geminiHome), xdgConfigHome: os.Getenv(xdgConfigHome), xdgDataHome: os.Getenv(xdgDataHome),
	}
	return authPathDenier(home, realHome, runtime.GOOS, ProtectedEnvAndFlagRoots(env, nil), extraRoots)
}

// authPathDenier builds a lexical path denier scoped to canonicalized installation roots.
func authPathDenier(home, realHome, platform string, envRoots []string, extraRoots func() []string) func(string) bool {
	home = normalizePath(home, platform)
	realHome = normalizePath(realHome, platform)
	canonical := func(path string) string {
		if rel, ok := strings.CutPrefix(path, homePrefix); ok {
			path = filepath.Join(home, rel)
		}
		path = normalizePath(path, platform)
		if path == home {
			return realHome
		}
		if rel, ok := strings.CutPrefix(path, home+"/"); ok {
			return filepath.Join(realHome, rel)
		}
		return path
	}
	roots := slices.Concat([]string{
		"~/.gemini",
		"~/.config/antigravity",
		"~/.config/Antigravity",
		"~/Library/Application Support/Antigravity",
	}, envRoots)
	for i, root := range roots {
		roots[i] = canonical(root)
	}
	return func(path string) bool {
		path = canonical(path)
		// Apply the allowlist relative to the most specific installation root.
		var match string
		for _, root := range roots {
			match = mostSpecificRoot(path, match, root)
		}
		if extraRoots != nil {
			for _, root := range extraRoots() {
				match = mostSpecificRoot(path, match, canonical(root))
			}
		}
		return match != "" && deniedByRoot(path, match)
	}
}

// normalizePath cleans path and applies Darwin case and /private alias normalization.
func normalizePath(path, platform string) string {
	path = filepath.Clean(path)
	if platform != darwinOS {
		return path
	}
	path = strings.ToLower(path)
	switch path {
	case "/tmp", "/var":
		return "/private" + path
	}
	if strings.HasPrefix(path, "/tmp/") || strings.HasPrefix(path, "/var/") {
		return "/private" + path
	}
	return path
}

// mostSpecificRoot returns root when it is an absolute prefix of path longer than current.
func mostSpecificRoot(path, current, root string) string {
	if len(root) > len(current) && filepath.IsAbs(root) &&
		(path == root || strings.HasPrefix(path, strings.TrimSuffix(root, "/")+"/")) {
		return root
	}
	return current
}

// deniedByRoot reports whether path under root falls outside the allowed config and brain entries.
func deniedByRoot(path, root string) bool {
	rel := strings.TrimPrefix(strings.TrimPrefix(path, root), "/")
	switch rel {
	case "config/mcp_config.json", "config/hooks.json":
		return false
	}
	for _, prefix := range []string{"brain/", "antigravity/brain/", "antigravity-cli/brain/"} {
		if strings.HasPrefix(rel, prefix) {
			return false
		}
	}
	match, _ := filepath.Match("config/agents/*.md", rel)
	return !match
}
