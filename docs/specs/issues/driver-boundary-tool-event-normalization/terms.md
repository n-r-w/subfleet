# ISS.53: Tool event terminology

Use the [project glossary](../../../terms.md) for backend, driver, profile and driver event, and [ISS.37 definitions](../subfleet-mcp-raw-tool-events/prd.md#definitions) for MCP identity and server ownership.

- **Tool name**: The operation's name, independent of the particular invocation. A name can be known even when its server is unknown.
- **Invocation**: One execution of a tool, including its initial call, updates and result. Two calls with the same name are still separate invocations.
- **Subject**: The target or concise description of one invocation, such as a search query, path or command.
- **Descriptive title**: Backend-provided display text describing a particular invocation. A title field can also carry a genuine name; the field alone does not establish which it is.
- **Fallback label**: A stable operation category or neutral label used for display when the exact name is unknown. It is not evidence of tool or server identity.
- **Tool arguments**: The input object belonging to the invoked tool, distinct from any transport envelope that carries it.
- **Semantic preservation**: Retaining argument names, value types, values and nesting. Object key order, whitespace outside strings and equivalent JSON encodings are not significant.
