# Shared Settings Terminology

- **global setting**: An operator preference stored in `subfleet.db` that applies across all projects and browsers connected to the daemon unless overridden at the project scope.
- **project override**: An explicit field value stored for one registered project (`project_key`), shared by its main checkout and all linked worktrees.
- **effective value**: The resolved value returned for a field after checking explicit project override, then explicit global value, then the owning feature's built-in default.
- **setting source**: The origin of an effective value (`project`, `global`, or `default`).
- **namespace**: A stable dot-delimited identifier owned by one feature domain (for example, `git.commit` or `git.review`) that groups related typed setting fields under one schema and validator.
- **sparse override storage**: Storing only fields explicitly set at a given scope so absent fields continue inheriting live updates from lower-precedence scopes, while explicit values (including valid empty strings, `false`, or `0`) remain distinguishable from inheritance.
- **reset**: Removing an explicit field value (or all explicit values in a namespace) at a scope so resolution falls back to the next level (`project` falls back to `global` then `default`; `global` falls back to `default`).
