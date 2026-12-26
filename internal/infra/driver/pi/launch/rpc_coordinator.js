/*
MIT License

Copyright (c) 2026 Roman Nikulenkov

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.

Source git revision: b8655586e626fdc10c7fa57f26968b38c28473a3
Exports: RPC_BACKGROUND_COORDINATOR_CHANNEL, RPC_BACKGROUND_COORDINATOR_VERSION, getOrCreateRpcBackgroundCoordinator
*/
// pi-package/shared/agent-end-state.ts
function findLastAssistantMessage(event) {
  for (let index = event.messages.length - 1;index >= 0; index--) {
    const message = event.messages[index];
    if (message?.role === "assistant") {
      return message;
    }
  }
  return;
}

// pi-package/shared/background-tasks/rpc-request.ts
class RpcBackgroundRequest {
  notify;
  outcome;
  failure;
  cancellation = new AbortController;
  pending = {
    command: new Map,
    subagent: new Map
  };
  ready = [];
  cleanups = new Set;
  wake;
  runSignal;
  abortNative;
  unbind;
  accepting = false;
  waiting = false;
  constructor(notify) {
    this.notify = notify;
  }
  snapshot() {
    return {
      waiting: this.waiting,
      commands: this.pending.command.size,
      subagents: this.pending.subagent.size
    };
  }
  get cancelled() {
    return this.cancellation.signal.aborted;
  }
  get hasReady() {
    return this.ready.length > 0;
  }
  get hasPending() {
    return this.pending.command.size + this.pending.subagent.size > 0;
  }
  startRun(signal, abortNative) {
    this.unbind?.();
    this.runSignal = signal;
    this.abortNative = abortNative;
    this.outcome = undefined;
    this.accepting = true;
    if (signal) {
      const abort = () => this.cancel();
      signal.addEventListener("abort", abort, { once: true });
      this.unbind = () => signal.removeEventListener("abort", abort);
      if (signal.aborted) {
        abort();
      }
    } else {
      this.unbind = undefined;
    }
  }
  endRun(outcome) {
    this.accepting = false;
    this.outcome = outcome;
  }
  open(category, key, hooks) {
    const pool = this.pending[category];
    if (this.cancelled || this.failure || pool.has(key) || hooks.runSignal !== undefined && (!this.accepting || hooks.runSignal !== this.runSignal)) {
      return;
    }
    const record = { hooks };
    const take = () => !this.cancelled && !this.failure && pool.get(key) === record && pool.delete(key);
    const finish = (draft) => {
      if (!take()) {
        return;
      }
      if (draft) {
        this.ready.push(draft);
      }
      this.joinCleanup(record);
      this.wake?.();
      this.notify(this.snapshot());
    };
    pool.set(key, record);
    this.notify(this.snapshot());
    return {
      signal: this.cancellation.signal,
      publish: finish,
      retire: () => finish(),
      fail: (cause) => {
        if (take()) {
          this.fail(cause, record);
        }
      }
    };
  }
  drain(event) {
    if (this.cancelled || this.failure || !this.hasReady) {
      return;
    }
    return {
      entries: [...event.entries, ...this.ready.splice(0)],
      continue: true
    };
  }
  async waitUntil(done, resume, pollMs) {
    if (done()) {
      return resume();
    }
    let timer;
    const { promise, resolve, reject } = Promise.withResolvers();
    const check = () => {
      if (!done()) {
        return;
      }
      queueMicrotask(() => {
        if (this.wake !== check || !done()) {
          return;
        }
        this.wake = undefined;
        clearInterval(timer);
        try {
          resolve(resume());
        } catch (error) {
          reject(error);
        }
      });
    };
    this.wake = check;
    try {
      if (pollMs !== undefined) {
        this.setWaiting(true);
        timer = setInterval(check, pollMs);
      }
      check();
      return await promise;
    } finally {
      clearInterval(timer);
      this.wake = undefined;
      this.setWaiting(false);
    }
  }
  cancel() {
    if (this.cancelled) {
      return;
    }
    this.unbind?.();
    this.cancellation.abort();
    this.ready.length = 0;
    this.wake?.();
    const tickets = [
      ...this.pending.command.values(),
      ...this.pending.subagent.values()
    ];
    this.pending.command.clear();
    this.pending.subagent.clear();
    for (const ticket of tickets) {
      try {
        ticket.hooks.onCancel?.();
      } catch (cause) {
        this.fail(cause);
      }
      this.joinCleanup(ticket);
    }
    this.waiting = false;
    this.notify(this.snapshot());
  }
  async join() {
    await Promise.all(this.cleanups);
  }
  reportFailure() {
    const failure = this.failure;
    if (failure && !failure.reported) {
      failure.reported = true;
      throw failure.cause;
    }
  }
  fail(cause, ticket) {
    if (this.failure) {
      return;
    }
    this.failure = { cause, reported: false };
    const abortNative = this.cancelled ? undefined : this.abortNative;
    if (ticket) {
      this.joinCleanup(ticket);
    }
    try {
      this.cancel();
    } finally {
      abortNative?.();
    }
  }
  joinCleanup({ hooks }) {
    try {
      const result = hooks.cleanup?.();
      if (result) {
        const joined = result.then(undefined, (cause) => this.fail(cause));
        this.cleanups.add(joined);
        joined.then(() => this.cleanups.delete(joined));
      }
    } catch (cause) {
      this.fail(cause);
    }
  }
  setWaiting(waiting) {
    if (this.waiting !== waiting) {
      this.waiting = waiting;
      this.notify(this.snapshot());
    }
  }
}

