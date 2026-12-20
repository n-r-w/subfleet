// The launcher supplies config in this module, but never writes the proof here.
import { existsSync, readFileSync } from 'node:fs';
import { findPackageJSON } from 'node:module';
import { join } from 'node:path';
import { pathToFileURL } from 'node:url';
import { createMcpExtension, getAgentDir, CONFIG_DIR_NAME, getPackageDir } from '@earendil-works/pi-coding-agent';

// Pi aliases its SDK for temporary extensions, but not pi-mcp. Resolve the public
// ESM entry from Pi's installation, never a package in the user's project.
async function mcpConfigLoader() {
    const manifest = findPackageJSON('@earendil-works/pi-mcp', join(getPackageDir(), 'package.json'));
    const entry = JSON.parse(readFileSync(manifest, 'utf8')).exports['.'].import;
    const sdk = await import(new URL(entry, pathToFileURL(manifest)).href);
    const { mcpNamespace, isMcpServerOverride, validateMcpServerConfig } = sdk;
    const reserved = mcpNamespace('subfleet');
    const overrideKeys = ['enabled', 'exposure', 'toolExposure'];

    function readConfig(path, scope, state) {
        if (!existsSync(path)) return;
        const { servers, errors } = state;
        let file;
        try {
            file = JSON.parse(readFileSync(path, 'utf8').replace(/^\uFEFF/, ''));
        } catch (error) {
            errors.push(`${path}: ${error instanceof SyntaxError ? 'invalid JSON' : error.message}`);
            return;
        }
        if (!isRecord(file) || (file.mcpServers !== undefined && !isRecord(file.mcpServers))) {
            errors.push(`${path}: expected an object with an "mcpServers" object`);
            return;
        }
        if (typeof file.autoEnableCodemode === 'boolean') state.autoEnableCodemode = file.autoEnableCodemode;
        else if (file.autoEnableCodemode !== undefined) errors.push(`${path}: autoEnableCodemode must be a boolean`);

        for (const [name, raw] of Object.entries(file.mcpServers ?? {})) {
            const namespace = mcpNamespace(name);
            if (namespace === reserved) continue;
            const project = scope === 'project';
            const override = project && isRecord(raw) && isMcpServerOverride(raw);
            const base = servers.get(name);
            if (override && !base) {
                errors.push(`${path}: server "${name}" needs "command" or "url", or a global server to override`);
                continue;
            }
            if (override && Object.keys(raw).some(key => !overrideKeys.includes(key))) {
                errors.push(`${path}: server "${name}": an override can only set ${overrideKeys.join(', ')}`);
                continue;
            }
            const config = validateServer(validateMcpServerConfig, name, override ? {...base.config, ...raw} : raw);
            if (typeof config === 'string') {
                errors.push(`${path}: ${config}`);
                continue;
            }
            if (override) {
                servers.set(name, {...base, config, override: path});
                continue;
            }
            const clash = [...servers.keys()].find(other => other !== name && mcpNamespace(other) === namespace);
            if (clash) errors.push(`${path}: server "${name}" conflicts with "${clash}"`);
            else if (project && 'url' in config && config.auth) {
                errors.push(`${path}: server "${name}": auth is only allowed in the global mcp.json`);
            } else servers.set(name, {name, config, source: path, scope});
        }
    }

    let otherPrefixes = [];
    function loadConfig(ctx) {
        const state = {servers: new Map(), errors: []};
        readConfig(join(getAgentDir(), 'mcp.json'), 'global', state);
        if (ctx.isProjectTrusted()) {
            state.projectConfig = join(ctx.cwd, CONFIG_DIR_NAME, 'mcp.json');
            readConfig(state.projectConfig, 'project', state);
        }
        const servers = [...state.servers.values()];
        // A server like subfleet--other normalizes to a name containing the tool delimiter.
        otherPrefixes = servers.map(({name}) => mcpNamespace(name) + '__');
        return {...state, servers};
    }

    function activeManagedTools(pi) {
        const active = pi.getActiveTools();
        if (!pi.getAllTools) {
            return active.filter(name => name.startsWith(reserved + '__') &&
                !otherPrefixes.some(prefix => name.startsWith(prefix)));
        }
        // Pi shortens long tool names, but retains the full namespace in metadata.
        const managed = new Set(pi.getAllTools().filter(tool => tool.namespace?.name === reserved).map(tool => tool.name));
        return active.filter(name => managed.has(name));
    }
    return {loadConfig, activeManagedTools};
}

