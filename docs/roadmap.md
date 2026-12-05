# Subfleet roadmap

After the current monitor and console changes have been reviewed in Orca and committed:

1. Isolate backend-specific behavior: remove the tmux choice from configuration reload, remove Pi-specific wording from session queue diagnostics, and make terminal attachment optional for drivers.
2. Select driver operations by CLI version for Pi, Codex, and Antigravity. Bind each version range to a set of operations and use that set at runtime. Start with the existing operations; add a variant only when a release needs different behavior.
