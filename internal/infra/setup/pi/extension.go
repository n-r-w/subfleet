package pi

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"

	piuc "github.com/n-r-w/subfleet/internal/usecase/setup/pi"
)

// reservedCLIFlagList returns all 42 built-in Pi 1.10.0 CLI long flags that agent_name must not collide with.
func reservedCLIFlagList() []string {
	return []string{
		"agent-dir",
		"api-key",
		"append-system-prompt",
		"approve",
		"continue",
		"exclude-tools",
		"export",
		"extension",
		"fork",
		"help",
		"list-models",
		"mode",
		"model",
		"models",
		"name",
		"no-approve",
		"no-builtin-tools",
		"no-context-files",
		"no-extensions",
		"no-mcp",
		"no-prompt-templates",
		"no-session",
		"no-skills",
		"no-themes",
		"no-tools",
		"offline",
		"print",
		"prompt-template",
		"provider",
		"resume",
		"session",
		"session-dir",
		"session-id",
		"skill",
		"system-prompt",
		"theme",
		"thinking",
		"tools",
		"tui-mode",
		"use-theme",
		"verbose",
		"version",
	}
}

// extensionConfigWire is the JSON configuration object embedded into extensions/subfleet.ts.
type extensionConfigWire struct {
	// HookArgs contains the daemon flags passed to every hook subprocess.
	HookArgs []string `json:"hookArgs"`
	// Binary is the Subfleet executable path invoked by extension hooks.
	Binary string `json:"binary"`
	// ClientName is the client identifier passed to `subfleet hook <client>`.
	ClientName string `json:"clientName"`
	// FlagName is the Pi CLI boolean flag enabling orchestrator mode.
	FlagName string `json:"flagName"`
	// Instructions is the orchestrator prompt text injected in orchestrator mode.
	Instructions string `json:"instructions"`
	// ReplaceSystemPrompt replaces Pi's custom system prompt instead of adding a section.
	ReplaceSystemPrompt bool `json:"replaceSystemPrompt"`
	// HasTools reports whether Tools defines an explicit allowlist.
	HasTools bool `json:"hasTools"`
	// Tools lists allowed tool names or glob patterns when HasTools is true.
	Tools []string `json:"tools"`
	// ExcludeTools lists tool names or glob patterns blocked in orchestrator mode.
	ExcludeTools []string `json:"excludeTools"`
}

