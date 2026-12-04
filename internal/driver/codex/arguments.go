package codex

import (
	"fmt"
	"slices"
	"strings"
)

// validateExtraArgs protects the driver-owned transport and the configured role policy.
func validateExtraArgs(args []string) error {
	const (
		shortConfig = "-c"
		longConfig  = "--config"
		conflict    = "cannot override driver-owned Codex option %q with extra_args"
	)
	for i := 0; i < len(args); i++ {
		arg := args[i]
		flag, value, assigned := strings.Cut(arg, "=")
		switch flag {
		case "--", "--remote", "--remote-auth-token-env", "--listen", "--stdio", "app-server",
			"--profile", "--help", "-h", "--version", "-V", "--sandbox", "--ask-for-approval", "--full-auto",
			"--dangerously-bypass-approvals-and-sandbox":
			return fmt.Errorf(conflict, flag)
		}
		if slices.ContainsFunc([]string{"-p", "-s", "-a"}, func(short string) bool {
			return !strings.HasPrefix(arg, "--") && strings.HasPrefix(arg, short)
		}) {
			return fmt.Errorf(conflict, arg)
		}
		switch {
		case flag == shortConfig || flag == longConfig:
			if !assigned && i+1 < len(args) {
				i++
				value = args[i]
			}
		case strings.HasPrefix(arg, shortConfig) && !strings.HasPrefix(arg, "--"):
			value = strings.TrimPrefix(arg, shortConfig)
		default:
			continue
		}
		if err := validateConfigOverride(value); err != nil {
			return err
		}
	}
	return nil
}

// validateConfigOverride requires an assignment outside the driver-owned policy roots.
func validateConfigOverride(assignment string) error {
	key, _, ok := strings.Cut(assignment, "=")
	key = strings.TrimSpace(key)
	if !ok || key == "" || strings.HasPrefix(key, "-") {
		return fmt.Errorf("extra_args config option for Codex requires key=value, got %q", assignment)
	}
	root, _, _ := strings.Cut(key, ".")
	root = strings.Trim(strings.TrimSpace(root), `"'`)
	switch root {
	case "approval_policy", "sandbox_mode", "approvals_reviewer", "sandbox_workspace_write", "profile", "permissions":
		return fmt.Errorf("cannot override Codex role policy %q with extra_args", root)
	}
	return nil
}