// pi-package/shared/background-tasks/rpc-coordinator.ts
var RPC_BACKGROUND_COORDINATOR_CHANNEL = "pi-agent-suite:background-tasks:rpc:request";
var RPC_BACKGROUND_COORDINATOR_VERSION = 1;
var PENDING_INPUT_POLL_MS = 50;
var EMPTY_SNAPSHOT = {
  waiting: false,
  commands: 0,
  subagents: 0
};
function isCompatible(controller) {
  return typeof controller === "object" && controller !== null && controller.version === RPC_BACKGROUND_COORDINATOR_VERSION && "attach" in controller && typeof controller.attach === "function" && "selectManagedPolicy" in controller && typeof controller.selectManagedPolicy === "function" && "subscribe" in controller && typeof controller.subscribe === "function" && "cancel" in controller && typeof controller.cancel === "function";
}
function getOrCreateRpcBackgroundCoordinator(pi) {
  const slot = { controller: undefined };
  pi.events.emit(RPC_BACKGROUND_COORDINATOR_CHANNEL, slot);
  if (slot.controller !== undefined) {
    if (!isCompatible(slot.controller)) {
      throw new Error("Incompatible RPC background coordinator");
    }
    return slot.controller;
  }
  const owner = new SessionCoordinator;
  owner.bind(pi);
  return owner;
}

class SessionCoordinator {
  version = RPC_BACKGROUND_COORDINATOR_VERSION;
  request;
  managed = false;
  started = false;
  disposed = false;
  unsubscribe = [];
  listeners = new Set;
  snapshot = EMPTY_SNAPSHOT;
  bind(pi) {
    this.unsubscribe.push(pi.events.on(RPC_BACKGROUND_COORDINATOR_CHANNEL, (slot) => {
      if (!this.disposed && typeof slot === "object" && slot !== null && "controller" in slot && slot.controller === undefined) {
        slot.controller = this;
      }
    }), pi.on("agent_start", (_event, ctx) => {
      if (ctx.mode !== "rpc" || this.disposed) {
        return;
      }
      this.started = true;
      this.request ??= new RpcBackgroundRequest((snapshot) => this.publish(snapshot));
      this.request.startRun(ctx.signal, () => ctx.abort());
    }), pi.on("turn_end", (event, ctx) => this.onTurnEnd(event, ctx)), pi.on("agent_end", (event) => this.onRunEnd(event)), pi.on("agent_before_settle", (event, ctx) => this.beforeSettle(event, ctx)), pi.on("agent_settled", () => this.closeRequest()), pi.on("session_shutdown", () => this.dispose()));
  }
  selectManagedPolicy() {
    if (this.disposed || this.started && !this.managed) {
      throw new Error("Select managed RPC scheduling before requests start");
    }
    this.managed = true;
  }
  attach(category) {
    return { open: (key, hooks) => this.request?.open(category, key, hooks) };
  }
  subscribe(listener) {
    if (!this.disposed) {
      this.listeners.add(listener);
    }
    listener(this.snapshot);
    return () => this.listeners.delete(listener);
  }
  cancel() {
    this.request?.cancel();
  }
  onTurnEnd(event, ctx) {
    if (event.outcome !== "completed") {
      return;
    }
    if (this.managed && event.message.role === "assistant" && event.message.stopReason === "length") {
      return;
    }
    if (event.toolResults.length || this.managed && (event.continue || ctx.hasPendingMessages())) {
      return this.request?.drain(event);
    }
    return;
  }
  async onRunEnd(event) {
    const request = this.request;
    if (!request) {
      return;
    }
    const reason = findLastAssistantMessage(event)?.stopReason;
    const failed = reason === "aborted" || reason === "error";
    request.endRun(failed ? reason : "completed");
    if (this.managed) {
      return;
    }
    if (reason === "aborted") {
      request.cancel();
    }
    await request.waitUntil(() => !request.hasPending || request.cancelled, () => request.join());
  }
  async beforeSettle(event, ctx) {
    const request = this.request;
    if (!request) {
      return;
    }
    const canDeliver = event.outcome === "completed" && (!this.managed || request.outcome !== "error" && request.outcome !== "aborted");
    const resume = () => this.finishBoundary(request, event, canDeliver);
    if (this.managed && canDeliver && !event.continue) {
      return request.waitUntil(() => request.cancelled || request.hasReady || !request.hasPending || ctx.hasPendingMessages(), resume, PENDING_INPUT_POLL_MS);
    }
    return resume();
  }
  async finishBoundary(request, event, canDeliver) {
    if (request.cancelled) {
      await request.join();
      request.reportFailure();
      return;
    }
    return canDeliver ? request.drain(event) : undefined;
  }
  async closeRequest() {
    const request = this.request;
    if (!request) {
      return;
    }
    this.request = undefined;
    request.cancel();
    await request.join();
    request.reportFailure();
  }
  async dispose() {
    if (this.disposed) {
      return;
    }
    this.disposed = true;
    for (const unsubscribe of this.unsubscribe.splice(0)) {
      unsubscribe();
    }
    try {
      await this.closeRequest();
    } finally {
      this.listeners.clear();
    }
  }
  publish(next) {
    const last = this.snapshot;
    if (next.waiting === last.waiting && next.commands === last.commands && next.subagents === last.subagents) {
      return;
    }
    this.snapshot = next;
    for (const listener of this.listeners) {
      listener(next);
    }
  }
}
export {
  RPC_BACKGROUND_COORDINATOR_CHANNEL,
  RPC_BACKGROUND_COORDINATOR_VERSION,
  getOrCreateRpcBackgroundCoordinator
};
