package codex

import (
	"fmt"
	"slices"
	"strings"
)

// Codex accepts both short and long config override options.
const (
	shortConfig = "-c"
	longConfig  = "--config"
)

// validateExtraArgs protects the driver-owned transport and the configured role policy.
func validateExtraArgs(args []string) error {
	const conflict = "cannot override driver-owned Codex option %q with extra_args"
	for i := 0; i < len(args); i++ {
		arg := args[i]
		flag, _, _ := strings.Cut(arg, "=")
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
		if value, end, ok := configOperand(args, i); ok {
			i = end
			if err := validateConfigOverride(value); err != nil {
				return err
			}
		}
	}
	return nil
}

// configOperand returns the override assignment and the index of its last argument.
func configOperand(args []string, i int) (assignment string, end int, ok bool) {
	arg := args[i]
	flag, value, assigned := strings.Cut(arg, "=")
	switch {
	case flag == shortConfig || flag == longConfig:
		if !assigned && i+1 < len(args) {
			return args[i+1], i + 1, true
		}
		return value, i, true
	case strings.HasPrefix(arg, shortConfig):
		return strings.TrimPrefix(arg, shortConfig), i, true
	default:
		return "", i, false
	}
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
