# Runtime delivery decisions

## Configuration names at the file boundary

The configuration loader maps authored YAML backend names to domain driver and profile values for both initial load and reload. The domain owns the typed values, not the YAML spelling. Saved runtime state does not pass through this mapping. This keeps changes in file vocabulary out of the domain without adding a package, interface or compatibility layer. The accepted configuration and public behavior are unchanged.
