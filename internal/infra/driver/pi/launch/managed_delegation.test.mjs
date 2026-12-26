import assert from 'node:assert/strict';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import fs from 'node:fs/promises';
import { syncBuiltinESMExports } from 'node:module';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { managedDelegation } from './managed_delegation.js';
import { getOrCreateRpcBackgroundCoordinator } from './rpc_coordinator.js';

// Stand in for Pi's registration and lifecycle surfaces while running the pinned coordinator.
function peer(maxBytes = 20480) {
    const hooks = new Map();
    const tools = new Map();
    const signal = new AbortController();
    const on = (kind, fn) => {
        const callbacks = hooks.get(kind) ?? new Set();
        hooks.set(kind, callbacks);
        callbacks.add(fn);
        return () => callbacks.delete(fn);
    };
    const emit = (kind, ...args) => [...(hooks.get(kind) ?? [])].map(fn => fn(...args)).at(-1);
    const pi = { on, events: { on, emit }, registerTool: definition => tools.set(definition.label, definition) };
    const coordinator = getOrCreateRpcBackgroundCoordinator(pi);
    coordinator.selectManagedPolicy();
    const namespace = 'mcp__subfleet';
    const adapter = managedDelegation(pi, coordinator.attach('subagent'), namespace, maxBytes);
    const register = (name, execute, overrides = {}) => adapter.api.registerTool({
        namespace: { name: namespace }, label: `subfleet/${name}`, exposure: 'direct', execute, ...overrides,
    });
    const ctx = { mode: 'rpc', signal: signal.signal, abort: () => signal.abort(), hasPendingMessages: () => false };
    emit('agent_start', {}, ctx);
    const drain = () => emit('turn_end', { outcome: 'completed', message: { role: 'assistant' }, toolResults: [{}], entries: [] }, ctx);
    return { coordinator, register, tools, drain, adapter, signal, settle: () => emit('agent_settled') };
}

// Render the SDK's nested envelope and independent model preview.
function reply(payload, { error = false, details, preview = JSON.stringify(payload) } = {}) {
    const content = [{ type: 'text', text: JSON.stringify(payload) }];
    return { isError: error, details, content: [{ type: 'text', text: preview }],
        structuredContent: { structuredContent: payload, content, isError: error } };
}

// A controlled wait consumes one test-provided reply per observation.
function waitPeer() {
    const waits = [];
    return { waits, execute: (...args) => {
        const { promise, resolve } = Promise.withResolvers();
        waits.push({ args, resolve });
        return promise;
    } };
}

// Flush immediate promise handlers without sleeping or depending on I/O timing.
const flush = () => new Promise(resolve => setImmediate(resolve));
const target = { session_id: 'sf-1' };
const accepted = reply({ session_id: 'sf-1' });

// Capture and refresh the bound private wait while passing a foreign wait through unchanged.
test('private registration, hidden withdrawal and structured unread advice', async () => {
    // Arrange direct and unrelated tools, with no private executor initially.
    const { register, adapter, tools } = peer();
    const { waits, execute } = waitPeer();
    let sends = 0;
    const unread = reply({ error: 'Unread answer', disposition: 'unread' }, { error: true, preview: 'Unread answer' });
    register('subagent_send', () => { sends++; return unread; });
    const send = tools.get('subfleet/subagent_send').execute;
    const foreign = { namespace: { name: 'other' }, label: 'other/subagent_wait', execute };
    adapter.api.registerTool(foreign);

    // Act and assert admission, refresh and withdrawal follow the current registered wait.
    assert.equal(tools.get(foreign.label), foreign);
    await assert.rejects(send('send-1', target));
    assert.equal(sends, 0);
    register('subagent_wait', () => assert.fail('superseded wait executed'));
    register('subagent_wait', execute);
    assert.equal(tools.has('subfleet/subagent_wait'), false);
    const visible = await send('send-2', target);
    assert.deepEqual(visible.structuredContent.structuredContent, { error: 'Unread answer' });
    assert.equal(visible.isError, true);
    assert.equal(sends, 1);
    assert.equal(waits.length, 1);
    assert.equal(waits[0].args.length, 4);
    assert.deepEqual(waits[0].args[1], { orchestrator_token: 'managed', session_ids: ['sf-1'] });
    assert.notEqual(waits[0].args[0], 'send-2');
    register('subagent_wait', execute, { exposure: 'hidden' });
    assert.equal(adapter.hasPrivateWait(), false);
    await assert.rejects(send('send-3', target));
    assert.equal(sends, 1);
    waits[0].resolve(reply({ results: [], inactive_session_ids: ['sf-1'] }));
});

