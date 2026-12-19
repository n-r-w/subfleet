# Issues

| ID | Status | Issue |
| --- | --- | --- |
| ISS.01 | Fixed | [An open stdio bridge stops working after a daemon restart](stdio-bridge-daemon-restart/problem.md) |
| ISS.02 | Fixed | [Antigravity `tmux_session` runtime defects: backgrounded tool-call desync, detached child process teardown, and shared state-directory contention](antigravity-background-tool-call-desync/problem.md) |
| ISS.03 | Fixed | [Codex `app-server` orchestrator sessions do not receive Subfleet orchestrator instructions](codex-app-server-orchestrator-instructions/problem.md) |
| ISS.04 | Fixed | [Codex async user-messaging tools break non-interactive Subfleet subagent delegation](codex-subagent-async-user-messaging/problem.md) |
| ISS.05 | Fixed | [A follow-up can fail when workflow activity is recorded during cold session resume](cold-session-workflow-append/problem.md) |
| ISS.06 | Fixed | [Expanded watch omits arguments expected by the recovery case for a failed `subagent_list`](watch-recovered-subagent-list/problem.md) |
| ISS.07 | Fixed | [MCP tool descriptions, input schemas, annotations, and companion guidance have gaps and inconsistencies for agents](mcp-tool-descriptions-minimal-sufficiency/problem.md) |
| ISS.08 | Fixed | [Session header `Last change` timestamp stays stale during active work and should be replaced with agent work duration](session-header-last-change-duration/problem.md) |
| ISS.09 | Fixed | [Antigravity ACP sessions in the web UI ignore the Steer sending mode and remain locked to Queue while working](acp-antigravity-web-steering/problem.md) |
| ISS.10 | Fixed | [Web Workbench keeps submitted text in the composer and duplicates "Sending" status while an admitted message awaits delivery acknowledgement](web-composer-admitted-sending-duplication/problem.md) |
| ISS.11 | Fixed | [Web Workbench opens attached images in a new tab/page instead of an in-page preview, risking loss of composer draft](web-image-attachment-lightbox/problem.md) |
| ISS.12 | Fixed | [Copy button placement and visibility are inconsistent between main chat history and subagent transcripts](web-copy-button-inconsistency/problem.md) |
| ISS.13 | Fixed | [Antigravity ACP resume and default-model launch skip model-catalog readiness checks, causing resumed turns to fail with `MODEL_PLACEHOLDER_*` and be misclassified as poisoned](acp-antigravity-resume-empty-model-catalog/problem.md) |
| ISS.14 | Fixed | [Managed chats become permanently blocked and unresumable after recoverable failures, handle-cleanup errors, or unacknowledged stops, with misleading diagnostics and UI](managed-chat-permanent-block-resumability/problem.md) |
| ISS.15 | Fixed | [Newly opened Pi managed chat times out waiting for Pi extension and Subfleet tools](pi-managed-chat-readiness-timeout/problem.md) |
| ISS.16 | Fixed | [Web Workbench `@` file-mention autocomplete lacks relevance ranking, directory support, and clear result presentation](web-at-mention-search-ranking/problem.md) |
| ISS.17 | Fixed | [Web Workbench slash-command autocomplete exposes internal source labels (`ACP`, `Subfleet`) and uses loose fuzzy ranking](web-slash-command-autocomplete/problem.md) |
| ISS.18 | Fixed | [Model switching hides ACP thinking levels while idle and fails to restore previous thinking levels](web-model-thinking-selection/problem.md) |
| ISS.19 | Fixed | [Sending a message to a cold or starting chat shows no message or progress in the chat stream until backend launch completes](web-cold-send-progress/problem.md) |
| ISS.20 | Open | [Managed Pi chats cannot steer an active reply](pi-managed-steering/problem.md) · [Proposal](pi-managed-steering/solution.md) |
| ISS.21 | Open | [The composer does not explain why Steer becomes Queue](web-steer-fallback/problem.md) · [Proposal](web-steer-fallback/solution.md) |
| ISS.22 | Open | [Related queued messages reach the assistant in separate turns](web-queue-grouped-delivery/problem.md) · [Proposal](web-queue-grouped-delivery/solution.md) |
| ISS.23 | Open | [Finishing an edit leaves the queue paused](web-queue-edit-pause/problem.md) · [Proposal](web-queue-edit-pause/solution.md) |
| ISS.24 | Open | [A pending edit prevents opening another message](web-queue-switch-edit/problem.md) · [Proposal](web-queue-switch-edit/solution.md) |
| ISS.25 | Open | [Save and Cancel scroll out of reach during queue editing](web-queue-edit-actions/problem.md) · [Proposal](web-queue-edit-actions/solution.md) |
| ISS.26 | Open | [Scrolling hides queue controls and obscures message boundaries](web-queue-list-layout/problem.md) · [Proposal](web-queue-list-layout/solution.md) |
| ISS.27 | Open | [Back and Stop are adjacent in subagent details](web-session-back-stop/problem.md) · [Proposal](web-session-back-stop/solution.md) |
| ISS.28 | Open | [Flat thinking rows shift icons, text and timestamps](web-activity-row-alignment/problem.md) · [Proposal](web-activity-row-alignment/solution.md) |
| ISS.29 | Open | [Thinking previews expose Markdown delimiters and flatten line boundaries](web-thinking-preview-format/problem.md) · [Proposal](web-thinking-preview-format/solution.md) |
| ISS.30 | Open | [Collapsed tool rows show only a name despite available content](web-tool-preview-fallback/problem.md) · [Proposal](web-tool-preview-fallback/solution.md) |
| ISS.31 | Open | [A separate failure or stop cannot reliably identify the interrupted answer](web-interrupted-answer-identity/problem.md) · [Proposal](web-interrupted-answer-identity/solution.md) |
| ISS.32 | Open | [The slash menu omits skills available in the active assistant](web-slash-skill-discovery/problem.md) · [Proposal](web-slash-skill-discovery/solution.md) |
| ISS.33 | Open | [The /new workspace test intermittently observes the home directory](web-new-chat-workspace-test/problem.md) · [Proposal](web-new-chat-workspace-test/solution.md) |
| ISS.34 | Open | [Chat stops following the latest message after direct Send but not Queue](web-chat-auto-follow/problem.md) · [Proposal](web-chat-auto-follow/solution.md) |
| ISS.35 | Open | [Long diff lines extend beyond the right edge](web-diff-word-wrap/problem.md) · [Proposal](web-diff-word-wrap/solution.md) |
| ISS.36 | Open | [The chat scrollbar track looks cut off at both ends](web-chat-scrollbar/problem.md) · [Proposal](web-chat-scrollbar/solution.md) |
