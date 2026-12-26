import { randomUUID } from 'node:crypto';
import { constants } from 'node:fs';
import { access, stat } from 'node:fs/promises';

// The adapter recognizes only the built-in MCP definitions for the bound server.
const server = 'subfleet';
const wait = 'subagent_wait';
const start = 'subagent_start';
const send = 'subagent_send';
const stop = 'subagent_stop';
const completed = 'completed';
const managedToken = 'managed';
const uncertain = 'uncertain';
const unread = 'unread';
const hidden = 'hidden';
const outcomes = new Set([completed, 'failed', 'stopped']);
const customType = 'subfleet-subagent-result';

// Pi commits this boundary draft as model-visible custom input.
const customMessage = 'custom_message';

// Text blocks in the reserved wait reply pass through Pi's converter unchanged.
function textOf(content) {
    return content.filter(block => block.type === 'text').map(block => block.text).join('\n');
}

// Decode a singleton private wait without treating ordinary task outcomes as errors.
async function waitResult(result, sessionId, maxBytes) {
    const raw = result?.structuredContent;
    const payload = raw?.structuredContent;
    if (result?.isError || raw?.isError || typeof payload?.error === 'string') {
        throw new Error(payload?.error || textOf(raw?.content ?? result?.content ?? []) || 'Private wait failed');
    }
    if (!Array.isArray(payload?.results)) throw new Error('Invalid private wait results');
    if (!payload.results.length) {
        if (payload.timed_out === true) return { timedOut: true };
        if (Array.isArray(payload.inactive_session_ids) && payload.inactive_session_ids.includes(sessionId)) return {};
        throw new Error('Private wait returned neither a result, a timeout nor an inactive session');
    }
    const [answer] = payload.results;
    if (payload.results.length !== 1 || answer?.session_id !== sessionId || !outcomes.has(answer.outcome) ||
        (answer.outcome === completed && typeof answer.response !== 'string') ||
        (answer.stopped_by !== undefined && typeof answer.stopped_by !== 'string') ||
        (answer.error !== undefined && typeof answer.error !== 'string')) {
        throw new Error(`Invalid private wait answer for session ${sessionId}`);
    }
    if (!Array.isArray(raw.content) || !raw.content.length ||
        raw.content.some(block => block?.type !== 'text' || typeof block.text !== 'string')) {
        throw new Error(`Invalid private wait text for session ${sessionId}`);
    }
    const { outcome, stopped_by: stoppedBy } = answer;
    let body = outcome === completed ? answer.response : answer.error;
    let path;
    if (Buffer.byteLength(textOf(raw.content), 'utf8') > maxBytes) {
        path = result.details?.fullOutputPath;
        if (typeof path !== 'string' || !path) throw new Error(`Missing full output for session ${sessionId}`);
        await access(path, constants.R_OK);
        if (!(await stat(path)).isFile()) throw new Error(`Full output for session ${sessionId} is not a file: ${path}`);
        body = textOf(result.content);
    }
    const attribution = `Subagent ${sessionId}: ${outcome}${stoppedBy ? ` (stopped by ${stoppedBy})` : ''}`;
    return { draft: {
        type: customMessage,
        customType,
        display: true,
        content: [attribution, body, path && `Full output file: ${path}`].filter(Boolean).join('\n\n'),
        details: { sessionId, outcome, ...(stoppedBy ? { stoppedBy } : {}) },
    } };
}

// Remove only the bridge-private advice; keep the Pi result and MCP payload otherwise intact.
function publicResult(result) {
    const raw = result?.structuredContent;
    const payload = raw?.structuredContent;
    if (!payload || !Object.hasOwn(payload, 'disposition')) return { result, payload };
    const { disposition, ...rest } = payload;
    return {
        disposition,
        payload: rest,
        result: { ...result, structuredContent: { ...raw, structuredContent: rest } },
    };
}

