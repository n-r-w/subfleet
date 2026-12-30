// External Pi RPC peer. Run the actual launch-scoped extension and its registered stdio server.
import assert from 'node:assert/strict';
import { spawn, spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { createInterface } from 'node:readline';

const args = process.argv.slice(2);
const value = key => { assert(args.includes(key)); return args[args.indexOf(key)+1]; };
const scenario = process.env.SCENARIO;
assert.equal(value('--mode'), 'rpc');
// Pi consumes a separate literal even when it looks like another option.
const selectors = {};
for (let i = 0; i < args.length; i++) {
    const flag = args[i];
    if (['--provider', '--model', '--thinking', '--api-key'].includes(flag)) selectors[flag] = args[++i];
    else if (['--append-system-prompt', '-n', '--system-prompt'].includes(flag)) i++;
}
assert(!selectors['--provider'] || selectors['--model'], '--provider requires --model');
assert(!selectors['--api-key'] || selectors['--model'], '--api-key requires a CLI model');
if (scenario === 'resume') {
    assert.equal(value('--append-system-prompt'), '--fork');
    assert.equal(value('-n'), '--');
    assert.equal(value('--system-prompt'), '--provider');
}
assert.equal(value('--session-dir'), process.cwd());
assert(args.includes('--approve') && args.includes('--no-extensions'));
const extensions = args.flatMap((arg, i) => arg === '--extension' ? [args[i+1]] : []);
const extension = extensions.find(path => path.endsWith('/subfleet.js'));
assert(extension);
assert(!extensions.includes('builtin:mcp'));
assert.deepEqual(extensions.sort(), [extension, 'builtin:codemode', 'builtin:tool-search'].sort());
const proof = process.env.SUBFLEET_MANAGED_PROOF;
assert(proof && !process.env.SUBFLEET_SESSION_ID && !args.join(' ').includes(proof));
assert(!readFileSync(extension, 'utf8').includes(proof));
const sessionId = value('--session-id');
const sessionFile = process.cwd()+'/history';
const resume = existsSync(sessionFile);
const saved = resume && JSON.parse(readFileSync(sessionFile, 'utf8'));
if (resume) assert.equal(saved.id, sessionId);
if (scenario === 'inline' || scenario === 'inline-switch') {
    // The inline option must still bind to the original provider, even after switching models.
    const expected = scenario === 'inline'
        ? {'--model':'local/fixture', '--api-key':'dummy'}
        : {'--provider':'local', '--model':'fixture', '--api-key':'dummy'};
    if (!resume) expected['--thinking'] = 'high';
    assert.deepEqual(selectors, expected);
} else if (resume) {
    assert.deepEqual(selectors, {});
} else {
    assert.deepEqual(selectors, scenario === 'alias'
        ? {'--model':'local/fixture', '--thinking':'high'}
        : {'--provider':'local', '--model':'fixture', '--thinking':'high'});
}
const line = obj => console.log(JSON.stringify(obj));
// Model the SDK modules that Pi resolves for a temporary extension.
const root = dirname(extension);
function sdk(name, source) {
    const dir = join(root, 'node_modules', '@earendil-works', name);
    mkdirSync(dir, {recursive:true});
    writeFileSync(join(dir, 'package.json'), JSON.stringify({name:'@earendil-works/'+name, type:'module',
        exports:{'.':{import:'./index.js'}}}));
    writeFileSync(join(dir, 'index.js'), source);
}
sdk('pi-coding-agent', `
    export const CONFIG_DIR_NAME = '.pi';
    export const getAgentDir = () => process.cwd() + '/agent';
    export const getPackageDir = () => import.meta.dirname;
    export const createMcpExtension = ({loadConfig}) => pi => {
        pi.on('session_start', (_, ctx) => pi.connect(loadConfig(ctx), tool => pi.registerTool(tool)));
    };
`);
sdk('pi-mcp', `
    export const MCP_OUTPUT_MAX_BYTES = 20 * 1024;
    export const mcpNamespace = name => 'mcp__' + name.replace(/-/g, '_');
    export const isMcpServerOverride = o => !('command' in o || 'url' in o || 'type' in o);
    export const validateMcpServerConfig = (name, config) => ({kind:config.url ? 'http' : 'stdio', config});
`);
const globalPath = join(process.cwd(), 'agent', 'mcp.json');
const projectPath = join(process.cwd(), '.pi', 'mcp.json');
const canary = {command:'local-canary', args:['serve'], enabled:false};
const override = {enabled:true, exposure:'direct', toolExposure:{reset:'hidden'}};
const overlap = {command:'other', exposure:'direct'};
const trusted = scenario === 'alias';
if (trusted || scenario === 'inventory') {
    mkdirSync(dirname(globalPath), {recursive:true});
    mkdirSync(dirname(projectPath), {recursive:true});
    writeFileSync(globalPath, JSON.stringify({autoEnableCodemode:true, mcpServers:{
        subfleet:{command:'subfleet', args:['mcp','--managed-by-hooks']}, canary,
    }}));
    writeFileSync(projectPath, JSON.stringify({autoEnableCodemode:false, mcpServers:{
        subfleet:resume ? {command:'wrong'} : {enabled:false}, canary:override, 'subfleet--other':overlap,
        local:{url:'https://example.invalid'}, forbidden:{url:'https://example.invalid', auth:{provider:'local'}},
    }}));
}
if (scenario === 'startup-close') {
    mkdirSync(dirname(globalPath), {recursive:true});
    writeFileSync(globalPath, '{"key":CONFIG_CANARY}');
}
const foreign = 'mcp__subfleet__production_observability_platform_us_eas_70f9ac6a';
const firstPoll = Promise.withResolvers();
const hooks = new Map();
const bus = new Map();
const commands = new Map();
function subscribe(listeners, name, fn) {
    const callbacks = listeners.get(name) ?? new Set();
    listeners.set(name, callbacks);
    callbacks.add(fn);
    return () => callbacks.delete(fn);
}
async function emit(name, event, ctx) {
    for (const fn of hooks.get(name) ?? []) await fn(event, ctx);
}
let server;
let registerBoundTool;
const tools = [];
const registeredTools = [];
const context = { mode: 'rpc', cwd: process.cwd(), isProjectTrusted: () => trusted, sessionManager: {
    getBranch: () => [
        {type:'model_change', provider:'local', modelId:'fixture'},
        {type:'thinking_level_change', thinkingLevel:'high'},
        {type:'model_change', provider:saved.provider, modelId:saved.model},
        {type:'thinking_level_change', thinkingLevel:saved.thinkingLevel},
    ],
}, ui: { notify(message, notifyType) {
    if (scenario === 'nonce') message = JSON.stringify({...JSON.parse(message), nonce:'foreign'});
    line({type:'extension_ui_request', method:'notify', id:'ready', message, notifyType});
} } };
await (await import(extension)).default({
    on: (name, fn) => subscribe(hooks, name, fn),
    events: {
        on: (name, fn) => subscribe(bus, name, fn),
        emit(name, payload) { for (const fn of bus.get(name) ?? []) fn(payload); },
    },
    registerCommand(name, command) { commands.set(name, command); },
    registerTool(tool) {
        registeredTools.push(tool);
        if (tool.exposure !== 'deferred') tools.push(tool.name);
    },
    registerMcpServer(name, config) {
        assert.equal(process.env.SUBFLEET_MANAGED_PROOF, '');
        assert.equal(name, 'subfleet');
        server = config;
    },
    connect(loaded, register) {
        registerBoundTool = register;
        assert(server);
        assert(!loaded.servers.some(entry => entry.name === 'subfleet'));
        if (trusted) {
            assert.equal(loaded.projectConfig, projectPath);
            assert.equal(loaded.autoEnableCodemode, false);
            assert.equal(loaded.errors.length, 1);
            assert(loaded.errors[0].includes('forbidden'));
            assert.deepEqual(loaded.servers, [
                {name:'canary', config:{...canary,...override}, scope:'global', source:globalPath, override:projectPath},
                {name:'subfleet--other', config:overlap, scope:'project', source:projectPath},
                {name:'local', config:{url:'https://example.invalid'}, scope:'project', source:projectPath},
            ]);
            context.ui.notify('unrelated server offline', 'warning');
        } else if (scenario === 'inventory') {
            assert.equal(loaded.projectConfig, undefined);
            assert.equal(loaded.autoEnableCodemode, true);
            assert.deepEqual(loaded.errors, []);
            assert.deepEqual(loaded.servers, [{name:'canary', config:canary, scope:'global', source:globalPath}]);
        } else if (scenario === 'startup-close') {
            context.ui.notify(loaded.errors[0], 'warning');
        } else assert.deepEqual(loaded, {servers:[], errors:[]});
        if (['inventory', 'startup-close', 'extension-error'].includes(scenario)) {
            context.ui.notify('fixture connection refused: HTTP 401 Authorization: Bearer test-canary', 'warning');
            context.ui.notify('fixture runtime failed: '+proof, 'error');
        }
    },
    getAllTools() {
        const extra = ['shortened', 'extra-tool'].includes(scenario) ? [
            {name:foreign, namespace:{name:'mcp__subfleet__production_observability_platform_us_east_1_primary'}},
            {name:'mcp__subfleet__inactive', namespace:{name:'mcp__subfleet'}},
        ] : [];
        return [...extra, ...registeredTools];
    },
    getActiveTools() {
        if (scenario === 'shortened') {
            firstPoll.resolve();
            return [foreign, ...tools];
        }
        // The unrelated server is active first and stays active when the bridge connects.
        return trusted ? ['mcp__subfleet__other__init', ...tools] : tools;
    },
});
assert.equal(server.exposure, 'direct');
assert.deepEqual(server.toolExposure, {'memory_*': 'deferred'});
assert.deepEqual(server.args.slice(0, 2), ['mcp', '--url']);
assert.equal(server.env.SUBFLEET_MANAGED_PROOF, proof);
assert(!process.env.SUBFLEET_MANAGED_PROOF);
assert.equal(hooks.get('session_start').size, 2);
await emit('session_start', {}, context);
// Wait for a foreign-only poll before starting the bridge.
if (scenario === 'shortened') await firstPoll.promise;
if (scenario === 'startup-close') {
    await emit('session_shutdown', {}, context);
    // Flush both notices and end the RPC stream before any tool listing.
    await new Promise(resolve => process.stdout.end(resolve));
    process.exit(1);
}
const bridgeArgs = ['-test.run=^TestCLIErrorOutput$', '--', ...server.args];
const initialize = {protocolVersion:'2025-11-25', capabilities:{}, clientInfo:{name:'pi',version:'1.10.0'}};
if (scenario === 'alias' && !resume) {
    // Arrange a configured alias of the same stdio bridge, without the registered server's env.
    const input = JSON.stringify({jsonrpc:'2.0', id:1, method:'initialize', params:initialize}) + '\n';
    // Act with Pi's inherited environment, as for any other configured server.
    const alias = spawnSync(server.command, bridgeArgs, {encoding:'utf8', input, timeout:5000});
    // Assert the alias fails before it can initialize an external caller.
    assert.ifError(alias.error);
    assert.equal(alias.status, 1);
    assert.equal(alias.stdout, '');
}
const bridge = spawn(server.command, bridgeArgs, {
    env: {...process.env, ...server.env}, stdio: ['pipe', 'pipe', 'inherit'],
});
const replies = createInterface({input: bridge.stdout})[Symbol.asyncIterator]();
let id = 0;
async function call(method, params) {
    bridge.stdin.write(JSON.stringify({jsonrpc:'2.0', method, params, id:++id})+'\n');
    for (;;) {
        const reply = JSON.parse((await replies.next()).value);
        if (reply.id !== id) continue;
        assert(!reply.error && !reply.result.isError, JSON.stringify(reply.error ?? reply.result.content));
        return reply.result;
    }
}
await call('initialize', initialize);
bridge.stdin.write('{"jsonrpc":"2.0","method":"notifications/initialized"}\n');
const boundTools = (await call('tools/list', {})).tools;
assert(boundTools.some(tool => tool.name === 'workflow_find'));
// Register in one synchronous batch so the real bootstrap reports the completed partition.
for (const {name} of boundTools) {
    if (scenario === 'inventory' && name === 'workflow_find') continue;
    const exposure = name.startsWith('memory_') ? (server.toolExposure?.['memory_*'] ?? server.exposure) : server.exposure;
    registerBoundTool({name:'mcp__subfleet__'+name, namespace:{name:'mcp__subfleet'},
        label:'subfleet/'+name, exposure, execute:() => assert.fail('unexpected model call')});
}
if (scenario === 'extra-tool') {
    tools.push('mcp__subfleet__extra__init');
    registeredTools.push({name:'mcp__subfleet__extra__init', namespace:{name:'mcp__subfleet'}, exposure:'direct'});
}
if (scenario === 'extension-error') line({type:'extension_error',event:'session_start',error:'bootstrap failed'});
if (scenario === 'question') line({type:'extension_ui_request', method:'confirm', id:'q'});
async function discover() {
    const init = await call('tools/call', {name:'init', arguments:{cwd:process.cwd()}});
    assert.equal(JSON.parse(init.content[0].text).orchestrator_token, 'managed');
    const found = await call('tools/call', {name:'workflow_find', arguments:{orchestrator_token:'managed'}});
    assert.equal(JSON.parse(found.content[0].text).runs.length, 1);
}
if (resume) await discover();
const models = ['fixture', 'next'].map(id => ({provider:'local', id, reasoning:true, input:['text','image']}));
if (scenario === 'interrupt') models[0].inputLimits = {images:{maxPerMessage:1}};
if (scenario === 'steering') models[0].inputLimits = {images:{maxPerMessage:20,maxPerRequest:30}};
if (scenario === 'inline-switch') models[1].provider = 'other';
if (['resume','inline-switch','clamp'].includes(scenario)) models[1].inputLimits = {images:{maxPerMessage:20,maxPerRequest:1}};
// An explicit CLI model wins over Pi's native restoration.
let model = resume && !selectors['--model'] ? models.find(m => m.id === saved.model) : models[0];
let thinkingLevel = resume ? saved.thinkingLevel : 'high', queries = 0, cleared = false;
// Track native queue occupancy independently of the daemon's pending messages.
let active = false, pending = 0, steerIndex = 0;
// Pi's diagnostic when it cannot include an image in a user message.
const omission = '[Image omitted: could not be converted to a supported inline image format.]';
// The PNG block Pi echoes after normalizing a steered image.
const normalized = {type:'image', mimeType:'image/png',
    data:'iVBORw0KGgoAAAANSUhEUgAAAIAAAABIAQAAAAAW/sC/AAAAEklEQVR4nGNgGAWjYBSMgqENAATIAAHrOz7hAAAAAElFTkSuQmCC'};
// Emit the user message with the image blocks Pi actually delivered.
function userEcho(text, images) {
    line({type:'message_start',message:{role:'user',content:[{type:'text',text},...images]}});
}
for await (const input of createInterface({input:process.stdin})) {
    const req = JSON.parse(input);
    const reply = (data, error) => line({type:'response', id:req.id, command:req.type, success:!error, data, error});
    switch (req.type) {
        // Unsupported optional telemetry must not block startup or settings changes.
        case 'get_session_stats': reply(undefined, 'statistics unavailable'); break;
        case 'get_state': reply({model, thinkingLevel, sessionId, sessionFile, isStreaming:active,
            pendingMessageCount:pending, messageCount:resume && scenario !== 'missing' ? 2 : 0});
            if (scenario === 'interrupt') pending = 0;
            break;
        case 'get_available_models':
            if (scenario === 'alias') {
                // A picker entry may omit modalities that get_state reports for the effective model.
                const [current, next] = models;
                reply({models:[{...current,input:undefined},next]});
            } else reply({models:scenario === 'unavailable' ? [] : models});
            // Only the active model readback tightens between launch and dispatch.
            if (scenario === 'image-limit') model = {...model,inputLimits:{images:{maxPerMessage:1}}};
            break;
        case 'get_available_thinking_levels': reply({levels:['low','high']}); break;
        case 'get_commands': reply({commands:[{name:'mcp', source:'extension'},
            {name:'fixture', source:scenario === 'changed-command' && queries++ > 0 ? 'prompt' : 'extension'}, {name:'review',source:'prompt'},
            {name:'skill:review',source:'skill'}, {name:'stop',source:'extension'},
            ...[...commands.keys()].map(name => ({name,source:'extension'}))]}); break;
        case 'set_model':
            assert.equal(req.provider,models[1].provider); assert.equal(req.modelId,'next');
            model = models[1]; thinkingLevel = 'high'; reply(model); break;
        case 'set_thinking_level': assert.equal(req.level,'low'); if (scenario !== 'clamp') thinkingLevel = req.level; reply(); break;
        case 'steer': {
            assert(active);
            if (scenario === 'interrupt') {
                line({type:'queue_update',steering:[req.message],followUp:[]});
                line({type:'queue_update',steering:[],followUp:[]});
                line({type:'message_start',message:{role:'user',content:[{type:'text',text:req.message}]}});
                line({type:'tool_execution_start',toolCallId:'tool',toolName:'read'});
                break;
            }
            const index = steerIndex++;
            assert.equal(req.message, ['refuse','handled','correction','check','convert','inspect','same','same','','late'][index]);
            assert(!req.streamingBehavior);
            const expectedTypes = [[],[],[],['image/png'],['image/svg+xml'],['image/png','image/svg+xml'],
                ['image/png'],['image/png'],['image/png'],[]];
            assert.deepEqual((req.images ?? []).map(image => image.mimeType), expectedTypes[index]);
            if (index === 0) { reply(undefined,'denied'); break; }
            if (index === 1) { reply({disposition:'handled'}); break; }
            // Simulate an input handler finishing only after the target turn settles.
            if (index === 9) {
                active = false;
                line({type:'message_end',message:{role:'assistant',content:[{type:'text',text:'done'}],stopReason:'stop'}});
                line({type:'agent_settled',aborted:false});
            }
            pending = 1;
            line({type:'queue_update',steering:[req.message],followUp:[]});
            if (index !== 8) reply({disposition:'queued'});
            if (!active) break;
            pending = 0;
            line({type:'queue_update',steering:[],followUp:[]});
            let text = req.message, delivered = req.images ?? [];
            if (index === 3) {
                const png = Buffer.from(req.images[0].data, 'base64');
                assert.equal(png.readUInt32BE(16), 2560);
                assert.equal(png.readUInt32BE(20), 1440);
                text += '\n\n[Image: original 2560x1440, displayed at 128x72. Multiply coordinates by 20 to map to original image.]';
                delivered = [normalized];
            } else if (index === 4) {
                text += '\n\n[Image converted from image/svg+xml to image/png.]';
                delivered = [normalized];
            } else if (index === 5) {
                text += '\n\n' + omission;
                delivered = delivered.slice(0, 1);
            } else if (index === 6) {
                assert(!cleared);
                delivered[0].data = 'AA==';
            }
            const message = {role:'user',content:[{type:'text',text},...delivered]};
            line({type:'message_start',message});
            if (index === 8) reply({disposition:'queued'});
            line({type:'message_end',message});
            break;
        }
        case 'clear_queue': pending = 0; cleared = true; reply({steering:[],followUp:[]}); break;
        case 'abort':
            assert(cleared);
            line({type:'message_update',assistantMessageEvent:{type:'text_delta',contentIndex:0,delta:'partial'}});
            line({type:'agent_settled',aborted:true});
            reply();
            break;
        case 'prompt': {
            assert(!req.streamingBehavior);
            const command = req.message.startsWith('/') && commands.get(req.message.slice(1));
            if (command) {
                await command.handler('', context);
                reply({disposition:'handled'});
                break;
            }
            if (resume || scenario === 'steering' && steerIndex) {
                if (resume) assert.equal(req.message, 'next');
                else {
                    assert.equal(steerIndex,10); assert.equal(pending,0);
                    assert.equal(req.message, '/skill:review inspect');
                    assert.deepEqual(req.images.map(image => image.mimeType), ['image/png','image/svg+xml']);
                }
                reply({disposition:'started'});
                if (!resume) userEcho('<skill name="review" location="/fixture/review.md">\nReview.\n</skill>\n\ninspect\n\n' + omission,
                    req.images.slice(0, 1));
                await discover();
                line({type:'message_end',message:{role:'assistant',content:[{type:'text',text:'continued'}],stopReason:'stop'}});
                line({type:'agent_settled',aborted:false});
                break;
            }
            assert(!existsSync(sessionFile));
            if (req.message === '/fixture') { reply({disposition:'handled'}); break; }
            const event = {messageType:'user', prompt:req.message, systemPromptOptions:{appendSystemPrompt:''}};
            await emit('before_agent_start', event, context);
            assert(event.systemPromptOptions.appendSystemPrompt && !event.systemPromptOptions.appendSystemPrompt.includes(proof));
            if (scenario === 'resume' || scenario === 'inline-switch') {
                assert.equal(req.message,'');
                assert.equal(model.id,'next'); assert.equal(thinkingLevel,'low');
                assert.equal(req.images[0].mimeType, 'image/png'); assert.equal(req.images[0].type,'image');
                assert(Buffer.from(req.images[0].data,'base64').subarray(1,4).equals(Buffer.from('PNG')));
            } else assert.equal(req.message,'  hello\n');
            if (scenario === 'refused') { reply(undefined,'denied'); break; }
            if (['queued','handled','unknown'].includes(scenario)) { reply({disposition:scenario}); break; }
            reply({disposition:'started'});
            if (scenario === 'interrupt') { active = true; pending = 1; break; }
            writeFileSync(sessionFile, JSON.stringify({
                type:'session', id:sessionId, provider:model.provider, model:model.id, thinkingLevel, cwd:process.cwd(), timestamp:'2025-01-01T00:00:00Z',
            }));
            await discover();
            line({type:'tool_execution_start', toolCallId:'tool',toolName:'read',args:{path:'one'}});
            if (scenario === 'steering') {
                assert.deepEqual(req.images.map(image => image.mimeType), [...Array(4).fill('image/png'),'image/svg+xml']);
                userEcho(req.message + '\n\n' + omission, req.images.slice(0, 4));
                active = true;
                break;
            }
            line({type:'tool_execution_end',toolCallId:'tool',toolName:'read',result:{content:[{type:'text',text:'result'}]}});
            line({type:'message_update',assistantMessageEvent:{type:'text_delta',contentIndex:0,delta:'part'}});
            const failed = ['failed','aborted'].includes(scenario);
            line({type:'message_end',message:{role:'assistant',content:[{type:'text',text:'complete'}],
                stopReason:failed ? (scenario === 'failed' ? 'error' : 'aborted') : 'stop',errorMessage:failed?'native failure':undefined}});
            line({type:'agent_settled',aborted:scenario==='aborted'});
            break;
        }
        default: assert.fail(req.type);
    }
}
