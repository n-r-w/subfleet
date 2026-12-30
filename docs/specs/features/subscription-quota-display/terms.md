# Subscription Quota Display Terminology

For project-wide definitions (`subfleet`, `daemon`, `operator`, `backend`, `driver`, `profile`, `orchestrator`, `subagent`, `session`, `turn`), see [docs/terms.md](../../../terms.md). For shared preference terms (`global setting`, `namespace`), see [shared-settings/terms.md](../shared-settings/terms.md).

- **subscription**: A distinct provider account or billing plan backed by one or more configured quota-capable backends (for example, one Antigravity account shared across backend definitions, or one Codex ChatGPT account).
- **quota-capable backend**: A configured backend whose provider exposes a standard CLI or protocol interface for querying subscription usage limits.
- **quota group**: A named subset of models or metered usage limits within a subscription that shares one set of quota windows (for example, Antigravity `Gemini Models` and `Claude and GPT models`, or separate metered limit buckets in Codex).
- **quota window**: A rolling or periodic usage interval within a quota group (such as a 5-hour or weekly window) described by its usage share, duration, and optional reset time.
- **reset time**: The timestamp at which a quota window refreshes its allowance, absent when the window is unused and no refresh cycle has started.
- **pace**: The visual comparison between remaining or consumed quota share and remaining or elapsed time within a quota window, indicating whether consumption is faster or slower than the window cycle.
- **quota snapshot**: A point-in-time reading of a subscription's quota groups, windows, optional plan and credit details, and collection timestamp.
- **stale quota snapshot**: A previously collected quota snapshot retained after a subsequent refresh fails, paired with the refresh failure reason and the timestamp of the last successful reading.
- **display mode**: The operator's chosen quota orientation: remaining allowance (`Remaining`, counting down from 100% to 0%) or consumed allowance (`Used`, counting up from 0% to 100%).
