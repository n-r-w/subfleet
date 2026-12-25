# Background command results terms

See the [Subfleet glossary](../../../terms.md) for shared terms.

- Background command: a shell or tool command whose initial tool invocation confirms that execution continues asynchronously and whose final output and exit outcome arrive later as a separate backend event.
- Launch receipt: the immediate response returned by the initial tool invocation confirming that a command started in the background (for example, assigning a backend task identifier) rather than reporting command completion.
- Completion event: the asynchronous backend report containing a background command's output and terminal success or failure status.
- Original command row: the single tool row created in chat or subagent history at the point where the command was invoked.