// An overlapping acceptance renews even after an inactive observation; timeouts produce no draft.
test('single flight, recheck, timeout, and distinct command and subagent drafts', async () => {
    // Arrange simultaneous delegated and Bash work in one real coordinator.
    const { register, tools, drain, coordinator } = peer();
    const { waits, execute } = waitPeer();
    register('subagent_wait', execute);
    register('subagent_start', () => accepted);
    register('subagent_send', () => reply({}));
    const command = coordinator.attach('command').open('bash-1', {});

    // Act by accepting two operations for the same session and completing the first wait as inactive.
    await tools.get('subfleet/subagent_start').execute('start', {});
    await tools.get('subfleet/subagent_send').execute('send', target);
    assert.equal(waits.length, 1);
    waits[0].resolve(reply({ results: [], inactive_session_ids: ['sf-1'] }));
    await flush();
    assert.equal(waits.length, 2);
    waits[1].resolve(reply({ results: [], timed_out: true }));
    await flush();
    assert.equal(drain(), undefined);
    assert.equal(waits.length, 3);

    // Act and assert a successful answer and Bash output retain their independent attribution.
    command.publish({ customType: 'background-task-result', content: 'done' });
    waits[2].resolve(reply({ results: [{ ...target, outcome: 'completed', response: '' }] }));
    await flush();
    const { entries, continue: continues } = drain();
    assert.equal(continues, true);
    assert.deepEqual(entries.map(entry => entry.customType), ['background-task-result', 'subfleet-subagent-result']);
    assert.equal(entries[1].type, 'custom_message');
    assert.deepEqual(entries[1].details, { sessionId: 'sf-1', outcome: 'completed' });
    assert.equal(waits.length, 3);
});

// Publishing an answer does not discard it when an accepted operation requires another read.
test('recheck after a published result retains both answers and stop attribution', async () => {
    // Arrange an observed session and an accepted overlapping send.
    const { register, tools, drain } = peer();
    const { waits, execute } = waitPeer();
    register('subagent_wait', execute);
    register('subagent_start', () => accepted);
    register('subagent_send', () => reply({}));
    await tools.get('subfleet/subagent_start').execute('start', {});
    await tools.get('subfleet/subagent_send').execute('send', target);

    // Act by delivering the answer followed by a user-stopped result for the new work.
    waits[0].resolve(reply({ results: [{ ...target, outcome: 'completed', response: 'first answer' }] }));
    await flush();
    assert.equal(waits.length, 2);
    waits[1].resolve(reply({ results: [{ ...target, outcome: 'stopped', stopped_by: 'user' }] }));
    await flush();

    // Assert the original answer precedes the attributed stop and neither is a delivery failure.
    const { entries } = drain();
    assert.equal(entries.length, 2);
    assert.ok(entries[0].content.endsWith('first answer'));
    assert.deepEqual(entries[1].details, { sessionId: 'sf-1', outcome: 'stopped', stoppedBy: 'user' });
});

// Losing wait in the admission window fails the accepted request without replaying the operation.
test('accepted operation cannot succeed after private wait withdrawal', async () => {
    // Arrange a wait and a send that withdraws it after the send reaches the server.
    const { register, tools, signal, settle } = peer();
    const { waits, execute } = waitPeer();
    register('subagent_wait', execute);
    let sends = 0;
    register('subagent_send', () => {
        sends++;
        register('subagent_wait', execute, { exposure: 'hidden' });
        return reply({});
    });

    // Act and assert Pi fails delivery locally and never replays or guesses the outcome.
    await assert.rejects(tools.get('subfleet/subagent_send').execute('send', target));
    assert.equal(sends, 1);
    assert.equal(waits.length, 0);
    assert.equal(signal.signal.aborted, true);
    await assert.rejects(settle(), /retrieval is unavailable/);
});

// Stop preserves an unread completed answer, and uncertain operations never start a guessed wait.
test('completed stop observes the session; uncertain start does not guess or retry', async () => {
    // Arrange a wait and a stop response with an already-completed outcome.
    const { register, tools, drain, signal, settle } = peer();
    const { waits, execute } = waitPeer();
    register('subagent_wait', execute);
    register('subagent_stop', () => reply({ outcome: 'completed' }));

    // Act and assert the completed result is retrieved even without prior observation.
    await tools.get('subfleet/subagent_stop').execute('stop', target);
    assert.equal(waits.length, 1);
    waits[0].resolve(reply({ results: [{ ...target, outcome: 'completed', response: 'already finished' }] }));
    await flush();
    assert.equal(drain().entries[0].details.outcome, 'completed');
    assert.equal(signal.signal.aborted, false);

    // Arrange and act on an unconfirmed start with no returned session ID.
    let starts = 0;
    register('subagent_start', () => {
        starts++;
        return reply({ error: 'Unconfirmed start', disposition: 'uncertain' }, { error: true, preview: 'Unconfirmed start' });
    });
    const result = await tools.get('subfleet/subagent_start').execute('start', {});

    // Assert the result keeps its public error, the request fails, and no wait was guessed.
    assert.deepEqual(result.structuredContent.structuredContent, { error: 'Unconfirmed start' });
    assert.equal(waits.length, 1);
    assert.equal(starts, 1);
    assert.equal(signal.signal.aborted, true);
    await assert.rejects(settle(), /Unconfirmed start/);
});

