# External Editor Deep-Link Terminology

- **External editor**: A desktop code editor on the operator's workstation (such as VS Code, VS Code Insiders, Cursor, Windsurf, Antigravity, VSCodium, or Zed) launched from the browser through an OS-registered custom URI scheme.
- **Editor preset**: One of the built-in supported external editors with a known display name, icon, and local/SSH URI format.
- **Default editor**: The browser-remembered editor preset invoked by a single click on any Open-in-editor control; initialized to VS Code and updated immediately whenever the operator selects another preset.
- **Editor deep link**: The custom-scheme URI constructed for a target path (folder, file, or file with line number) and connection target (local or SSH).
- **Daemon OS user (`host_user`)**: The operating system username running `subfleet serve`, exposed by the daemon so remote browsers can construct `<user>@<hostname>` SSH targets automatically without manual setup.
- **SSH connection target**: The effective mode (`local` or `ssh` with a host string such as `user@host`, `host:port`, or an `~/.ssh/config` alias) used to format editor deep links; resolved automatically from the browser URL and `host_user` unless overridden per browser.
- **Checkout target**: The physical directory opened for a chat (its linked worktree or main checkout) or for Project View (its currently selected checkout).
