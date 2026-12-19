# Web Workbench: RM12 live acceptance feedback

First trial of build `dev-0a82dc3` with a fresh state directory and Pi 1.10.0. All findings are open. Screenshot numbers refer to the original trial report: (1) New chat, (2) Pi starting, (3) Pi launch failed.

## Summary

The first Pi chat failed before the first message could be sent. The interface made the task harder at every step: selecting a folder, starting a chat, understanding what was running, and recovering from failure. The common concern is that the interface asks people to interpret internal launch states instead of showing what they can do next.

## Findings

### FND.01: No way to browse folders on first use

**Location:** New chat > Workspace (screenshot 1).

The only entry was `Other folder…`. Selecting it left a text field with the placeholder `/path/on/subfleet/host`. With no previous chats, there was no list of actual folders to choose from. A person connecting from another device had to know and type the exact path on the Subfleet host.

**Expected:** Let people browse and select a directory on the host even on first use. Manual path entry should be optional.

### FND.02: Creating a chat requires an unexplained workspace review

**Location:** New chat > `Review workspace` (screenshot 1 and trial report).

After choosing a folder and an orchestrator, the primary action asks the person to review the workspace, then take another step to open the chat. The label does not explain what needs reviewing or indicate that the goal is to create a chat.

**Expected:** Offer one clear action such as `Start chat` after selection. Do not turn routine directory validation into a separate user decision. This extra step compounds the friction in FND.01.

### FND.03: Stop appears before the first request

**Location:** Chat header and transcript during startup (screenshot 2).

Immediately after creation, the empty chat showed an enabled `Stop` button alongside `working`, `starting`, and `0 active`. The only transcript entry was `launch bound`. No message or command had been sent. Nothing explained what `Stop` would interrupt.

**Expected:** Distinguish preparing a chat from carrying out a request. Show a clear startup status, not a control that implies a user task is running.

### FND.04: Pi never becomes ready for the first message

**Location:** Managed Pi chat in `/home/rvnikulenk/dev/nrw/ideas` (screenshots 2 and 3).

The transcript showed `launch bound` at 12:27:52, then `observation lost` and `failed` at 12:28:22. `Send` remained disabled. The exact diagnostic was:

```text
wait for Pi extension and active Subfleet tools (check mcp.json overrides): context deadline exceeded
```

**Expected:** A newly opened Pi chat becomes ready to accept the first message. This failure blocks the trial regardless of how the error is displayed.

Tracked as [ISS.15](../../issues/pi-managed-chat-readiness-timeout/problem.md).

### FND.05: One failure appears as multiple errors and statuses

**Location:** Chat header, transcript, composer and chat list (screenshot 3).

The same diagnostic from FND.04 appeared in the transcript and above the input. The header alone showed `failed` twice, separated by the edit icon. The transcript and chat list also marked the chat as failed. The composer said `Reopen this chat to continue` while the header offered `Retry launch`. It was unclear whether these were different problems or different recovery steps.

**Expected:** Show one unambiguous status in the header and explain the failure once in the open chat, with a consistent next action. Keep the full diagnostic accessible without repeating it.

### FND.06: Sidebar controls do not make panel visibility predictable

**Location:** Top bar `Chats` and `Activity` buttons, left and right panel headers (screenshots 2 and 3 and trial report).

The top buttons look like navigation choices but affect the side panels. Each panel also has pin and close controls. During use, panels appeared and disappeared without a clear relationship between those controls and the resulting layout. The screenshots show the controls, not the sequence of clicks.

**Expected:** Use familiar left and right sidebar toggles that show which panel they control and whether it is open. Opening, closing and pinning a panel should have predictable effects without requiring trial and error.

### FND.07: Retry launch and Stop compete after failure

**Location:** Chat header after the Pi timeout (screenshot 3).

After FND.04, `Retry launch` appeared beside a disabled `Stop`. There was no running operation to stop. Unlike FND.03, this is a recovery state, not startup.

**Expected:** Replace `Stop` with `Retry launch` in the same position when retry is the applicable action. Do not keep an unusable action beside it.

## Assumptions

None. The diagnostic suggests checking `mcp.json` overrides; it does not establish that an override caused the timeout.

## Open questions

### QST.01: Why did Pi fail to become ready?

**Impact: High.** The screenshots establish the 30-second wait and failure, not its cause. Correlate the recorded attempt with daemon and Pi startup diagnostics to identify what failed before testing a fix. Verify recovery by opening a fresh Pi chat and checking that it accepts input.

### QST.02: Which interactions produce unexpected sidebar changes?

**Impact: Medium.** The report establishes the usability problem but not a reproducible sequence. During the next UI check, record the initial panel and pin states, viewport width, actions and resulting visibility of both panels. This will distinguish unclear controls from unintended state changes.