// Cancel aborts the outstanding local wait and does not issue a delegated stop or retry.
test('coordinator cancellation joins the private wait without stopping the child', async () => {
    // Arrange one accepted start and a private wait that rejects on cancellation.
    const { register, tools, coordinator, drain, settle } = peer();
    let calls = 0;
    let waitSignal;
    let stops = 0;
    register('subagent_wait', (_id, _args, signal) => {
        calls++;
        waitSignal = signal;
        return new Promise((_, reject) => {
            signal.addEventListener('abort', () => reject(signal.reason), { once: true });
        });
    });
    register('subagent_stop', () => { stops++; return reply({ outcome: 'stopped' }); });
    register('subagent_start', () => accepted);
    await tools.get('subfleet/subagent_start').execute('start', {});

    // Act by canceling the coordinator and waiting for native settlement.
    coordinator.cancel();
    await settle();

    // Assert the observation alone was canceled and did not publish or fail delivery.
    assert.equal(waitSignal.aborted, true);
    assert.equal(calls, 1);
    assert.equal(stops, 0);
    assert.equal(drain(), undefined);
});

// Canceling while the file is being checked prevents any late publication or recheck.
test('cancellation during spill validation discards the answer', async t => {
    // Arrange a readable spill and a gated asynchronous file-type check.
    const dir = mkdtempSync(join(tmpdir(), 'subfleet-pi-js-'));
    t.after(() => rmSync(dir, { recursive: true, force: true }));
    const path = join(dir, 'answer.txt');
    writeFileSync(path, 'answer');
    const checking = Promise.withResolvers();
    const validation = Promise.withResolvers();
    const stat = t.mock.method(fs, 'stat', file => {
        assert.equal(file, path);
        checking.resolve('validating');
        return validation.promise;
    });
    syncBuiltinESMExports();
    t.after(() => { stat.mock.restore(); syncBuiltinESMExports(); });
    const controller = new AbortController();
    const tools = new Map();
    let cleanup;
    const publish = t.mock.fn(() => checking.resolve('published'));
    const open = t.mock.fn((_id, hooks) => {
        cleanup = hooks.cleanup;
        return { signal: controller.signal, publish, fail: cause => checking.reject(cause) };
    });
    const { api } = managedDelegation({ registerTool: tool => tools.set(tool.label, tool) }, { open }, 'bound', 1);
    const register = (name, execute) => api.registerTool({ namespace: { name: 'bound' }, label: `subfleet/${name}`, execute });
    register('subagent_wait', () => reply({ results: [{ ...target, outcome: 'completed', response: 'answer' }] },
        { details: { fullOutputPath: path }, preview: 'preview' }));
    register('subagent_start', () => accepted);
    register('subagent_send', () => reply({}));

    // Act by canceling an observation with an overlapping send before the file check resolves.
    await tools.get('subfleet/subagent_start').execute('start', {});
    assert.equal(await checking.promise, 'validating');
    await tools.get('subfleet/subagent_send').execute('send', target);
    controller.abort();
    validation.resolve({ isFile: () => true });
    await cleanup();

    // Assert the canceled ticket is neither published nor renewed.
    assert.equal(publish.mock.callCount(), 0);
    assert.equal(open.mock.callCount(), 1);
});

// A truncated UTF-8 reply can only be published with a readable spill path.
test('validated spill or fatal delivery failure without a second claim', async t => {
    const dir = mkdtempSync(join(tmpdir(), 'subfleet-pi-js-'));
    t.after(() => rmSync(dir, { recursive: true, force: true }));
    const path = join(dir, 'answer.txt');
    writeFileSync(path, '完整答案');
    for (const [mode, details] of [
        ['readable', { fullOutputPath: path }],
        ['missing path', {}],
        ['unreadable path', { fullOutputPath: join(dir, 'missing.txt') }],
    ]) {
        // Arrange a reply within the character limit but beyond the byte limit.
        const { register, tools, drain, signal, settle, coordinator } = peer(150);
        const { waits, execute } = waitPeer();
        register('subagent_wait', execute);
        register('subagent_start', () => accepted);
        const response = 'é'.repeat(60);
        const payload = { results: [{ ...target, outcome: 'completed', response }] };
        assert.ok(JSON.stringify(payload).length < 150);
        assert.ok(Buffer.byteLength(JSON.stringify(payload), 'utf8') > 150);

        // Act by issuing one original wait and delivering Pi's bounded preview.
        await tools.get('subfleet/subagent_start').execute('start', {});
        const observation = Promise.withResolvers();
        const unsubscribe = coordinator.subscribe(({ subagents }) => {
            if (subagents === 0) observation.resolve();
        });
        waits[0].resolve(reply(payload, { details, preview: 'bounded preview' }));
        await observation.promise;
        unsubscribe();

        // Assert either the bounded attributed draft or native abort with the original error.
        assert.equal(waits.length, 1);
        if (mode === 'readable') {
            const { content, details: attribution } = drain().entries[0];
            assert.ok(content.includes('bounded preview') && content.includes(path));
            assert.ok(!content.includes(response));
            assert.deepEqual(attribution, { sessionId: 'sf-1', outcome: 'completed' });
            assert.equal(signal.signal.aborted, false);
        } else {
            assert.equal(signal.signal.aborted, true);
            assert.equal(drain(), undefined);
            await assert.rejects(settle(), mode === 'missing path' ? /Missing full output/ : { code: 'ENOENT' });
            await settle();
        }
    }
});