function isRecord(value) {
    return value !== null && typeof value === 'object' && !Array.isArray(value);
}

// Pi adds exposure, provider auth and its supported OAuth callbacks to pi-mcp's transport validation.
function validateServer(validate, name, raw) {
    const result = validate(name, raw, {
        checkMetadataDocumentCallback(callback) {
            if (!callback) return;
            const url = new URL(callback);
            if (url.hostname === '[::1]' || url.pathname !== '/callback') {
                return 'oauth.clientRegistration "cimd" requires oauth.callbackUrl on localhost or 127.0.0.1 with path /callback';
            }
        },
    });
    if (result.kind === 'invalid') return result.error;
    const config = result.config;
    const prefix = `server "${name}": `;
    const exposures = ['codemode', 'deferred', 'direct', 'hidden'];
    const expected = 'must be one of ' + exposures.map(value => `"${value}"`).join(', ');
    if (config.exposure === 'codemode-deferred') config.exposure = 'codemode';
    if (config.exposure !== undefined && !exposures.includes(config.exposure)) {
        return prefix + `exposure ${expected}`;
    }
    if (config.toolExposure !== undefined) {
        if (!isRecord(config.toolExposure)) return prefix + 'toolExposure must map tool names to exposures';
        for (const [tool, value] of Object.entries(config.toolExposure)) {
            if (value === 'codemode-deferred') config.toolExposure[tool] = 'codemode';
            else if (!exposures.includes(value)) return prefix + `toolExposure "${tool}" ${expected}`;
        }
    }
    if (result.kind === 'http' && config.auth !== undefined) {
        if (typeof config.auth?.provider !== 'string' || !config.auth.provider) return prefix + 'auth.provider must be a provider name';
        const url = new URL(config.url);
        if (url.protocol !== 'https:' && !['localhost', '127.0.0.1', '[::1]'].includes(url.hostname)) {
            return prefix + 'auth requires an https URL, or http on localhost, 127.0.0.1, or [::1]';
        }
    }
    return config;
}

// Use Pi's active branch, not the physical model named by a routed response.
function branchSelection(ctx) {
    const branch = ctx.sessionManager.getBranch();
    const model = branch.findLast(entry => entry.type === 'model_change');
    const thinking = branch.findLast(entry => entry.type === 'thinking_level_change');
    if (model && thinking) {
        return { model: { provider: model.provider, id: model.modelId }, thinkingLevel: thinking.thinkingLevel };
    }
}

export default async function (pi) {
    const proof = process.env[config.proofEnv];
    // Pi inherits process.env for every stdio server. An empty binding rejects
    // inherited Subfleet aliases instead of letting them register external owners.
    process.env[config.proofEnv] = '';
    pi.registerMcpServer('subfleet', {
        command: config.command,
        args: config.args,
        env: { [config.proofEnv]: proof },
        timeout: config.timeout,
        exposure: 'direct',
    });

    const {loadConfig, activeManagedTools} = await mcpConfigLoader();
    await createMcpExtension({ loadConfig })(pi);

    // MCP connects asynchronously, including after its first-prompt wait expires.
    let poll;
    pi.on('session_start', (_, ctx) => {
        if (ctx.mode !== 'rpc') throw new Error('Subfleet requires RPC mode');
        readFileSync(config.guidance, 'utf8');
        const selection = config.restoreBranch ? branchSelection(ctx) : undefined;
        poll = setInterval(() => {
            const tools = activeManagedTools(pi);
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
