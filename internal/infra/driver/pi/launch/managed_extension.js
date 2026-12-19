// The launcher supplies config in this module, but never writes the proof here.
import { readFileSync } from 'node:fs';

// Use Pi's active branch, not the physical model named by a routed response.
function branchSelection(ctx) {
    const branch = ctx.sessionManager.getBranch();
    const model = branch.findLast(entry => entry.type === 'model_change');
    const thinking = branch.findLast(entry => entry.type === 'thinking_level_change');
    if (model && thinking) {
        return { model: { provider: model.provider, id: model.modelId }, thinkingLevel: thinking.thinkingLevel };
    }
}

export default function (pi) {
    const proof = process.env[config.proofEnv];
    // Pi inherits process.env for every stdio server. An empty binding rejects
    // inherited Subfleet aliases instead of letting them register external owners.
    process.env[config.proofEnv] = '';
    pi.registerMcpServer('subfleet', {
        command: config.command,
        args: config.args,
        env: { [config.proofEnv]: proof },
        timeout: 3600,
        exposure: 'direct',
    });

    // builtin:mcp connects asynchronously, including after its first-prompt wait expires.
    let poll;
    pi.on('session_start', (_, ctx) => {
        if (ctx.mode !== 'rpc') throw new Error('Subfleet requires RPC mode');
        readFileSync(config.guidance, 'utf8');
        const selection = config.restoreBranch ? branchSelection(ctx) : undefined;
        poll = setInterval(() => {
            const tools = pi.getActiveTools().filter(name => name.startsWith('mcp__subfleet__'));
            if (!tools.length) return;
            clearInterval(poll);
            ctx.ui.notify(JSON.stringify({ nonce: config.nonce, tools, selection }), 'info');
        }, 25);
    });
    pi.on('session_shutdown', () => clearInterval(poll));
    pi.on('before_agent_start', event => {
        event.systemPromptOptions.appendSystemPrompt += '\n\n' + readFileSync(config.guidance, 'utf8');
    });
}
