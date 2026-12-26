# RM45: Web Workbench tab and sound notifications

An operator working in another application needs to know when to return to Workbench without hearing a separate alert for every agent. Use the open browser tab over ordinary LAN HTTP. No desktop notifications, browser security exceptions, or server changes are needed.

## Settings

Extend the existing Settings popover below the unchanged sending controls. Store both preferences in the browser like the sending mode.

- **Enable notifications** (off by default) controls the tab indicators and sound together. Turning it off restores the original favicon and title without clearing unread chats.
- **Sound interval** (30 seconds by default) sets the minimum gap between signals across all chats. Keep the value when disabled.

## Attention and sound

- Use the existing unread chat markers as the only source for both visual and sound notifications. Leave chat cards and acknowledgement rules unchanged.
- Prefix “Subfleet Monitor” with the number of marked chats. Show a red favicon dot if any marker is red (Failed), otherwise green (Updated). Update immediately and restore the original title and icon when no markers remain.
- Play one short, quiet signal for a new unread outcome, subject to the shared interval.
- Suppress further sounds during the interval without queuing reminders. Avoid duplicate sounds across tabs and do not replay history on enable, reload, or reconnect. If browser autoplay restrictions prevent sound, keep visual indicators working.

[Interactive mockup](mockup.html): compare Settings, switch attention states, and try a burst of ten completions.
