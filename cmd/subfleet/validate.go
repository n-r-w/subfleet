package main

import (
	"fmt"

	"github.com/n-r-w/subfleet/internal/app"
)

// validConfigFormat identifies the file that passed offline validation.
const validConfigFormat = "Configuration valid: %s\n"

// validateCmd accepts the same file override as serve.
type validateCmd struct {
	// Config selects the daemon YAML file.
	Config string `help:"${config_help}" placeholder:"PATH" short:"c"`
}

// Run validates startup inputs without initializing storage, listeners or drivers.
func (c *validateCmd) Run(rt *cliRuntime) error {
	path, err := daemonConfigPath(c.Config)
	if err != nil {
		return err
	}
	if _, err = app.LoadConfig(path); err != nil {
		return err
	}
	_, err = fmt.Fprintf(rt.stdout, validConfigFormat, path)
	return err
}
