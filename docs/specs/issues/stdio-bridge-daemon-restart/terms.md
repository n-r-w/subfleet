# Two different sessions

- **MCP HTTP session:** The negotiated transport connection between a bridge and a daemon, identified by `Mcp-Session-Id`. Protocol `initialize` establishes this connection.
- **Subfleet session:** A stored conversation belonging to an orchestrator. The Subfleet `init` *tool* creates an orchestrator; it does not perform protocol initialization. See the [project glossary](../../../terms.md).
