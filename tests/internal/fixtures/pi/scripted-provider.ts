import { createAssistantMessageEventStream } from '@earendil-works/pi-ai';
import { createMcpExtension, type ExtensionAPI } from '@earendil-works/pi-coding-agent';
import { readFileSync } from 'node:fs';

// Signal test-controlled native input milestones over the same private callback server.
async function inputSignal(path: string, value: unknown) {
  const response = await fetch(process.env.SUBFLEET_FIXTURE_URL + path, { method: 'POST', body: JSON.stringify(value) });
  await response.json();
}

// The test supplies each model response after inspecting the actual provider input.
export default async function (pi: ExtensionAPI) {
  process.env.TMPDIR = process.env.SUBFLEET_FIXTURE_SPILL_DIR;
  if (process.env.SUBFLEET_SESSION_ID) {
    const [command, ...args] = JSON.parse(readFileSync(process.env.SUBFLEET_FIXTURE_MCP, 'utf8'));
    pi.registerMcpServer('subfleet', { command, args, exposure: 'direct' });
    await createMcpExtension()(pi);
  }
  pi.on('input', async (event, ctx) => {
    if (!['delegated-running-steer', 'parked-racing-steer'].includes(event.text)) return;
    await inputSignal('/input', event.text);
    // Queue insertion follows the handler in Pi's prompt continuation. The next
    // event-loop turn observes it while the current model response is still gated.
    setImmediate(() => void inputSignal('/queued', { text: event.text, pending: ctx.hasPendingMessages() }));
  });
  const cost = { input: 0, output: 0, cacheRead: 0, cacheWrite: 0 };
  pi.registerProvider('subfleet-fixture', {
    api: 'openai-completions', baseUrl: 'http://127.0.0.1:1', apiKey: 'fixture',
    models: [{ id: 'scripted', name: 'Scripted', reasoning: false, input: ['text'], contextWindow: 64000, maxTokens: 1024, cost }],
    streamSimple(model, context, options) {
      const stream = createAssistantMessageEventStream();
      void (async () => {
        let errorMessage: string | undefined;
        let content = [];
        try {
          const path = process.env.SUBFLEET_SESSION_ID ? '/child' : '/model';
          // Pi can send tool inventory as ordered deltas on system messages.
          const tools = new Map((context.tools ?? []).map(tool => [tool.name, tool.parameters]));
          for (const message of context.messages) {
            if (message.role !== 'system') continue;
            for (const tool of message.toolsAdded ?? []) tools.set(tool.name, tool.parameters);
            for (const name of message.toolsRemoved ?? []) tools.delete(name);
          }
          const response = await fetch(process.env.SUBFLEET_FIXTURE_URL + path, {
            method: 'POST', headers: { 'X-Fixture-Session': process.env.SUBFLEET_SESSION_ID ?? '' }, body: JSON.stringify({
              messages: context.messages.filter(message => message.role !== 'system'),
              tools: [...tools].map(([name, parameters]) => ({ name, parameters })),
            }), signal: options?.signal,
          });
          const reply = await response.json();
          content = reply.content ?? [];
          errorMessage = reply.error;
        } catch (error) {
          errorMessage = String(error);
        }
        const reason = content.some(block => block.type === 'toolCall') ? 'toolUse' : 'stop';
        const failureReason = options?.signal?.aborted ? 'aborted' : 'error';
        const assistant = {
          role: 'assistant', api: model.api, provider: model.provider, model: model.id, content,
          stopReason: errorMessage ? failureReason : reason, errorMessage, timestamp: Date.now(),
          usage: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, totalTokens: 0, cost: { ...cost, total: 0 } },
        };
        stream.push(errorMessage ? { type: 'error', reason: failureReason, error: assistant } : { type: 'done', reason, message: assistant });
        stream.end(assistant);
      })();
      return stream;
    },
  });
}
