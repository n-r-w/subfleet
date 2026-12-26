import { Type } from 'typebox';
import type { ExtensionAPI } from '@earendil-works/pi-coding-agent';

// The fixture only uses the version-one command source from the discovery bus.
interface CommandCoordinator {
  /** Discovery protocol version. */
  version: number;
  /** Attach to the command side of the current request. */
  attach(category: 'command'): {
    open(taskId: string, hooks: {
      runSignal: AbortSignal | undefined;
      cleanup: () => Promise<void> | undefined;
    }): {
      signal: AbortSignal;
      publish(draft: {
        type: 'custom_message';
        customType: 'background-task-result';
        display: boolean;
        content: string;
        details: {
          taskId: string;
          toolName: 'bash';
          label: string;
          status: 'failed' | 'completed';
          durationMs: number;
          error?: string;
          summary?: string;
        };
      }): void;
      fail(cause: unknown): void;
    } | undefined;
  };
}

// Stand-in for the optional command source, sharing the real coordinator and shell gate.
export default function (pi: ExtensionAPI) {
  let next = 0;
  pi.registerTool({
    name: 'bash', label: 'Bash', description: 'Run a fixture command',
    parameters: Type.Object({ command: Type.String(), background: Type.Boolean() }),
    async execute(_id, { command }, _signal, _update, ctx) {
      const discovery: { controller: CommandCoordinator | undefined } = { controller: undefined };
      pi.events.emit('pi-agent-suite:background-tasks:rpc:request', discovery);
      if (discovery.controller?.version !== 1) throw new Error('Missing version 1 background coordinator');
      const taskId = `fixture-${++next}`;
      let finished: Promise<void> | undefined;
      const ticket = discovery.controller.attach('command').open(taskId, { runSignal: ctx.signal, cleanup: () => finished });
      if (!ticket) throw new Error('Command not admitted');
      finished = pi.exec('sh', ['-c', command], { cwd: ctx.cwd, signal: ticket.signal }).then(result => {
        if (ticket.signal.aborted) return;
        const summary = (result.stdout + result.stderr).trim() || '(no output)';
        ticket.publish({ type: 'custom_message', customType: 'background-task-result', display: true,
          content: summary,
          details: { taskId, toolName: 'bash', label: command, status: result.code ? 'failed' : 'completed', durationMs: 1,
            ...(result.code ? { error: summary } : { summary }) },
        });
      }).catch(error => { if (!ticket.signal.aborted) ticket.fail(error); });
      return { content: [{ type: 'text', text: 'Fixture launch receipt' }], details: {},
        structuredContent: { backgrounded: true, task_id: taskId } };
    },
  });
}