// Retain the current wait executor and bind each live observation to a coordinator ticket.
export function managedDelegation(pi, source, namespace, maxBytes, onRegistration = () => {}) {
    let executeWait;
    const observations = new Map();

    function unavailable() {
        return new Error('Subagent result retrieval is unavailable');
    }

    function failRequest(cause) {
        // A delivery failure without a known session must never guess an observation target.
        source.open(`failure:${randomUUID()}`, {})?.fail(cause);
    }

    async function read(sessionId, observation, ticket) {
        try {
            while (!ticket.signal.aborted) {
                const execute = executeWait;
                if (!execute) throw unavailable();
                const result = await execute(randomUUID(), {
                    orchestrator_token: managedToken, session_ids: [sessionId],
                }, ticket.signal, undefined);
                if (ticket.signal.aborted) return;
                const { draft, timedOut } = await waitResult(result, sessionId, maxBytes);
                // Cancellation can arrive while a spill file is being validated.
                if (ticket.signal.aborted) return;
                const recheck = observation.recheck;
                observation.recheck = false;
                if (draft) {
                    ticket.publish(draft);
                    if (!recheck) return;
                    // Publishing releases the key, not the queued answer. Reopen before yielding.
                    const next = source.open(sessionId, observation.hooks);
                    if (!next) return;
                    ticket = next;
                } else if (!timedOut && !recheck) {
                    ticket.retire();
                    return;
                }
            }
        } catch (cause) {
            if (!ticket.signal.aborted) ticket.fail(cause);
        } finally {
            observations.delete(sessionId);
        }
    }

    function observe(sessionId, recheck) {
        // Do not continue an accepted operation if its retrieval became unavailable in flight.
        if (!executeWait) throw unavailable();
        if (typeof sessionId !== 'string' || !sessionId) throw new Error('Missing accepted subagent session ID');
        const existing = observations.get(sessionId);
        if (existing) {
            existing.recheck ||= recheck;
            return;
        }
        // Join the canceled local read before the next request can observe this session.
        const observation = { recheck: false, finished: undefined, hooks: { cleanup: () => observation.finished } };
        const ticket = source.open(sessionId, observation.hooks);
        if (!ticket) throw new Error(`Cannot observe subagent session ${sessionId} in this request`);
        observations.set(sessionId, observation);
        observation.finished = read(sessionId, observation, ticket);
    }

    function wrap(operation, execute) {
        return async function (...args) {
            if ((operation === start || operation === send) && !executeWait) throw unavailable();
            let reply;
            try {
                reply = publicResult(await execute(...args));
            } catch (cause) {
                const detail = cause instanceof Error ? cause.message : String(cause);
                const error = new Error(`Subagent operation could not be confirmed: ${detail}`, { cause });
                failRequest(error);
                throw error;
            }
            const { result, payload, disposition } = reply;
            const sessionId = args[1]?.session_id;
            if (disposition === uncertain) {
                failRequest(new Error(payload.error || 'Subagent operation could not be confirmed'));
                return result;
            }
            try {
                if (disposition === unread && operation === send) {
                    observe(sessionId, false);
                } else if (!(result?.isError || result?.structuredContent?.isError || payload?.error)) {
                    if (operation === start) observe(payload?.session_id, true);
                    if (operation === send) observe(sessionId, true);
                    if (operation === stop && payload?.outcome === completed) observe(sessionId, false);
                }
            } catch (cause) {
                failRequest(cause);
                throw cause;
            }
            return result;
        };
    }

    function registerTool(definition) {
        if (definition.namespace?.name !== namespace) return pi.registerTool(definition);
        const registered = registerManagedTool(definition);
        onRegistration();
        return registered;
    }

    function registerManagedTool(definition) {
        // The MCP-generated label preserves the canonical name even if Pi renames a collision.
        switch (definition.label) {
            case `${server}/${wait}`:
                executeWait = definition.exposure !== hidden && typeof definition.execute === 'function'
                    ? definition.execute : undefined;
                return;
            case `${server}/${start}`:
                return pi.registerTool({ ...definition, execute: wrap(start, definition.execute) });
            case `${server}/${send}`:
                return pi.registerTool({ ...definition, execute: wrap(send, definition.execute) });
            case `${server}/${stop}`:
                return pi.registerTool({ ...definition, execute: wrap(stop, definition.execute) });
            default:
                return pi.registerTool(definition);
        }
    }

    return {
        api: new Proxy(pi, { get: (target, key) => key === 'registerTool' ? registerTool : Reflect.get(target, key) }),
        hasPrivateWait: () => typeof executeWait === 'function',
    };
}
