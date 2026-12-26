# Terms and Definitions

See also the [Subfleet glossary](../../../terms.md) and the [Web Workbench glossary](../web-workbench/terms.md).

- **Conversation history**: The recorded turns of a managed chat or a delegated subagent session, including user inputs, assistant replies, reasoning, tool invocations, and tool outputs.
- **Session memory**: The searchable, verbatim record of past and current managed chats and their delegated subagent sessions that an agent or operator can consult on demand with exact provenance back to the source turn.
- **Provenance**: Source attribution accompanying a retrieved passage or match, identifying the originating conversation (and subagent role, when applicable), timestamp, content category, and turn coordinates needed to inspect surrounding turns verbatim.
- **Task tree**: A managed chat together with all delegated subagent sessions (including nested delegations) launched during that chat.
- **Workspace history**: All recorded managed chats and delegated subagent sessions belonging to the same logical repository (across its main checkout and linked worktrees) or non-Git directory.
- **Verbatim recall**: Retrieving exact original passages from conversation history on demand rather than relying on lossy write-time summaries or unsolicited per-turn context injection.
- **Content category**: The classification of a recorded turn fragment into conversation text (user input and assistant replies), reasoning, tool invocation, or tool output.
- **Exchange context**: The surrounding prompt-and-answer framing of a retrieved passage (opening request, matching passage, and concluding reply) shown so a reader can judge relevance and outcome without reading the entire conversation.
- **Literal scan**: Exact substring lookup across the complete text of a single conversation, proving presence or absence without pattern syntax ambiguity.
- **Session overview**: A bounded chronological digest of a long conversation or subagent run that surfaces its opening request, concluding outcome, and key intermediate shifts without requiring a search query.
- **Archived conversation**: A finished or inactive managed chat hidden from the active sidebar list while remaining stored in Subfleet and available for inspection and recall.
- **Excluded project**: A project explicitly opted out of session memory indexing so its conversations are neither indexed for recall nor sent to external retrieval services.
