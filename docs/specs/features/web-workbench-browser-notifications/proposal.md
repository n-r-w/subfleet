# RM45: Web Workbench tab and sound notifications

An operator working in another application needs to know when to return to Workbench without hearing a separate alert for every agent or intermediate update. Use the open browser tab over ordinary LAN HTTP. No desktop notifications or browser security exceptions are needed.

## Settings

Extend the **General** tab of `SettingsModal` below the unchanged sending controls. Store both preferences locally in the browser like the sending mode (synced across open tabs).

- **Enable notifications** (off by default) controls the tab indicators and sound together. Turning it off restores the original favicon and title without clearing unread chats.
- **Sound interval** (30 seconds by default) sets the minimum gap between signals across all chats. Keep the value when disabled.

## Attention and sound

- Keep existing quiet unread markers on chat cards, collapsed projects, and read acknowledgement rules unchanged (including intermediate root messages while a managed chat is still running).
- Limit browser tab indicators and sound to chats that have actually stopped and need attention across all daemon chats independently of sidebar list filters, pagination, and active project groups, using a dedicated `alert_cursor` in `/api/v1/web/tasks/outcomes` on the same activity sequence so notifications stay accurate and clear via the same viewed cursor:
  - **Managed chats:** trigger on root completion or root failure (including failed startup) once the chat has stopped working. Do not trigger on intermediate text replies, between queued follow-up turns while the chat continues working, or on manual `Stop`.
  - **External sessions and standalone workflows:** keep the existing attention triggers (root workflow exit and delegated failure at any depth).
- Prefix “Subfleet Monitor” with the number of chats with unread tab/sound alerts (this may be lower than the number of quiet green indicators in the sidebar while other chats are still running). Show a red favicon dot if any alerting chat is red (`Failed`), otherwise green (`Updated`). Update immediately and restore the original title and icon when no alerting chats remain.
- Play one short, quiet signal for a new unread alerting outcome, subject to the shared interval.
- Suppress further sounds during the interval without queuing reminders. Avoid duplicate sounds across tabs and do not replay history on enable, reload, or reconnect. If browser autoplay restrictions prevent sound, keep visual indicators working.

[Interactive mockup](mockup.html): compare Settings, switch attention states, and try a burst of ten completions (illustrates tab/settings mechanics; predates moving Settings into `SettingsModal` and separating intermediate quiet markers from terminal tab/sound alerts).
