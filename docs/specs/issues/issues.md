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
| ISS.20 | Fixed | [Managed Pi chats cannot steer an active reply](pi-managed-steering/problem.md) |
| ISS.21 | Fixed | [The composer does not explain why Steer becomes Queue](web-steer-fallback/problem.md) |
| ISS.22 | Fixed | [Related queued messages reach the assistant in separate turns](web-queue-grouped-delivery/problem.md) |
| ISS.23 | Fixed | [Finishing an edit leaves the queue paused](web-queue-edit-pause/problem.md) |
| ISS.24 | Fixed | [A pending edit prevents opening another message](web-queue-switch-edit/problem.md) |
| ISS.25 | Fixed | [Save and Cancel scroll out of reach during queue editing](web-queue-edit-actions/problem.md) |
| ISS.26 | Fixed | [Scrolling hides queue controls and obscures message boundaries](web-queue-list-layout/problem.md) |
| ISS.27 | Fixed | [Back and Stop are adjacent in subagent details](web-session-back-stop/problem.md) |
| ISS.28 | Fixed | [Flat thinking rows shift icons, text and timestamps](web-activity-row-alignment/problem.md) |
| ISS.29 | Fixed | [Thinking previews expose Markdown delimiters and flatten line boundaries](web-thinking-preview-format/problem.md) |
| ISS.30 | Fixed | [Collapsed tool rows show only a name despite available content](web-tool-preview-fallback/problem.md) |
| ISS.31 | Fixed | [A separate failure or stop cannot reliably identify the interrupted answer](web-interrupted-answer-identity/problem.md) |
| ISS.32 | Fixed | [The slash menu omits skills available in the active assistant](web-slash-skill-discovery/problem.md) |
| ISS.33 | Fixed | [The /new workspace test intermittently observes the home directory](web-new-chat-workspace-test/problem.md) |
| ISS.34 | Fixed | [Chat stops following the latest message after direct Send but not Queue](web-chat-auto-follow/problem.md) |
| ISS.35 | Fixed | [Long diff lines extend beyond the right edge](web-diff-word-wrap/problem.md) |
| ISS.36 | Fixed | [The chat scrollbar track looks cut off at both ends](web-chat-scrollbar/problem.md) |
| ISS.37 | Fixed | [Subfleet MCP calls appear as raw tool rows and duplicate structured workflow and delegation events](subfleet-mcp-raw-tool-events/problem.md) |
| ISS.38 | Fixed | [Web UI initial load over the internet transfers an uncompressed 1.68 MB monolithic JavaScript bundle](web-remote-cold-load-performance/problem.md) |
| ISS.39 | Fixed | [Chat header shows a pointless Cancel button while starting](web-starting-cancel-button/problem.md) |
| ISS.40 | Fixed | [Pasting images during chat startup fails with "Images unavailable" and exposes internal startup state in the composer](web-starting-composer-and-images/problem.md) |
| ISS.41 | Open | [Artificial host image limits](web-image-limits-and-attachment-ux/problem.md) (visual attachment and queue-editor UI defects consolidated into [`RM21`](../../roadmap.md#rm21implemented-web-workbench-unified-visual-interface-rebuild)) |
| ISS.42 | Fixed | [`TaskLifecycleRecovery.test.tsx` intermittently fails on `Stop & Delete` button loading state](web-task-lifecycle-recovery-test-flake/problem.md) |
| ISS.43 | Fixed | [Inconsistent card timing, verbose subagent header metadata, and fragmented date/time/duration formatting across UI views](web-ui-time-and-metadata-consistency/problem.md) |
| ISS.44 | Canceled | [Inconsistent icons and verbose status and badge labels in `subfleet watch`](watch-tui-icons-and-labels/problem.md) (removed in [`RM27`](../../roadmap.md#rm27implemented-remove-subfleet-watch-sfw-terminal-monitor)) |
| ISS.45 | Fixed | [Unprioritized single-line truncation crushes workflow labels and primary metadata behind free-text previews](web-information-display-priority/problem.md) |
| ISS.46 | Superseded | [Main Chat mixes child subagent workflow transitions into the parent stream, overloads entity icons, and formats delegation and wait rows inconsistently](../features/web-workbench-visual-rebuild/problem.md) (consolidated into [`RM21`](../../roadmap.md#rm21implemented-web-workbench-unified-visual-interface-rebuild)) |
| ISS.47 | Fixed | [Inconsistent framing between the docked Archive footer and the floating chat composer](web-composer-footer-consistency/problem.md) ([analysis and proposals](web-composer-footer-consistency/analysis.md)) |
| ISS.48 | Open | [Unread chat indicator triggers on internal subagent and workflow activity during active work](web-chat-unread-indicator/problem.md) |
| ISS.49 | Open | [Antigravity steering can cut off a subagent or report delivery too early in chat](acp-antigravity-steering-delivery/problem.md) |
| ISS.50 | Fixed | [Local images in agent answers appear broken instead of opening inline](../features/web-monitor-file-viewer/prd.md#functional-requirements) |
| ISS.51 | Open | [Outgoing messages in Web Workbench can disappear, repeat or reach the wrong reply](web-outgoing-messages/problem.md) |
