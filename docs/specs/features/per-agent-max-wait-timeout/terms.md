# Per-Agent Maximum Wait Timeout Glossary

See the [Subfleet glossary](../../../terms.md) and [Unified Web Workbench Headers and Wait Handling glossary](../workbench-headers-and-wait-handling/terms.md) for general project and wait-handling terminology.

- **Configured wait limit**: Optional positive integer ceiling in seconds (`max_wait_seconds`) configured on a delegated role (`agents.<name>`) or a managed orchestrator launch profile (`orchestrator.managed.<name>`) to cap how long that caller may block in a single `subagent_wait` call.
- **Effective wait policy**: Resulting `WaitPolicy` (`default` and optional `maximum`) advertised in `tools/list` and enforced on `subagent_wait` for a caller after combining any applicable driver host wait limit and configured wait limit.
- **Prompt cache TTL**: Provider-enforced idle expiration window for cached conversation prefixes, after which the next model request re-processes the full prompt context at uncached input pricing.