// extensionTemplate is the TypeScript source template rendered into extensions/subfleet.ts.
const extensionTemplate = `%s
import { spawn } from "node:child_process";

const CONFIG = %s;

const HOOK_TIMEOUT_MS = 5000;
const POST_TOOL_TIMEOUT_MS = 3000;
const MCP_SUBFLEET_PREFIX = "mcp__subfleet__";
const DISABLED_TOOL_REASON = "Tool disabled by Subfleet orchestrator configuration.";

function globToRegExp(pattern: string): RegExp {
  const escaped = pattern.replace(/[.+?^${}()|[\]\\]/g, "\\$&").replace(/\*/g, ".*");
  return new RegExp("^" + escaped + "$");
}

function isMcpTool(name: string): boolean {
  return (
    name.startsWith("mcp__") ||
    name === "list_mcp_resources" ||
    name === "list_mcp_resource_templates" ||
    name === "read_mcp_resource"
  );
}

function isMcpToolPattern(pattern: string): boolean {
  return isMcpTool(pattern);
}

const allowlistFiltersMcp = CONFIG.hasTools && CONFIG.tools.some((p: string) => isMcpToolPattern(p));
const excludeActive = CONFIG.excludeTools.length > 0;
const allowMatchers = CONFIG.tools.map(globToRegExp);
const excludeMatchers = CONFIG.excludeTools.map(globToRegExp);

function matchesAllow(name: string): boolean {
  return allowMatchers.some((re: RegExp) => re.test(name));
}

function matchesExclude(name: string): boolean {
  return excludeMatchers.some((re: RegExp) => re.test(name));
}

function isToolAllowed(name: string): boolean {
  if (excludeActive && matchesExclude(name)) {
    return false;
  }
  if (!CONFIG.hasTools) {
    return true;
  }
  if (matchesAllow(name)) {
    return true;
  }
  return !allowlistFiltersMcp && isMcpTool(name);
}

function runHook(args: string[], payload: unknown, timeoutMs: number): Promise<string> {
  return new Promise((resolve) => {
    let settled = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const finish = (value: string) => {
      if (settled) {
        return;
      }
      settled = true;
      if (timer !== undefined) {
        clearTimeout(timer);
      }
      resolve(value);
    };

    let child: ReturnType<typeof spawn>;
    try {
      child = spawn(CONFIG.binary, [...args, ...CONFIG.hookArgs], {
        shell: false,
        stdio: ["pipe", "pipe", "ignore"],
      });
    } catch {
      finish("");
      return;
    }

    timer = setTimeout(() => {
      try {
        child.kill();
      } catch {
        // ignore kill errors
      }
      finish("");
    }, timeoutMs);

    let stdout = "";
    if (child.stdout) {
      child.stdout.setEncoding("utf8");
      child.stdout.on("data", (chunk: string) => {
        stdout += chunk;
      });
    }

    child.on("error", () => {
      finish("");
    });

    if (child.stdin) {
      child.stdin.on("error", () => {
        // ignore broken pipe errors on stdin
      });
      try {
        child.stdin.end(JSON.stringify(payload));
      } catch {
        // ignore write errors
      }
    }

    child.on("close", (code: number | null) => {
      if (code !== 0) {
        finish("");
        return;
      }
      try {
        const parsed = JSON.parse(stdout);
        if (parsed && typeof parsed.content === "string") {
          finish(parsed.content);
          return;
        }
      } catch {
        // fail open on malformed hook reply
      }
      finish("");
    });
  });
}

export default function (pi: any) {
  pi.registerFlag(CONFIG.flagName, {
    description: "Enable Subfleet orchestrator instructions and tool settings",
    type: "boolean",
    default: false,
  });

  const isOrchestratorActive = (): boolean =>
    !process.env.SUBFLEET_SESSION_ID && Boolean(pi.getFlag(CONFIG.flagName));

  let pendingHookContext = "";
  let contextInjected = false;

  pi.on("session_start", async (event: any, ctx: any) => {
    pendingHookContext = "";
    contextInjected = false;
    const sessionId = ctx?.sessionManager?.getSessionId?.() ?? "";
    const cwd = ctx?.cwd ?? process.cwd();
    const reason = typeof event?.reason === "string" ? event.reason : "";
    const content = await runHook(
      ["hook", CONFIG.clientName, "session-start", "--managed-by-hooks"],
      { session_id: sessionId, cwd, reason },
      HOOK_TIMEOUT_MS,
    );
    pendingHookContext = content;
  });

  pi.on("session_compact", async (_event: any, ctx: any) => {
    pendingHookContext = "";
    contextInjected = false;
    const sessionId = ctx?.sessionManager?.getSessionId?.() ?? "";
    const cwd = ctx?.cwd ?? process.cwd();
    const content = await runHook(
      ["hook", CONFIG.clientName, "compact", "--managed-by-hooks"],
      { session_id: sessionId, cwd },
      HOOK_TIMEOUT_MS,
    );
    pendingHookContext = content;
  });

  pi.on("before_agent_start", async (event: any) => {
    if (isOrchestratorActive()) {
      if (CONFIG.instructions && event?.systemPromptOptions) {
        if (CONFIG.replaceSystemPrompt) {
          event.systemPromptOptions.customPrompt = CONFIG.instructions;
        } else {
          if (!event.systemPromptOptions.sections) {
            event.systemPromptOptions.sections = {};
          }
          event.systemPromptOptions.sections["subfleet_orchestrator"] = CONFIG.instructions;
        }
      }
      if (CONFIG.hasTools || excludeActive) {
        const activeSet = new Set<string>(pi.getActiveTools());
        let nextTools: string[];
        if (CONFIG.hasTools) {
          const allTools = pi.getAllTools();
          nextTools = allTools
            .filter((t: any) => {
              if (!isToolAllowed(t.name)) {
                return false;
              }
              if (matchesAllow(t.name)) {
                return (
                  !t.exposure ||
                  t.exposure === "direct" ||
                  t.exposure === "model-only" ||
                  activeSet.has(t.name)
                );
              }
              return activeSet.has(t.name);
            })
            .map((t: any) => t.name);
        } else {
          nextTools = pi.getActiveTools().filter((name: string) => isToolAllowed(name));
        }
        pi.setActiveTools(nextTools);
      }
    }

    if (pendingHookContext) {
      const content = pendingHookContext;
      pendingHookContext = "";
      contextInjected = false;
      return {
        message: {
          customType: "subfleet",
          content,
          display: false,
        },
      };
    }
    return undefined;
  });

  pi.on("context", async (event: any) => {
    if (!pendingHookContext) {
      return undefined;
    }
    contextInjected = true;
    const messages = Array.isArray(event?.messages) ? event.messages : [];
    return {
      messages: [
        ...messages,
        {
          role: "custom",
          customType: "subfleet",
          content: pendingHookContext,
          display: false,
          timestamp: Date.now(),
        },
      ],
    };
  });

  pi.on("agent_end", async () => {
    if (contextInjected) {
      pendingHookContext = "";
      contextInjected = false;
    }
  });

  pi.on("tool_call", async (event: any) => {
    if (isOrchestratorActive() && (CONFIG.hasTools || excludeActive)) {
      if (typeof event?.toolName === "string" && !isToolAllowed(event.toolName)) {
        return {
          block: true,
          reason: DISABLED_TOOL_REASON,
        };
      }
    }
    return undefined;
  });

  pi.on("tool_result", async (event: any, ctx: any) => {
    const sessionId = ctx?.sessionManager?.getSessionId?.() ?? "";
    if (typeof event?.toolName === "string" && event.toolName.startsWith(MCP_SUBFLEET_PREFIX) && sessionId) {
      await runHook(
        ["hook", CONFIG.clientName, "post-tool"],
        {
          session_id: sessionId,
          tool_name: event.toolName,
          tool_input: event.input ?? null,
          tool_response: event.structuredContent ?? event.content ?? null,
        },
        POST_TOOL_TIMEOUT_MS,
      );
    }
  });
}
`

