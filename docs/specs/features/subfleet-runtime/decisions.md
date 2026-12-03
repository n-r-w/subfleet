# Runtime delivery decisions

## Configuration names at the file boundary

For initial load and reload, a role selects a configured backend instance by name. The loader maps the `type` field of that instance, not its name, to domain driver and profile values. The domain owns the typed values, not the YAML spelling. Saved runtime state does not pass through this mapping. This keeps changes in file vocabulary out of the domain without adding a package, interface or compatibility layer. The accepted configuration and public behavior are unchanged.

## Recovery before acknowledgment

A durable marker written before terminal input records uncertainty, not acceptance. A saved marker after restart rules out adoption of that turn: the daemon reports the failure and releases the owned resource without typing or replay. Previously committed turns are unaffected. A committed acceptance clears the marker together with the observer checkpoint.

## Cleanup after configuration publication

A published candidate remains active even when obsolete managed files cannot be pruned. The reload success response includes the original cleanup warning; validation or materialization failure before publication remains a rejection. This gives the operator the active policy and the cause without a rollback mechanism.
