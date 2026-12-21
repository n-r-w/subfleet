# Tool Call Expansion Glossary

See the [Subfleet glossary](../../../terms.md) and the [Web Workbench glossary](../web-workbench/terms.md) for general project terminology.

- **Compact scalar argument**: A single-line tool argument whose formatted value fits cleanly on one short line (such as a numeric timeout, boolean flag, or short path) and displays in a two-column key-value grid.
- **Framed output block**: A bordered monospace container with a header strip (label and copy action), a bounded scrollable viewport, an overflow fade indicator, and an inline expand/collapse height toggle when content exceeds the cap.
- **Height cap**: The default maximum viewport height applied to a framed output block before inner scrolling and the full-height toggle activate.
- **Long argument block**: A tool argument whose formatted value spans multiple lines or exceeds the compact scalar length threshold, rendered at full body width inside a framed output block rather than inside the two-column scalar grid.
- **Tool call header**: The clickable single-line disclosure trigger row (`<summary>` in Main Chat Timeline or Ant Design Collapse header in Subagent Transcript) displaying the disclosure chevron, entity icon, tool identity, optional preview when collapsed, failure status, and timestamp.
- **Tool subject**: The single-line summary string extracted for a tool call from its primary target argument (such as `command`, `query`, `pattern`, or `path`) or native tool title.