// RenderExtension validates the Pi CLI flag against built-in flags and renders extensions/subfleet.ts.
func (*Store) RenderExtension(spec piuc.ExtensionSpec) ([]byte, error) {
	if strings.TrimSpace(spec.OwnershipMarker) == "" {
		return nil, errors.New("extension ownership marker is required")
	}
	if slices.Contains(reservedCLIFlagList(), spec.FlagName) {
		return nil, fmt.Errorf(
			"orchestrator agent_name %q conflicts with reserved Pi CLI flag --%s; choose a different agent_name",
			spec.FlagName,
			spec.FlagName,
		)
	}

	tools := []string{}
	hasTools := false
	if configuredTools, ok := spec.Tools.Get(); ok {
		hasTools = true
		tools = append(tools, configuredTools...)
	}

	excludeTools := []string{}
	if configuredExclude, ok := spec.ExcludeTools.Get(); ok {
		excludeTools = append(excludeTools, configuredExclude...)
	}

	cfgBytes, err := json.Marshal(extensionConfigWire{
		HookArgs:            spec.HookArgs,
		Binary:              spec.BinaryPath,
		ClientName:          spec.ClientName,
		FlagName:            spec.FlagName,
		Instructions:        spec.Instructions,
		ReplaceSystemPrompt: spec.ReplaceSystemPrompt,
		HasTools:            hasTools,
		Tools:               tools,
		ExcludeTools:        excludeTools,
	}, json.Deterministic(true))
	if err != nil {
		return nil, fmt.Errorf("encode Pi extension config: %w", err)
	}

	return fmt.Appendf(nil, extensionTemplate, spec.OwnershipMarker, string(cfgBytes)), nil
}
