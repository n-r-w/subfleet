#!/usr/bin/env node
/**
 * Generates clean, reproducible screenshots of the Subfleet Web Workbench UI
 * using the real built SPA bundle (`internal/controller/web/dist`) backed by
 * synthetic Operator API fixtures and headless Chrome/Chromium.
 *
 * Usage:
 *   node scripts/generate-web-screenshot.mjs [--view all|main|board|files|changes|subagent|new-worktree|worktrees|search|find|memory-settings] [--theme dark|light]
 *   node scripts/generate-web-screenshot.mjs [--out-dir docs/assets] [--width 1520] [--height 880] [--scale 1]
 *
 * Environment variables:
 *   CHROME_BIN  Override Chrome/Chromium executable path.
 */

import { execFileSync, spawn } from 'node:child_process';
import fs from 'node:fs';
import http from 'node:http';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const REPO_ROOT = path.resolve(__dirname, '..');
const DIST_DIR = path.join(REPO_ROOT, 'internal', 'controller', 'web', 'dist');

const MIME_TYPES = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'application/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.ico': 'image/x-icon',
  '.json': 'application/json; charset=utf-8',
  '.woff2': 'font/woff2',
  '.woff': 'font/woff',
};

const VALID_VIEWS = new Set([
  'all',
  'main',
  'board',
  'files',
  'files-panel',
  'changes',
  'changes-panel',
  'subagent',
  'new-worktree',
  'worktrees',
  'search',
  'find',
  'memory-settings',
]);

function parseArgs(argv) {
  const opts = {
    view: 'all',
    outDir: path.join(REPO_ROOT, 'docs', 'assets'),
    theme: 'dark',
    width: 1520,
    height: 880,
    scale: 1,
  };
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    if (arg === '--view' && argv[i + 1]) {
      opts.view = argv[++i];
    } else if (arg === '--out-dir' && argv[i + 1]) {
      opts.outDir = path.resolve(argv[++i]);
    } else if (arg === '--theme' && argv[i + 1]) {
      opts.theme = argv[++i];
    } else if (arg === '--width' && argv[i + 1]) {
      opts.width = Number(argv[++i]);
    } else if (arg === '--height' && argv[i + 1]) {
      opts.height = Number(argv[++i]);
    } else if (arg === '--scale' && argv[i + 1]) {
      opts.scale = Number(argv[++i]);
    }
  }
  if (!VALID_VIEWS.has(opts.view)) {
    throw new Error(
      `Invalid --view "${opts.view}". Expected one of: ${[...VALID_VIEWS].join(', ')}.`,
    );
  }
  return opts;
}

function findChromeBinary() {
  if (process.env.CHROME_BIN) {
    return process.env.CHROME_BIN;
  }
  const candidates = [
    'google-chrome',
    'google-chrome-stable',
    'chromium',
    'chromium-browser',
    '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
  ];
  for (const bin of candidates) {
    try {
      const resolved = bin.startsWith('/')
        ? fs.existsSync(bin)
          ? bin
          : ''
        : execFileSync('which', [bin], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] }).trim();
      if (resolved) {
        return resolved;
      }
    } catch {
      // Try next candidate.
    }
  }
  throw new Error('Chrome/Chromium binary not found. Set CHROME_BIN or install google-chrome / chromium.');
}

function secondsAgoIso(secondsAgo) {
  return new Date(Date.now() - secondsAgo * 1000).toISOString();
}

function buildFixtures() {
  const homePath = '/home/dev';
  const hostUser = 'dev';
  const checkoutRoot = '/home/dev/workspace/checkout-service';
  const webhookWorktreeRoot = '/home/dev/workspace/wt/webhook-retries';
  const gatewayRoot = '/home/dev/workspace/edge-gateway';
  const docsRoot = '/home/dev/workspace/docs-portal';
  const paymentsRoot = '/home/dev/workspace/payments-api';

  const projectCheckout = {
    key: 'git:/home/dev/workspace/checkout-service',
    name: 'checkout-service',
    path: checkoutRoot,
    is_git: true,
    memory_excluded: false,
  };
  const projectGateway = {
    key: 'git:/home/dev/workspace/edge-gateway',
    name: 'edge-gateway',
    path: gatewayRoot,
    is_git: true,
    memory_excluded: false,
  };
  const projectDocs = {
    key: 'git:/home/dev/workspace/docs-portal',
    name: 'docs-portal',
    path: docsRoot,
    is_git: true,
    memory_excluded: false,
  };
  const projectPayments = {
    key: 'git:/home/dev/workspace/payments-api',
    name: 'payments-api',
    path: paymentsRoot,
    is_git: true,
    memory_excluded: true,
  };

  const workStages = [
    {
      id: 'stage-research',
      name: 'Research',
      category: 'research',
      sort_order: 0,
      active_task_count: 1,
      archived_task_count: 2,
    },
    {
      id: 'stage-in-progress',
      name: 'In progress',
      category: 'active',
      sort_order: 0,
      active_task_count: 2,
      archived_task_count: 8,
    },
    {
      id: 'stage-waiting-review',
      name: 'Waiting review',
      category: 'waiting',
      sort_order: 0,
      active_task_count: 2,
      archived_task_count: 3,
    },
    {
      id: 'stage-on-hold',
      name: 'On hold',
      category: 'on_hold',
      sort_order: 0,
      active_task_count: 1,
      archived_task_count: 1,
    },
  ];
  const [stageResearch, stageActive, stageWaiting, stageOnHold] = workStages;

  const mainTaskId = 'orch-webhook-retry';
  const reviewerSessionId = 'sf-104';

  const mainWorkflow = {
    run_id: 'wfr-801',
    workflow_id: 'coding',
    revision: 3,
    stage_id: 'verify',
    stage_summary: 'Independent behavior and code-quality review',
    status: 'active',
    description: 'Idempotent webhook retry queue',
    cwd: webhookWorktreeRoot,
    physical_cwd: webhookWorktreeRoot,
  };

  const reviewerWorkflow = {
    run_id: 'wfr-804',
    workflow_id: 'review',
    revision: 2,
    stage_id: 'verify',
    stage_summary: 'Confirm edge cases against callers and race tests',
    status: 'active',
    description: 'Independent webhook retry verification',
    session_id: reviewerSessionId,
    cwd: webhookWorktreeRoot,
    physical_cwd: webhookWorktreeRoot,
  };

  const mainTask = {
    archived: false,
    waiting: true,
    id: mainTaskId,
    memory_ref: 'mref_YzpvcmNoLTE',
    kind: 'managed',
    title: 'Add idempotent retry queue for outbound webhooks',
    configuration: 'architect',
    origin: 'registered',
    cwd: webhookWorktreeRoot,
    physical_cwd: webhookWorktreeRoot,
    project: projectCheckout,
    worktree: {
      is_linked: true,
      branch: 'feat/webhook-retries',
      path: webhookWorktreeRoot,
    },
    work_stage: stageActive,
    status: 'working',
    active_count: 2,
    created_at: secondsAgoIso(18 * 60),
    latest_activity_at: secondsAgoIso(40),
    workflow: mainWorkflow,
  };

  const externalAuditTask = {
    archived: false,
    waiting: false,
    id: 'orch-lock-audit',
    kind: 'external',
    title: 'Audit PostgreSQL advisory lock timeouts',
    initiator: 'claude-code',
    origin: 'observed',
    cwd: checkoutRoot,
    physical_cwd: checkoutRoot,
    project: projectCheckout,
    work_stage: stageResearch,
    status: 'external',
    active_count: 0,
    created_at: secondsAgoIso(74 * 60),
    latest_activity_at: secondsAgoIso(32 * 60),
    workflow: {
      run_id: 'wfr-792',
      workflow_id: 'review',
      revision: 3,
      stage_id: 'report',
      stage_summary: 'Explain confirmed findings',
      status: 'exited',
      cwd: checkoutRoot,
      physical_cwd: checkoutRoot,
    },
  };

  const finishedPdfTask = {
    archived: false,
    waiting: false,
    id: 'orch-invoice-pool',
    kind: 'managed',
    title: 'Move invoice PDF generation into bounded worker pool',
    configuration: 'architect',
    origin: 'registered',
    cwd: checkoutRoot,
    physical_cwd: checkoutRoot,
    project: projectCheckout,
    work_stage: stageWaiting,
    status: 'finished',
    outcome: 'completed',
    active_count: 0,
    created_at: secondsAgoIso(160 * 60),
    latest_activity_at: secondsAgoIso(95 * 60),
  };

  const gatewayRateLimitTask = {
    archived: false,
    waiting: true,
    id: 'orch-rate-limit',
    kind: 'external',
    title: 'Implement sliding-window rate limiter middleware',
    initiator: 'codex',
    origin: 'observed',
    cwd: gatewayRoot,
    physical_cwd: gatewayRoot,
    project: projectGateway,
    worktree: {
      is_linked: true,
      branch: 'feat/rate-limiter',
      path: '/home/dev/workspace/wt/rate-limiter',
    },
    work_stage: stageActive,
    status: 'external',
    active_count: 1,
    created_at: secondsAgoIso(25 * 60),
    latest_activity_at: secondsAgoIso(4 * 60),
    workflow: {
      run_id: 'wfr-799',
      workflow_id: 'coding',
      revision: 2,
      stage_id: 'build',
      stage_summary: 'Implement changes and tests',
      status: 'active',
      cwd: gatewayRoot,
      physical_cwd: gatewayRoot,
    },
  };

  const gatewayPoolTask = {
    archived: false,
    waiting: false,
    id: 'orch-h3-pool',
    kind: 'managed',
    title: 'Benchmark HTTP/3 upstream connection pooling',
    configuration: 'daily',
    origin: 'registered',
    cwd: gatewayRoot,
    physical_cwd: gatewayRoot,
    project: projectGateway,
    work_stage: stageOnHold,
    status: 'finished',
    outcome: 'completed',
    active_count: 0,
    created_at: secondsAgoIso(240 * 60),
    latest_activity_at: secondsAgoIso(185 * 60),
  };

  const docsTypespecTask = {
    archived: false,
    waiting: false,
    id: 'orch-typespec-sdk',
    kind: 'managed',
    title: 'Generate OpenAPI client SDK from TypeSpec contracts',
    configuration: 'daily',
    origin: 'registered',
    cwd: docsRoot,
    physical_cwd: docsRoot,
    project: projectDocs,
    work_stage: stageWaiting,
    status: 'finished',
    outcome: 'completed',
    active_count: 0,
    created_at: secondsAgoIso(320 * 60),
    latest_activity_at: secondsAgoIso(260 * 60),
  };

  const allTasks = [
    mainTask,
    externalAuditTask,
    finishedPdfTask,
    gatewayRateLimitTask,
    gatewayPoolTask,
    docsTypespecTask,
  ];

  // Subagent sessions for mainTask, including nested delegation (reviewer -> extractor).
  const sessions = [
    {
      transcript_cursor: 24,
      waiting: true,
      id: reviewerSessionId,
      memory_ref: 'mref_czpzZi0xMDQ',
      local_id: 'sf-3',
      orchestrator_id: mainTaskId,
      root_orchestrator_id: mainTaskId,
      agent: 'reviewer',
      initiator: 'architect',
      cwd: checkoutRoot,
      physical_cwd: checkoutRoot,
      status: 'running',
      description: 'Verify retry idempotency and error handling against webhook callers',
      has_write_fault: false,
      created_at: secondsAgoIso(210),
      updated_at: secondsAgoIso(40),
      last_turn_at: secondsAgoIso(210),
      last_activity_at: secondsAgoIso(40),
      latest_activity_at: secondsAgoIso(40),
    },
    {
      transcript_cursor: 8,
      waiting: false,
      id: 'sf-105',
      local_id: 'sf-1',
      orchestrator_id: reviewerSessionId,
      root_orchestrator_id: mainTaskId,
      parent_session_id: reviewerSessionId,
      agent: 'extractor',
      initiator: 'reviewer',
      cwd: checkoutRoot,
      physical_cwd: checkoutRoot,
      status: 'running',
      description: 'Run go test -race -cover ./internal/webhook/... and collect coverage',
      has_write_fault: false,
      created_at: secondsAgoIso(85),
      updated_at: secondsAgoIso(30),
      last_turn_at: secondsAgoIso(85),
      last_activity_at: secondsAgoIso(30),
      latest_activity_at: secondsAgoIso(30),
    },
    {
      transcript_cursor: 19,
      waiting: false,
      id: 'sf-102',
      memory_ref: 'mref_czpzZi0xMDI',
      local_id: 'sf-2',
      orchestrator_id: mainTaskId,
      root_orchestrator_id: mainTaskId,
      agent: 'coder',
      initiator: 'architect',
      cwd: checkoutRoot,
      physical_cwd: checkoutRoot,
      status: 'suspended',
      outcome: 'completed',
      description: 'Implement RetryScheduler with jittered backoff and race tests',
      has_write_fault: false,
      created_at: secondsAgoIso(11 * 60),
      updated_at: secondsAgoIso(4 * 60 + 20),
      last_turn_at: secondsAgoIso(11 * 60),
      last_activity_at: secondsAgoIso(4 * 60 + 20),
      latest_activity_at: secondsAgoIso(4 * 60 + 20),
    },
    {
      transcript_cursor: 12,
      waiting: false,
      id: 'sf-101',
      local_id: 'sf-1',
      orchestrator_id: mainTaskId,
      root_orchestrator_id: mainTaskId,
      agent: 'investigator',
      initiator: 'architect',
      cwd: checkoutRoot,
      physical_cwd: checkoutRoot,
      status: 'suspended',
      outcome: 'completed',
      description: 'Map outbound webhook callers and transactional outbox schema',
      has_write_fault: false,
      created_at: secondsAgoIso(16 * 60 + 30),
      updated_at: secondsAgoIso(12 * 60 + 10),
      last_turn_at: secondsAgoIso(16 * 60 + 30),
      last_activity_at: secondsAgoIso(12 * 60 + 10),
      latest_activity_at: secondsAgoIso(12 * 60 + 10),
    },
  ];

  const fileTokens = {
    retryGo: 'tok-retry-go',
    retryTestGo: 'tok-retry-test-go',
    storeGo: 'tok-store-go',
  };

  // Managed chat timeline showing: user prompt -> workflow activation -> collapsed steps ->
  // heterogeneous delegations (investigator on Pi, coder on Codex) -> workflow transitions ->
  // rich Markdown update with file links -> live wait on reviewer (Antigravity).
  const timeline = [
    {
      cursor: 1,
      created_at: secondsAgoIso(17 * 60 + 50),
      kind: 'input_sent',
      chat: {
        attempt_id: 1,
        message_id: 1,
        item_id: 'msg-1',
        text: 'Add idempotent exponential-backoff retries for outbound webhooks using the coding workflow: investigate callers first, implement with -race tests, then run independent review.',
      },
    },
    {
      cursor: 2,
      created_at: secondsAgoIso(17 * 60 + 42),
      kind: 'workflow',
      workflow: {
        run_id: 'wfr-801',
        workflow_id: 'coding',
        revision: 1,
        kind: 'activate',
        to: { id: 'plan', description: 'Confirm scope, schema, and caller contracts' },
        created_at: secondsAgoIso(17 * 60 + 42),
      },
    },
    {
      cursor: 3,
      created_at: secondsAgoIso(17 * 60 + 30),
      kind: 'thinking',
      chat: {
        attempt_id: 1,
        item_id: 'think-1',
        text: 'Check webhook dispatcher entry points before delegating deep caller tracing to the read-only investigator.',
      },
    },
    {
      cursor: 4,
      created_at: secondsAgoIso(17 * 60 + 20),
      completed_at: secondsAgoIso(17 * 60 + 18),
      kind: 'tool_result',
      chat: {
        attempt_id: 1,
        item_id: 'tool-1',
        tool: 'read_file',
        tool_subject: 'internal/webhook/dispatcher.go',
        tool_args: { path: 'internal/webhook/dispatcher.go', lines: '1-95' },
        text: 'Read 95 lines from internal/webhook/dispatcher.go',
      },
    },
    {
      cursor: 5,
      created_at: secondsAgoIso(16 * 60 + 30),
      kind: 'action',
      action: {
        id: 'act-1',
        owner: mainTaskId,
        tool: 'subagent_start',
        invoked: 5,
        invoked_at: secondsAgoIso(16 * 60 + 30),
        returned: 5,
        returned_at: secondsAgoIso(16 * 60 + 29),
        target_id: 'sf-101',
        targets: [{ local_id: 'sf-1', session_id: 'sf-101' }],
        timeout_seconds: 0,
      },
    },
    {
      cursor: 6,
      created_at: secondsAgoIso(12 * 60 + 10),
      kind: 'child_settlement',
      child_settlement: {
        session_id: 'sf-101',
        agent: 'investigator',
        description: 'Map outbound webhook callers and transactional outbox schema',
        prompt_number: 1,
        outcome: 'completed',
        response:
          'Mapped 3 webhook publishers (`checkout`, `refunds`, `disputes`). `outbox_deliveries` already enforces `UNIQUE (event_id, endpoint_id)` and tracks `attempt_count` + `next_attempt_at`.',
      },
    },
    {
      cursor: 7,
      created_at: secondsAgoIso(11 * 60 + 25),
      kind: 'workflow',
      workflow: {
        run_id: 'wfr-801',
        workflow_id: 'coding',
        revision: 2,
        kind: 'transition',
        from: { id: 'plan' },
        to: { id: 'build', description: 'Implement changes and tests' },
        basis: 'Outbox uniqueness key and all three caller contracts confirmed.',
        created_at: secondsAgoIso(11 * 60 + 25),
      },
    },
    {
      cursor: 8,
      created_at: secondsAgoIso(11 * 60),
      kind: 'action',
      action: {
        id: 'act-2',
        owner: mainTaskId,
        tool: 'subagent_start',
        invoked: 8,
        invoked_at: secondsAgoIso(11 * 60),
        returned: 8,
        returned_at: secondsAgoIso(10 * 60 + 59),
        target_id: 'sf-102',
        targets: [{ local_id: 'sf-2', session_id: 'sf-102' }],
        timeout_seconds: 0,
      },
    },
    {
      cursor: 9,
      created_at: secondsAgoIso(4 * 60 + 20),
      kind: 'child_settlement',
      child_settlement: {
        session_id: 'sf-102',
        agent: 'coder',
        description: 'Implement RetryScheduler with jittered backoff and race tests',
        prompt_number: 1,
        outcome: 'completed',
        response:
          'Implemented `RetryScheduler` with deterministic jittered backoff and idempotent delivery claiming in `internal/webhook/retry.go` and `internal/webhook/store.go`. `go test -race ./internal/webhook/...` passed (14/14).',
      },
    },
    {
      cursor: 10,
      created_at: secondsAgoIso(3 * 60 + 55),
      kind: 'workflow',
      workflow: {
        run_id: 'wfr-801',
        workflow_id: 'coding',
        revision: 3,
        kind: 'transition',
        from: { id: 'build' },
        to: { id: 'verify', description: 'Independent behavior and code-quality review' },
        basis: 'Retry scheduler implemented and race suite passed; starting independent verification.',
        created_at: secondsAgoIso(3 * 60 + 55),
      },
    },
    {
      cursor: 11,
      created_at: secondsAgoIso(3 * 60 + 40),
      kind: 'text',
      chat: {
        attempt_id: 1,
        item_id: 'ans-1',
        text: [
          '`coder` (**Antigravity**) implemented the retry queue and passed all 14 `-race` tests. Advanced the workflow to **`verify`** and launched an independent **`reviewer`** (**Codex**, running `review`) to audit callers:',
          '',
          '- `internal/webhook/retry.go`: bounded exponential backoff, deterministic jitter, and `Idempotency-Key` header',
          '- `internal/webhook/store.go`: atomic `FOR UPDATE SKIP LOCKED` retry batch claiming',
          '- `internal/webhook/retry_test.go`: concurrent deduplication and dead-letter transition tests',
        ].join('\n'),
        file_links: [
          { raw_target: 'internal/webhook/retry.go', token: fileTokens.retryGo },
          { raw_target: 'internal/webhook/store.go', token: fileTokens.storeGo },
          { raw_target: 'internal/webhook/retry_test.go', token: fileTokens.retryTestGo },
        ],
      },
    },
    {
      cursor: 12,
      created_at: secondsAgoIso(210),
      kind: 'action',
      action: {
        id: 'act-3',
        owner: mainTaskId,
        tool: 'subagent_start',
        invoked: 12,
        invoked_at: secondsAgoIso(210),
        returned: 12,
        returned_at: secondsAgoIso(209),
        target_id: reviewerSessionId,
        targets: [{ local_id: 'sf-3', session_id: reviewerSessionId }],
        timeout_seconds: 0,
      },
    },
    {
      cursor: 13,
      created_at: secondsAgoIso(205),
      kind: 'action',
      action: {
        id: 'act-4',
        owner: mainTaskId,
        tool: 'subagent_wait',
        invoked: 13,
        invoked_at: secondsAgoIso(205),
        targets: [{ local_id: 'sf-3', session_id: reviewerSessionId }],
        timeout_seconds: 1800,
      },
    },
  ];

  const mainChat = {
    status: 'working',
    epoch: 1,
    revision: 5,
    attempt_id: 1,
    can_send: false,
    can_open: false,
    context_usage: {
      used_tokens: 84200,
      limit_tokens: 200000,
    },
    controls: {
      queue: [
        {
          id: 1,
          revision: 1,
          text: 'Once the reviewer signs off, update docs/webhooks.md with the retry schedule table and max-attempt environment variables.',
          images: [],
        },
      ],
      queue_revision: 1,
      paused: false,
      can_resume: false,
      can_queue: true,
      can_steer: true,
      steer: true,
      compact: true,
      can_compact: false,
      can_select_workflow: false,
      capability_revision: 2,
      models: [
        { model: 'gpt-6.3-astra', thinking: ['low', 'medium', 'high', 'xhigh'], images: true },
        { model: 'gpt-6.3-mini', thinking: ['low', 'medium', 'high'], images: true },
      ],
      commands: [],
      effective: { model: 'gpt-6.3-astra', thinking: 'high' },
      pending: false,
      settings_revision: 1,
    },
  };

  // Detailed subagent session view (sf-104: reviewer on Codex with its own `review` workflow).
  const reviewerDetail = {
    home_path: homePath,
    cursor: 24,
    project_key: projectCheckout.key,
    last_event_seq: 24,
    count_before: 0,
    count_within: 0,
    count_after: 0,
    history_indices: [],
    has_before: false,
    has_after: false,
    active_turn: 1,
    subagent_roles: {
      'sf-1': 'extractor',
    },
    session: {
      ...sessions[0],
      backend: 'codex',
      driver: 'codex',
      model: 'gpt-6.3-astra',
      thinking: 'high',
      last_event_seq: 24,
      has_runtime: true,
      turn_started_at: secondsAgoIso(210),
    },
    history: [
      {
        cursor: 1,
        seq: 1,
        prompt_number: 1,
        created_at: secondsAgoIso(210),
        kind: 'entry',
        slot: 0,
        entry: {
          kind: 'prompt',
          hidden: false,
          turn_number: 1,
          created_at: secondsAgoIso(210),
          status: 'neutral',
          text: 'Review the webhook retry queue changes in internal/webhook/ against all three callers (checkout, refunds, disputes). Verify idempotency under concurrent workers, dead-letter transitions, and race test coverage.',
        },
      },
      {
        cursor: 2,
        seq: 2,
        prompt_number: 1,
        created_at: secondsAgoIso(207),
        kind: 'entry',
        slot: 0,
        entry: {
          kind: 'workflow',
          hidden: false,
          turn_number: 1,
          created_at: secondsAgoIso(207),
          status: 'info',
          workflow: {
            run_id: 'wfr-804',
            workflow_id: 'review',
            revision: 1,
            kind: 'initial_workflow',
            to: { id: 'examine', description: 'Compare changed code against callers' },
            created_at: secondsAgoIso(207),
          },
        },
      },
      {
        cursor: 3,
        seq: 3,
        prompt_number: 1,
        created_at: secondsAgoIso(200),
        kind: 'entry',
        slot: 0,
        entry: {
          kind: 'thinking',
          hidden: false,
          turn_number: 1,
          created_at: secondsAgoIso(200),
          status: 'neutral',
          text: 'Inspect git diff across internal/webhook and trace every caller invoking EnqueueDelivery to confirm Idempotency-Key stability.',
        },
      },
      {
        cursor: 4,
        seq: 4,
        prompt_number: 1,
        created_at: secondsAgoIso(192),
        kind: 'entry',
        slot: 0,
        entry: {
          kind: 'tool',
          hidden: false,
          turn_number: 1,
          created_at: secondsAgoIso(192),
          completed_at: secondsAgoIso(189),
          status: 'success',
          tool_name: 'execute',
          tool_state: 'succeeded',
          subject: 'git diff --stat origin/main...HEAD',
          tool_args: [{ key: 'command', value: 'git diff --stat origin/main...HEAD' }],
          result: [
            ' internal/webhook/retry.go      | 75 ++++++++++++++++++++++++++++++------',
            ' internal/webhook/retry_test.go | 88 +++++++++++++++++++++++++++++++++++++++++++',
            ' internal/webhook/store.go      | 23 +++++++++-- ',
            ' docs/webhooks.md               | 24 ++++++++++++',
            ' 4 files changed, 195 insertions(+), 15 deletions(-)',
          ].join('\n'),
        },
      },
      {
        cursor: 5,
        seq: 5,
        prompt_number: 1,
        created_at: secondsAgoIso(176),
        kind: 'entry',
        slot: 0,
        entry: {
          kind: 'tool',
          hidden: false,
          turn_number: 1,
          created_at: secondsAgoIso(176),
          completed_at: secondsAgoIso(174),
          status: 'success',
          tool_name: 'read_file',
          tool_state: 'succeeded',
          subject: 'internal/webhook/retry.go',
          tool_args: [
            {
              key: 'path',
              value: 'internal/webhook/retry.go',
              file_links: [{ raw_target: 'internal/webhook/retry.go', token: fileTokens.retryGo }],
            },
          ],
          result: 'Read 142 lines from internal/webhook/retry.go',
        },
      },
      {
        cursor: 6,
        seq: 6,
        prompt_number: 1,
        created_at: secondsAgoIso(145),
        kind: 'entry',
        slot: 0,
        entry: {
          kind: 'workflow',
          hidden: false,
          turn_number: 1,
          created_at: secondsAgoIso(145),
          status: 'info',
          workflow: {
            run_id: 'wfr-804',
            workflow_id: 'review',
            revision: 2,
            kind: 'transition',
            from: { id: 'examine' },
            to: { id: 'verify', description: 'Confirm edge cases against callers and race tests' },
            basis: 'Checked all 3 publishers and retry claim SQL; verifying race behavior and coverage.',
            created_at: secondsAgoIso(145),
          },
        },
      },
      {
        cursor: 7,
        seq: 7,
        prompt_number: 1,
        created_at: secondsAgoIso(125),
        kind: 'entry',
        slot: 0,
        entry: {
          kind: 'tool',
          hidden: false,
          turn_number: 1,
          created_at: secondsAgoIso(125),
          completed_at: secondsAgoIso(119),
          status: 'success',
          tool_name: 'execute',
          tool_state: 'succeeded',
          subject: 'go test -race -count=1 -cover ./internal/webhook/...',
          tool_args: [
            { key: 'command', value: 'go test -race -count=1 -cover ./internal/webhook/...' },
            { key: 'cwd', value: checkoutRoot },
          ],
          result: [
            '=== RUN   TestRetryScheduler_ExponentialBackoff',
            '--- PASS: TestRetryScheduler_ExponentialBackoff (0.01s)',
            '=== RUN   TestRetryScheduler_IdempotentConcurrentClaim',
            '--- PASS: TestRetryScheduler_IdempotentConcurrentClaim (0.04s)',
            '=== RUN   TestRetryScheduler_DeadLetterAfterMaxAttempts',
            '--- PASS: TestRetryScheduler_DeadLetterAfterMaxAttempts (0.01s)',
            'ok  \tcheckout-service/internal/webhook\t0.412s\tcoverage: 94.6% of statements',
          ].join('\n'),
        },
      },
      {
        cursor: 8,
        seq: 8,
        prompt_number: 1,
        created_at: secondsAgoIso(85),
        kind: 'action',
        slot: 0,
        action: {
          id: 'act-rev-1',
          owner: reviewerSessionId,
          caller_session_id: reviewerSessionId,
          tool: 'subagent_start',
          invoked: 8,
          invoked_at: secondsAgoIso(85),
          returned: 8,
          returned_at: secondsAgoIso(84),
          target_id: 'sf-105',
          targets: [{ local_id: 'sf-1', session_id: 'sf-105' }],
          timeout_seconds: 0,
        },
      },
      {
        cursor: 9,
        seq: 9,
        prompt_number: 1,
        created_at: secondsAgoIso(80),
        kind: 'action',
        slot: 0,
        action: {
          id: 'act-rev-2',
          owner: reviewerSessionId,
          caller_session_id: reviewerSessionId,
          tool: 'subagent_wait',
          invoked: 9,
          invoked_at: secondsAgoIso(80),
          targets: [{ local_id: 'sf-1', session_id: 'sf-105' }],
          timeout_seconds: 600,
        },
      },
      {
        cursor: 10,
        seq: 10,
        prompt_number: 1,
        created_at: secondsAgoIso(40),
        kind: 'entry',
        slot: 0,
        entry: {
          kind: 'thinking',
          hidden: false,
          turn_number: 1,
          created_at: secondsAgoIso(40),
          status: 'neutral',
          text: 'Verified deterministic jitter bounds and FOR UPDATE SKIP LOCKED claim semantics. Waiting for extractor full-package coverage summary before transitioning to report.',
        },
      },
    ],
  };

  // Git Changes + Unified Diff fixtures for checkout-service.
  const changes = {
    root: webhookWorktreeRoot,
    branch: 'feat/webhook-retries',
    unborn: false,
    restricted: false,
    workspaces: [
      {
        physical_cwd: webhookWorktreeRoot,
        root: webhookWorktreeRoot,
        shared: true,
      },
      {
        physical_cwd: '/home/dev/workspace/wt/retry-review',
        root: '/home/dev/workspace/wt/retry-review',
        session_id: reviewerSessionId,
        branch: 'verify/webhook-retries',
        session_count: 2,
      },
    ],
    files: [
      {
        path: 'internal/webhook/retry.go',
        index: { status: 'M', lines: { added: 64, removed: 11 } },
        worktree: { status: '' },
        preview: 'text',
      },
      {
        path: 'internal/webhook/retry_test.go',
        index: { status: 'A', lines: { added: 88, removed: 0 } },
        worktree: { status: '' },
        preview: 'text',
      },
      {
        path: 'internal/webhook/store.go',
        index: { status: 'M', lines: { added: 19, removed: 4 } },
        worktree: { status: '' },
        preview: 'text',
      },
      {
        path: 'docs/webhooks.md',
        index: { status: '' },
        worktree: { status: 'M', lines: { added: 24, removed: 0 } },
        preview: 'text',
      },
    ],
  };

  const retryPatch = [
    'diff --git a/internal/webhook/retry.go b/internal/webhook/retry.go',
    'index 8c2e41a..f3a91c2 100644',
    '--- a/internal/webhook/retry.go',
    '+++ b/internal/webhook/retry.go',
    '@@ -18,18 +18,39 @@ import (',
    ' \t"net/http"',
    ' \t"time"',
    ' )',
    ' ',
    '-const maxAttempts = 3',
    '+const (',
    '+\tdefaultBaseDelay   = 2 * time.Second',
    '+\tdefaultMaxDelay    = 15 * time.Minute',
    '+\tdefaultMaxAttempts = 6',
    '+\tidempotencyHeader  = "Idempotency-Key"',
    '+)',
    ' ',
    '-// Dispatch sends a webhook payload once without persistence.',
    '-func (s *RetryScheduler) Dispatch(ctx context.Context, d Delivery) error {',
    '-\treq, err := http.NewRequestWithContext(ctx, http.MethodPost, d.EndpointURL, d.BodyReader())',
    '+// NextDelay computes bounded exponential backoff with deterministic per-delivery jitter.',
    '+func (s *RetryScheduler) NextDelay(eventID string, attempt int) time.Duration {',
    '+\tdelay := min(s.baseDelay<<min(max(attempt-1, 0), 10), s.maxDelay)',
    '+\th := fnv.New32a()',
    '+\t_, _ = h.Write([]byte(fmt.Sprintf("%s:%d", eventID, attempt)))',
    '+\treturn delay + time.Duration(h.Sum32()%250)*time.Millisecond',
    '+}',
    '+',
    '+// DeliverAttempt dispatches one claimed outbox row and records retry or dead-letter state.',
    '+func (s *RetryScheduler) DeliverAttempt(ctx context.Context, d Delivery) error {',
    '+\treq, err := http.NewRequestWithContext(ctx, http.MethodPost, d.EndpointURL, d.BodyReader())',
    ' \tif err != nil {',
    ' \t\treturn fmt.Errorf("build webhook request: %w", err)',
    ' \t}',
    '+\treq.Header.Set(idempotencyHeader, d.IdempotencyKey())',
    ' \tresp, err := s.client.Do(req)',
    '-\tif err != nil {',
    '-\t\treturn err',
    '+\tif err != nil || resp.StatusCode >= http.StatusInternalServerError || resp.StatusCode == http.StatusTooManyRequests {',
    '+\t\treturn s.scheduleOrDeadLetter(ctx, d, err, resp)',
    ' \t}',
    ' \tdefer resp.Body.Close()',
    '-\treturn nil',
    '+\treturn s.store.MarkDelivered(ctx, d.ID, s.clock.Now())',
    ' }',
  ].join('\n');

  const diffsByPath = {
    'internal/webhook/retry.go': {
      file: changes.files[0],
      index: retryPatch,
      worktree: '',
    },
  };

  const retrySource = [
    'package webhook',
    '',
    'import (',
    '\t"context"',
    '\t"fmt"',
    '\t"hash/fnv"',
    '\t"net/http"',
    '\t"time"',
    ')',
    '',
    'const (',
    '\tdefaultBaseDelay   = 2 * time.Second',
    '\tdefaultMaxDelay    = 15 * time.Minute',
    '\tdefaultMaxAttempts = 6',
    '\tidempotencyHeader  = "Idempotency-Key"',
    ')',
    '',
    '// RetryScheduler dispatches claimed outbox rows with bounded exponential backoff.',
    'type RetryScheduler struct {',
    '\tclient    *http.Client',
    '\tstore     DeliveryStore',
    '\tbaseDelay time.Duration',
    '\tmaxDelay  time.Duration',
    '}',
    '',
    '// NextDelay computes bounded exponential backoff with deterministic per-delivery jitter.',
    'func (s *RetryScheduler) NextDelay(eventID string, attempt int) time.Duration {',
    '\tdelay := min(s.baseDelay<<min(max(attempt-1, 0), 10), s.maxDelay)',
    '\th := fnv.New32a()',
    '\t_, _ = h.Write([]byte(fmt.Sprintf("%s:%d", eventID, attempt)))',
    '\treturn delay + time.Duration(h.Sum32()%250)*time.Millisecond',
    '}',
    '',
    '// DeliverAttempt dispatches one claimed outbox row and records retry or dead-letter state.',
    'func (s *RetryScheduler) DeliverAttempt(ctx context.Context, d Delivery) error {',
    '\treq, err := http.NewRequestWithContext(ctx, http.MethodPost, d.EndpointURL, d.BodyReader())',
    '\tif err != nil {',
    '\t\treturn fmt.Errorf("build webhook request: %w", err)',
    '\t}',
    '\treq.Header.Set(idempotencyHeader, d.IdempotencyKey())',
    '\tresp, err := s.client.Do(req)',
    '\tif err != nil || retryable(resp.StatusCode) {',
    '\t\treturn s.scheduleOrDeadLetter(ctx, d, err, resp)',
    '\t}',
    '\tdefer resp.Body.Close()',
    '\treturn s.store.MarkDelivered(ctx, d.ID, time.Now().UTC())',
    '}',
  ].join('\n');

  const fileTreeByPath = {
    '': [
      { kind: 'dir', name: '.github', path: '.github', abs_path: `${webhookWorktreeRoot}/.github` },
      { kind: 'dir', name: 'api', path: 'api', abs_path: `${webhookWorktreeRoot}/api` },
      { kind: 'dir', name: 'dist', path: 'dist', abs_path: `${webhookWorktreeRoot}/dist` },
      { kind: 'dir', name: 'docs', path: 'docs', abs_path: `${webhookWorktreeRoot}/docs` },
      { kind: 'dir', name: 'internal', path: 'internal', abs_path: `${webhookWorktreeRoot}/internal` },
      { kind: 'dir', name: 'migrations', path: 'migrations', abs_path: `${webhookWorktreeRoot}/migrations` },
      { kind: 'file', name: '.gitignore', path: '.gitignore', abs_path: `${webhookWorktreeRoot}/.gitignore` },
      { kind: 'file', name: '.golangci.yml', path: '.golangci.yml', abs_path: `${webhookWorktreeRoot}/.golangci.yml` },
      { kind: 'file', name: 'coverage.out', path: 'coverage.out', abs_path: `${webhookWorktreeRoot}/coverage.out` },
      { kind: 'file', name: 'Dockerfile', path: 'Dockerfile', abs_path: `${webhookWorktreeRoot}/Dockerfile` },
      { kind: 'file', name: 'go.mod', path: 'go.mod', abs_path: `${webhookWorktreeRoot}/go.mod` },
      { kind: 'file', name: 'go.sum', path: 'go.sum', abs_path: `${webhookWorktreeRoot}/go.sum` },
      { kind: 'file', name: 'README.md', path: 'README.md', abs_path: `${webhookWorktreeRoot}/README.md` },
      { kind: 'file', name: 'Taskfile.yml', path: 'Taskfile.yml', abs_path: `${webhookWorktreeRoot}/Taskfile.yml` },
    ],
    internal: [
      { kind: 'dir', name: 'webhook', path: 'internal/webhook', abs_path: `${webhookWorktreeRoot}/internal/webhook` },
      { kind: 'dir', name: 'checkout', path: 'internal/checkout', abs_path: `${webhookWorktreeRoot}/internal/checkout` },
    ],
    'internal/webhook': [
      { kind: 'file', name: 'dispatcher.go', path: 'internal/webhook/dispatcher.go', abs_path: `${webhookWorktreeRoot}/internal/webhook/dispatcher.go` },
      { kind: 'file', name: 'retry.go', path: 'internal/webhook/retry.go', abs_path: `${webhookWorktreeRoot}/internal/webhook/retry.go` },
      { kind: 'file', name: 'retry_test.go', path: 'internal/webhook/retry_test.go', abs_path: `${webhookWorktreeRoot}/internal/webhook/retry_test.go` },
      { kind: 'file', name: 'store.go', path: 'internal/webhook/store.go', abs_path: `${webhookWorktreeRoot}/internal/webhook/store.go` },
    ],
    docs: [
      { kind: 'file', name: 'webhooks.md', path: 'docs/webhooks.md', abs_path: `${webhookWorktreeRoot}/docs/webhooks.md` },
    ],
  };

  const fileDecorations = {
    dist: { ignored: true },
    'coverage.out': { ignored: true },
    docs: { folder_status: 'modified' },
    'docs/webhooks.md': { status: 'M' },
    internal: { folder_status: 'modified' },
    'internal/webhook': { folder_status: 'modified' },
    'internal/webhook/retry.go': { status: 'M' },
    'internal/webhook/retry_test.go': { status: 'A' },
    'internal/webhook/store.go': { status: 'M' },
  };

  const openFileResponses = {
    'internal/webhook/retry.go': {
      token: fileTokens.retryGo,
      origin: { kind: 'task', id: mainTaskId },
      name: 'retry.go',
      path: `${webhookWorktreeRoot}/internal/webhook/retry.go`,
      home_path: homePath,
      host_user: hostUser,
      size: Buffer.byteLength(retrySource, 'utf8'),
      media_type: 'text/plain; charset=utf-8',
      preview_kind: 'text',
      language: 'go',
      text: retrySource,
    },
  };

  const boardResponse = {
    lanes: [
      {
        project: projectCheckout,
        unstaged: { tasks: [], total: 0, has_more: false },
        research: { tasks: [externalAuditTask], total: 1, has_more: false },
        active: { tasks: [mainTask], total: 1, has_more: false },
        waiting: { tasks: [finishedPdfTask], total: 1, has_more: false },
        on_hold: { tasks: [], total: 0, has_more: false },
        counts: { unstaged: 0, research: 1, active: 1, waiting: 1, on_hold: 0 },
      },
      {
        project: projectGateway,
        unstaged: { tasks: [], total: 0, has_more: false },
        research: { tasks: [], total: 0, has_more: false },
        active: { tasks: [gatewayRateLimitTask], total: 1, has_more: false },
        waiting: { tasks: [], total: 0, has_more: false },
        on_hold: { tasks: [gatewayPoolTask], total: 1, has_more: false },
        counts: { unstaged: 0, research: 0, active: 1, waiting: 0, on_hold: 1 },
      },
      {
        project: projectDocs,
        unstaged: { tasks: [], total: 0, has_more: false },
        research: { tasks: [], total: 0, has_more: false },
        active: { tasks: [], total: 0, has_more: false },
        waiting: { tasks: [docsTypespecTask], total: 1, has_more: false },
        on_hold: { tasks: [], total: 0, has_more: false },
        counts: { unstaged: 0, research: 0, active: 0, waiting: 1, on_hold: 0 },
      },
    ],
    counts: { unstaged: 0, research: 1, active: 2, waiting: 2, on_hold: 1 },
    projects: [projectCheckout, projectGateway, projectDocs, projectPayments],
    total_lanes: 3,
    has_more_lanes: false,
  };

  const registeredProjects = [
    {
      key: projectCheckout.key,
      name: projectCheckout.name,
      root_path: checkoutRoot,
      is_git: true,
      has_setup_script: true,
      setup_script: 'go mod download && task generate',
      worktree_count: 3,
      memory_excluded: false,
    },
    {
      key: projectGateway.key,
      name: projectGateway.name,
      root_path: gatewayRoot,
      is_git: true,
      has_setup_script: false,
      worktree_count: 1,
      memory_excluded: false,
    },
    {
      key: projectDocs.key,
      name: projectDocs.name,
      root_path: docsRoot,
      is_git: true,
      has_setup_script: false,
      worktree_count: 0,
      memory_excluded: false,
    },
    {
      key: projectPayments.key,
      name: projectPayments.name,
      root_path: paymentsRoot,
      is_git: true,
      has_setup_script: false,
      worktree_count: 0,
      memory_excluded: true,
    },
  ];

  const checkoutWorktrees = {
    main_checkout: {
      branch: 'main',
      path: checkoutRoot,
      chat_count: 2,
      running_count: 0,
    },
    worktrees: [
      {
        id: 'wt-webhook-retries',
        branch: 'feat/webhook-retries',
        path: webhookWorktreeRoot,
        ownership: 'managed',
        chat_count: 2,
        running_count: 1,
        status: {
          modified_count: 4,
          untracked_count: 1,
          dirty_submodules: false,
          ignored_present: false,
          unpushed_count: 2,
          detached_unreferenced_commits: false,
          locked: false,
          head_oid: 'f3a91c2',
          merged: false,
          can_delete_branch: true,
        },
      },
      {
        id: 'wt-clean-merged',
        branch: 'feat/clean-merged',
        path: '/home/dev/workspace/wt/clean-merged',
        ownership: 'managed',
        chat_count: 0,
        running_count: 0,
        status: {
          modified_count: 0,
          untracked_count: 0,
          dirty_submodules: false,
          ignored_present: false,
          unpushed_count: 0,
          detached_unreferenced_commits: false,
          locked: false,
          head_oid: '91b4c0d',
          merged: true,
          can_delete_branch: true,
        },
      },
      {
        id: 'wt-hotfix-auth',
        branch: 'hotfix/auth-token',
        path: '/home/dev/workspace/checkout-hotfix',
        ownership: 'external',
        chat_count: 0,
        running_count: 0,
        status: {
          modified_count: 0,
          untracked_count: 0,
          dirty_submodules: false,
          ignored_present: false,
          unpushed_count: 0,
          detached_unreferenced_commits: false,
          locked: false,
          head_oid: '44d8e1a',
          merged: false,
          can_delete_branch: false,
        },
      },
    ],
  };

  const checkoutGitRefs = {
    local_branches: [
      { ref: 'refs/heads/main', name: 'main', oid: '81a2b3c', has_local: true },
      { ref: 'refs/heads/feat/webhook-retries', name: 'feat/webhook-retries', oid: 'f3a91c2', has_local: true },
    ],
    remote_branches: [
      { ref: 'refs/remotes/origin/main', name: 'origin/main', oid: '81a2b3c', has_local: true },
    ],
    default_ref: 'refs/remotes/origin/main',
    has_remote: true,
    occupancy: {},
  };

  return {
    homePath,
    hostUser,
    mainTaskId,
    reviewerSessionId,
    checkoutRoot,
    webhookWorktreeRoot,
    projectCheckout,
    projectGateway,
    projects: [projectCheckout, projectGateway, projectDocs, projectPayments],
    registeredProjects,
    checkoutWorktrees,
    checkoutGitRefs,
    workStages,
    boardResponse,
    tasks: allTasks,
    taskSnapshots: {
      [mainTaskId]: {
        task: mainTask,
        chat: mainChat,
        cursor: 13,
        sessions,
        workflows: [mainWorkflow, reviewerWorkflow],
        timeline,
        count_before: 0,
        count_within: timeline.length,
        count_after: 0,
        history_indices: timeline.map((_, i) => i),
        has_before: false,
        has_after: false,
      },
    },
    sessionDetails: {
      [reviewerSessionId]: {
        ...reviewerDetail,
        count_within: reviewerDetail.history.length,
        history_indices: reviewerDetail.history.map((_, i) => i),
      },
    },
    changes,
    diffsByPath,
    fileTokens,
    fileTreeByPath,
    fileDecorations,
    openFileResponses,
    retrySource,
  };
}

function buildTasksResponse(fixtures, searchParams) {
  const archived = searchParams.get('archived') === 'true';
  const tasks = archived ? [] : fixtures.tasks;
  const stats = new Map();
  for (const project of fixtures.projects) {
    stats.set(project.key, { count: 0, waiting_count: 0, on_hold_count: 0 });
  }
  const cards = tasks.map((task) => {
    const groupKey = task.project.key;
    const entry = stats.get(groupKey) || { count: 0, waiting_count: 0, on_hold_count: 0 };
    entry.count += 1;
    if (task.work_stage?.category === 'waiting') entry.waiting_count += 1;
    if (task.work_stage?.category === 'on_hold') entry.on_hold_count += 1;
    stats.set(groupKey, entry);
    return { group_key: groupKey, task };
  });

  const groups = [...stats.entries()].map(([key, counts]) => ({ key, ...counts }));

  return {
    archived_count: 14,
    home_path: fixtures.homePath,
    host_user: fixtures.hostUser,
    tasks: cards,
    groups,
    projects: fixtures.projects,
    total: tasks.length,
    matching: tasks.length,
    has_more: false,
  };
}

function startMockServer(fixtures, theme) {
  const sseClients = new Set();

  const server = http.createServer((req, res) => {
    const url = new URL(req.url || '/', 'http://127.0.0.1');
    const pathname = url.pathname;

    if (pathname === '/health') {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ ok: true, web_mode: 'local', web_addr: '127.0.0.1:7337' }));
      return;
    }

    if (pathname === '/api/v1/web/tasks') {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify(buildTasksResponse(fixtures, url.searchParams)));
      return;
    }

    if (pathname === '/api/v1/web/tasks/outcomes') {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ outcomes: [] }));
      return;
    }

    if (pathname === '/api/v1/web/launch-options') {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(
        JSON.stringify({
          configurations: ['architect', 'daily'],
          revision: 'rev-1',
          directories: fixtures.projects.map((p) => p.path),
          workflows: ['coding', 'review', 'tech-solution'],
        }),
      );
      return;
    }

    if (pathname === '/api/v1/web/work-stages') {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ stages: fixtures.workStages }));
      return;
    }

    if (pathname === '/api/v1/web/board') {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify(fixtures.boardResponse));
      return;
    }

    if (pathname === '/api/v1/web/memory/status') {
      const summary = url.searchParams.get('summary');
      if (summary === '1' || summary === 'true') {
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ enabled: true }));
        return;
      }
      const projectKey = url.searchParams.get('project_key');
      const proj = projectKey
        ? fixtures.registeredProjects.find((p) => p.key === projectKey)
        : undefined;
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(
        JSON.stringify({
          enabled: true,
          interactive_mode: 'hybrid',
          embeddings: { status: 'healthy', model: 'bge-m3' },
          reranker: { status: 'healthy', model: 'bge-reranker-v2-m3' },
          index: {
            chunks_total: 4280,
            embeddings_pending: 0,
            rebuilding: false,
          },
          ...(proj
            ? {
                project: {
                  excluded: Boolean(proj.memory_excluded),
                  indexing_queued: false,
                  chunks_count: proj.memory_excluded ? 0 : 1420,
                  chats_count: proj.key === fixtures.projectCheckout.key ? 12 : 4,
                  archived_chats_count: proj.key === fixtures.projectCheckout.key ? 8 : 2,
                },
              }
            : {}),
        }),
      );
      return;
    }

    if (pathname === '/api/v1/web/memory/search') {
      const q = (url.searchParams.get('q') || '').trim();
      const scope = url.searchParams.get('scope') || 'project';
      const exact = url.searchParams.get('exact') === 'true';
      const rangesFor = (text, terms) =>
        terms
          .map((term) => {
            const start = text.toLowerCase().indexOf(term.toLowerCase());
            return start >= 0 ? { start, end: start + term.length } : null;
          })
          .filter(Boolean)
          .sort((a, b) => a.start - b.start);
      const snippet1 =
        'Implemented the retry queue with bounded exponential backoff, deterministic jitter, and Idempotency-Key header plus atomic FOR UPDATE SKIP LOCKED claiming.';
      const snippet2 =
        '=== RUN TestRetrySchedulerIdempotentClaiming\n--- PASS: TestRetrySchedulerIdempotentClaiming (0.04s)\nok  internal/webhook (14/14 passed with -race)';
      const snippet3 =
        'Decision: enforce UNIQUE (event_id, endpoint_id) on outbox_deliveries so every retry worker attempt stays idempotent across failovers.';
      const hits = q
        ? [
            {
              id: 'hit-1',
              memory_ref: 'mref_YzpvcmNoLTE',
              task_id: fixtures.mainTaskId,
              title: 'Add idempotent retry queue for webhooks',
              project_key: fixtures.projectCheckout.key,
              project_name: fixtures.projectCheckout.name,
              archived: false,
              semantic_only: false,
              anchor_cursor: 11,
              anchor_slot: 0,
              turn_ordinal: 1,
              block_kind: 'assistant',
              created_at: secondsAgoIso(3 * 60 + 40),
              snippet: snippet1,
              match_ranges: rangesFor(snippet1, ['retry', 'Idempotency']),
            },
            {
              id: 'hit-2',
              memory_ref: 'mref_czpzZi0xMDI',
              task_id: fixtures.mainTaskId,
              session_id: 'sf-102',
              role: 'coder',
              title: 'Add idempotent retry queue for webhooks',
              project_key: fixtures.projectCheckout.key,
              project_name: fixtures.projectCheckout.name,
              archived: false,
              semantic_only: false,
              anchor_cursor: 9,
              anchor_slot: 0,
              turn_ordinal: 1,
              block_kind: 'tool_output',
              created_at: secondsAgoIso(4 * 60 + 20),
              snippet: snippet2,
              match_ranges: rangesFor(snippet2, ['Retry', 'Idempotent']),
            },
            {
              id: 'hit-3',
              memory_ref: 'mref_YzpvcmNoLTI',
              task_id: 'task-archived-outbox',
              title: 'Migrate webhook outbox to SKIP LOCKED',
              project_key: fixtures.projectCheckout.key,
              project_name: fixtures.projectCheckout.name,
              archived: true,
              semantic_only: false,
              anchor_cursor: 18,
              anchor_slot: 0,
              turn_ordinal: 6,
              block_kind: 'assistant',
              created_at: secondsAgoIso(5 * 24 * 3600 + 1400),
              snippet: snippet3,
              match_ranges: rangesFor(snippet3, ['retry', 'idempotent']),
            },
            ...(scope === 'all' && !exact
              ? [
                  {
                    id: 'hit-4',
                    memory_ref: 'mref_YzpvcmNoLTM',
                    task_id: 'task-gateway-rl',
                    title: 'Prevent duplicate downstream calls on gateway timeout',
                    project_key: fixtures.projectGateway.key,
                    project_name: fixtures.projectGateway.name,
                    archived: false,
                    semantic_only: true,
                    anchor_cursor: 7,
                    anchor_slot: 0,
                    turn_ordinal: 3,
                    block_kind: 'assistant',
                    created_at: secondsAgoIso(2 * 24 * 3600 + 3600),
                    snippet:
                      'Clients reuse one deduplication token across upstream 504 replays so re-sending after transient timeouts never triggers a second side effect.',
                    match_ranges: [],
                  },
                ]
              : []),
          ]
        : [];
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(
        JSON.stringify({
          mode: exact ? 'exact' : 'hybrid',
          excluded_projects_omitted: scope === 'all',
          hits,
        }),
      );
      return;
    }

    if (pathname === '/api/v1/web/memory/find') {
      const q = (url.searchParams.get('q') || '').trim();
      const matches = q
        ? [
            {
              anchor_cursor: 1,
              anchor_slot: 0,
              turn_ordinal: 1,
              block_kind: 'user',
              created_at: secondsAgoIso(17 * 60 + 50),
              snippet: 'Add idempotent exponential-backoff retries for outbound webhooks',
              match_ranges: [{ start: 35, end: 40 }],
            },
            {
              anchor_cursor: 9,
              anchor_slot: 0,
              turn_ordinal: 1,
              block_kind: 'outcome',
              created_at: secondsAgoIso(4 * 60 + 20),
              snippet: 'Implemented RetryScheduler with deterministic jittered backoff',
              match_ranges: [{ start: 12, end: 17 }],
            },
            {
              anchor_cursor: 10,
              anchor_slot: 0,
              turn_ordinal: 1,
              block_kind: 'assistant',
              created_at: secondsAgoIso(3 * 60 + 55),
              snippet: 'Retry scheduler implemented and race suite passed',
              match_ranges: [{ start: 0, end: 5 }],
            },
            {
              anchor_cursor: 11,
              anchor_slot: 0,
              turn_ordinal: 1,
              block_kind: 'assistant',
              created_at: secondsAgoIso(3 * 60 + 40),
              snippet: 'coder (Antigravity) implemented the retry queue and passed all 14 -race tests.',
              match_ranges: [{ start: 36, end: 41 }],
            },
          ]
        : [];
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(
        JSON.stringify({
          total_entries: matches.length,
          has_more: false,
          matches,
        }),
      );
      return;
    }

    if (pathname === '/api/v1/web/projects') {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify(fixtures.registeredProjects));
      return;
    }

    const projectSummaryMatch = pathname.match(/^\/api\/v1\/web\/projects\/([^/]+)\/summary$/);
    if (projectSummaryMatch) {
      const key = decodeURIComponent(projectSummaryMatch[1]);
      const proj = fixtures.projects.find((p) => p.key === key) || fixtures.projectCheckout;
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(
        JSON.stringify({
          project: proj,
          active_count: 3,
          archived_count: 4,
          managed_worktrees_count: 2,
        }),
      );
      return;
    }

    const projectWorktreesMatch = pathname.match(/^\/api\/v1\/web\/projects\/([^/]+)\/worktrees$/);
    if (projectWorktreesMatch) {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify(fixtures.checkoutWorktrees));
      return;
    }

    const projectRefsMatch = pathname.match(/^\/api\/v1\/web\/projects\/([^/]+)\/git-refs$/);
    if (projectRefsMatch) {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify(fixtures.checkoutGitRefs));
      return;
    }

    const projectMatch = pathname.match(/^\/api\/v1\/web\/projects\/([^/]+)$/);
    if (projectMatch) {
      const key = decodeURIComponent(projectMatch[1]);
      const proj =
        fixtures.registeredProjects.find((p) => p.key === key) || fixtures.registeredProjects[0];
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify(proj));
      return;
    }

    const filesTreeMatch = pathname.match(/^\/api\/v1\/web\/tasks\/([^/]+)\/files\/tree$/);
    if (filesTreeMatch) {
      const relPath = url.searchParams.get('path') || '';
      const entries = fixtures.fileTreeByPath[relPath] || [];
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(
        JSON.stringify({
          root_path: fixtures.webhookWorktreeRoot,
          path: relPath,
          entries,
          truncated: false,
        }),
      );
      return;
    }

    const fileDecorationsMatch = pathname.match(
      /^\/api\/v1\/web\/(?:tasks\/[^/]+|projects\/[^/]+)\/file-decorations$/,
    );
    if (fileDecorationsMatch && req.method === 'POST') {
      let body = '';
      req.on('data', (chunk) => {
        body += chunk;
      });
      req.on('end', () => {
        const parsed = body ? JSON.parse(body) : {};
        const entries = {};
        for (const p of parsed.paths || []) {
          if (fixtures.fileDecorations[p]) entries[p] = fixtures.fileDecorations[p];
        }
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ entries }));
      });
      return;
    }

    if (pathname === '/api/v1/web/monitor/demand' && req.method === 'PUT') {
      let body = '';
      req.on('data', (chunk) => {
        body += chunk;
      });
      req.on('end', () => {
        const parsed = body ? JSON.parse(body) : {};
        const revision = Number(parsed.revision || 1);
        const items = (parsed.interests || []).map(({ key }) => ({
          key,
          state: 'ready',
          dirty: false,
        }));
        res.writeHead(202, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ revision }));
        const frame = `event: monitor_update\ndata: ${JSON.stringify({ revision, items })}\n\n`;
        for (const client of sseClients) {
          client.write(frame);
        }
      });
      return;
    }

    const checkoutObsMatch = pathname.match(
      /^\/api\/v1\/web\/tasks\/([^/]+)\/checkout-observation$/,
    );
    if (checkoutObsMatch) {
      const id = decodeURIComponent(checkoutObsMatch[1]);
      const snap = fixtures.taskSnapshots[id] || fixtures.taskSnapshots[fixtures.mainTaskId];
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify(snap.task.worktree || {}));
      return;
    }

    const checkoutStatusMatch = pathname.match(
      /^\/api\/v1\/web\/projects\/([^/]+)\/checkout-status$/,
    );
    if (checkoutStatusMatch) {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify(fixtures.checkoutWorktrees.main_checkout));
      return;
    }

    const gitReviewMatch = pathname.match(
      /^\/api\/v1\/web\/(?:tasks\/[^/]+|projects\/[^/]+)\/git\/review$/,
    );
    if (gitReviewMatch) {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(
        JSON.stringify({
          provider: 'github',
          host: 'github.com',
          repo: 'acme/checkout-service',
          remote: 'origin',
          source_branch: 'feat/webhook-retries',
          target_branch: 'main',
          cli_name: 'gh',
          cli_status: 'ready',
        }),
      );
      return;
    }

    if (pathname === '/api/v1/web/files/open' && req.method === 'POST') {
      let body = '';
      req.on('data', (chunk) => {
        body += chunk;
      });
      req.on('end', () => {
        const parsed = body ? JSON.parse(body) : {};
        const fileResp =
          fixtures.openFileResponses[parsed.path] || Object.values(fixtures.openFileResponses)[0];
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify(fileResp));
      });
      return;
    }

    const webFileMatch = pathname.match(/^\/api\/v1\/web\/files\/([^/]+)$/);
    if (webFileMatch) {
      const fileResp = Object.values(fixtures.openFileResponses)[0];
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify(fileResp));
      return;
    }

    if (pathname === '/api/v1/web/file-availability') {
      const requested = url.searchParams.getAll('token');
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ available: requested, expired: [] }));
      return;
    }

    // /api/v1/web/tasks/:id/changes
    const changesMatch = pathname.match(/^\/api\/v1\/web\/tasks\/([^/]+)\/changes$/);
    if (changesMatch) {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify(fixtures.changes));
      return;
    }

    // /api/v1/web/tasks/:id/diff/contents
    const diffContentsMatch = pathname.match(/^\/api\/v1\/web\/tasks\/([^/]+)\/diff\/contents$/);
    if (diffContentsMatch) {
      const filePath = url.searchParams.get('path') || 'internal/webhook/retry.go';
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(
        JSON.stringify({
          preview: 'text',
          old_name: filePath,
          old_content: fixtures.retrySource,
          new_name: filePath,
          new_content: fixtures.retrySource,
        }),
      );
      return;
    }

    // /api/v1/web/tasks/:id/diff
    const diffMatch = pathname.match(/^\/api\/v1\/web\/tasks\/([^/]+)\/diff$/);
    if (diffMatch) {
      const filePath = url.searchParams.get('path') || 'internal/webhook/retry.go';
      const diff = fixtures.diffsByPath[filePath] || Object.values(fixtures.diffsByPath)[0];
      res.writeHead(200, {
        'Content-Type': 'application/json',
        'Subfleet-Patch-Version': 'demo-v1',
      });
      res.end(JSON.stringify(diff));
      return;
    }

    // /api/v1/web/tasks/:id/stop-scope
    const stopScopeMatch = pathname.match(/^\/api\/v1\/web\/tasks\/([^/]+)\/stop-scope$/);
    if (stopScopeMatch) {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(
        JSON.stringify({
          name: 'architect',
          available: true,
          descendants: 2,
          scope_token: 'scope-1',
          stopping: false,
          operations: [],
        }),
      );
      return;
    }

    // /api/v1/web/tasks/:id
    const taskMatch = pathname.match(/^\/api\/v1\/web\/tasks\/([^/]+)$/);
    if (taskMatch) {
      const id = decodeURIComponent(taskMatch[1]);
      const snapshot = fixtures.taskSnapshots[id];
      if (!snapshot) {
        res.writeHead(404, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ error: `task ${id} not found` }));
        return;
      }
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify(snapshot));
      return;
    }

    // /api/v1/sessions/:id
    const sessionMatch = pathname.match(/^\/api\/v1\/sessions\/([^/]+)$/);
    if (sessionMatch) {
      const id = decodeURIComponent(sessionMatch[1]);
      const detail = fixtures.sessionDetails[id];
      if (!detail) {
        res.writeHead(404, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ error: `session ${id} not found` }));
        return;
      }
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify(detail));
      return;
    }

    if (pathname === '/api/v1/web/stream') {
      res.writeHead(200, {
        'Content-Type': 'text/event-stream',
        'Cache-Control': 'no-cache',
        Connection: 'keep-alive',
      });
      res.write(': connected\n\n');
      if (url.searchParams.get('monitor') === 'true') {
        res.write('event: monitor_ready\ndata: {"connection_id":"demo-monitor"}\n\n');
      }
      sseClients.add(res);
      req.on('close', () => {
        sseClients.delete(res);
      });
      return;
    }

    // Static assets from internal/controller/web/dist with SPA fallback.
    const cleanPath = pathname === '/' ? '/index.html' : pathname;
    let filePath = path.join(DIST_DIR, cleanPath);
    if (!filePath.startsWith(DIST_DIR) || !fs.existsSync(filePath) || fs.statSync(filePath).isDirectory()) {
      filePath = path.join(DIST_DIR, 'index.html');
    }

    const ext = path.extname(filePath);
    const contentType = MIME_TYPES[ext] || 'application/octet-stream';

    if (filePath.endsWith('index.html')) {
      let html = fs.readFileSync(filePath, 'utf8');
      const borderColor = theme === 'light' ? '#c9d1d9' : '#30363d';
      const frameStyle = `<style>
html, body { background: transparent !important; margin: 0 !important; padding: 0 !important; overflow: hidden !important; }
#root { box-sizing: border-box !important; width: 100vw !important; height: 100vh !important; border: 1.5px solid ${borderColor} !important; border-radius: 10px !important; overflow: hidden !important; }
</style>`;
      const initScript = `<script>try{
        localStorage.setItem('subfleet.web.theme',${JSON.stringify(theme)});
        localStorage.setItem('subfleet:chats','open');
        localStorage.setItem('subfleet:activity','open');
        localStorage.setItem('subfleet:chats-width','286');
        localStorage.setItem('subfleet:activity-width','336');
        localStorage.setItem('subfleet:collapsed-projects','[]');
        localStorage.setItem('subfleet:expanded-parked-projects',${JSON.stringify(JSON.stringify([fixtures.projectGateway.key]))});
      }catch(e){}</script>`;
      html = html.replace('</head>', `${initScript}${frameStyle}</head>`);
      res.writeHead(200, { 'Content-Type': contentType });
      res.end(html);
      return;
    }

    res.writeHead(200, { 'Content-Type': contentType });
    fs.createReadStream(filePath).pipe(res);
  });

  return new Promise((resolve, reject) => {
    server.on('error', reject);
    server.listen(0, '127.0.0.1', () => {
      const addr = server.address();
      resolve({
        port: addr.port,
        close: () => {
          for (const client of sseClients) {
            client.end();
          }
          return new Promise((r) => server.close(r));
        },
      });
    });
  });
}

function sleep(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

function connectCdp(wsUrl) {
  return new Promise((resolve, reject) => {
    const ws = new WebSocket(wsUrl);
    let nextId = 1;
    const pending = new Map();

    ws.addEventListener('open', () => {
      resolve({
        send(method, params = {}, sessionId = undefined) {
          const id = nextId++;
          const payload = { id, method, params };
          if (sessionId) {
            payload.sessionId = sessionId;
          }
          return new Promise((res, rej) => {
            pending.set(id, { res, rej });
            ws.send(JSON.stringify(payload));
          });
        },
        close() {
          ws.close();
        },
      });
    });

    ws.addEventListener('message', (event) => {
      const msg = JSON.parse(String(event.data));
      if (msg.id && pending.has(msg.id)) {
        const { res, rej } = pending.get(msg.id);
        pending.delete(msg.id);
        if (msg.error) {
          rej(new Error(`CDP ${msg.error.code}: ${msg.error.message}`));
        } else {
          res(msg.result);
        }
      }
    });

    ws.addEventListener('error', (err) => {
      reject(new Error(`CDP WebSocket error: ${err.message || 'unknown'}`));
    });
  });
}

async function captureShotsWithChrome(chromeBin, shots, opts) {
  const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'subfleet-screenshot-'));
  const chrome = spawn(
    chromeBin,
    [
      '--headless=new',
      '--disable-gpu',
      '--no-sandbox',
      '--hide-scrollbars',
      '--remote-debugging-port=0',
      `--user-data-dir=${userDataDir}`,
      'about:blank',
    ],
    { stdio: ['ignore', 'ignore', 'pipe'] },
  );

  try {
    const browserWsUrl = await new Promise((resolve, reject) => {
      let stderrBuf = '';
      const timer = setTimeout(() => {
        reject(new Error(`Timed out waiting for Chrome DevTools endpoint. Stderr:\n${stderrBuf}`));
      }, 15000);

      chrome.stderr.on('data', (chunk) => {
        stderrBuf += chunk.toString('utf8');
        const match = stderrBuf.match(/DevTools listening on (ws:\/\/[^\s]+)/);
        if (match) {
          clearTimeout(timer);
          resolve(match[1]);
        }
      });
      chrome.on('exit', (code) => {
        clearTimeout(timer);
        reject(new Error(`Chrome exited early with code ${code}. Stderr:\n${stderrBuf}`));
      });
    });

    const cdp = await connectCdp(browserWsUrl);
    try {
      for (const shot of shots) {
        const { targetId } = await cdp.send('Target.createTarget', { url: 'about:blank' });
        const { sessionId } = await cdp.send('Target.attachToTarget', {
          targetId,
          flatten: true,
        });

        await cdp.send('Page.enable', {}, sessionId);
        await cdp.send(
          'Emulation.setDeviceMetricsOverride',
          {
            width: opts.width,
            height: opts.height,
            deviceScaleFactor: opts.scale,
            mobile: false,
          },
          sessionId,
        );

        await cdp.send('Page.navigate', { url: shot.url }, sessionId);

        const deadline = Date.now() + 20000;
        let ready = false;
        while (Date.now() < deadline) {
          const evalRes = await cdp.send(
            'Runtime.evaluate',
            { expression: shot.readyExpr, returnByValue: true },
            sessionId,
          );
          if (evalRes?.result?.value === true) {
            ready = true;
            break;
          }
          await sleep(150);
        }

        if (!ready) {
          const debugRes = await cdp.send(
            'Runtime.evaluate',
            { expression: 'document.body.innerText.slice(0, 600)', returnByValue: true },
            sessionId,
          );
          throw new Error(
            `Timed out waiting for "${shot.name}" to finish rendering. Body preview:\n${debugRes?.result?.value || ''}`,
          );
        }

        if (shot.prepareExpr) {
          await cdp.send(
            'Runtime.evaluate',
            { expression: shot.prepareExpr, awaitPromise: true },
            sessionId,
          );
        }

        await cdp.send(
          'Runtime.evaluate',
          { expression: 'document.fonts.ready', awaitPromise: true },
          sessionId,
        );
        await sleep(450);

        const { data } = await cdp.send(
          'Page.captureScreenshot',
          { format: 'png', omitBackground: true },
          sessionId,
        );

        fs.mkdirSync(path.dirname(shot.out), { recursive: true });
        fs.writeFileSync(shot.out, Buffer.from(data, 'base64'));
        console.log(`Saved ${shot.name}: ${shot.out}`);

        await cdp.send('Target.closeTarget', { targetId });
      }
    } finally {
      cdp.close();
    }
  } finally {
    chrome.kill('SIGKILL');
    fs.rmSync(userDataDir, { recursive: true, force: true });
  }
}

async function main() {
  const opts = parseArgs(process.argv.slice(2));

  if (!fs.existsSync(path.join(DIST_DIR, 'index.html'))) {
    throw new Error(`Built web assets not found at ${DIST_DIR}. Run "task build-web" first.`);
  }

  const chromeBin = findChromeBinary();
  const fixtures = buildFixtures();
  const server = await startMockServer(fixtures, opts.theme);
  const baseUrl = `http://127.0.0.1:${server.port}`;

  const allShots = [
    {
      name: 'main',
      url: `${baseUrl}/tasks/${encodeURIComponent(fixtures.mainTaskId)}`,
      out: path.join(opts.outDir, 'workbench-main.png'),
      readyExpr: `(() => {
        const text = document.body.innerText;
        return text.includes('Live') &&
          text.includes('Add idempotent retry queue') &&
          text.includes('Waiting for subagents') &&
          text.includes('extractor');
      })()`,
      prepareExpr: `(() => {
        const scroller = document.querySelector('.sf-timeline');
        if (scroller) scroller.scrollTop = scroller.scrollHeight;
      })()`,
    },
    {
      name: 'subagent',
      url: `${baseUrl}/tasks/${encodeURIComponent(fixtures.mainTaskId)}/sessions/${encodeURIComponent(fixtures.reviewerSessionId)}`,
      out: path.join(opts.outDir, 'workbench-subagent.png'),
      readyExpr: `(() => {
        const text = document.body.innerText;
        const reviewEl = document.querySelector('.sf-review');
        const reviewText = reviewEl ? reviewEl.innerText : '';
        const toggles = document.querySelectorAll('.sf-review button.sf-entry-toggle').length;
        return text.includes('Live') &&
          reviewText.includes('gpt-6.3-astra') &&
          reviewText.includes('go test -race') &&
          toggles >= 4;
      })()`,
      prepareExpr: `new Promise((resolve) => {
        // Expand the workflow transition and race-test tool call to showcase structured inspection.
        const toggles = [...document.querySelectorAll('.sf-review button.sf-entry-toggle[aria-expanded="false"]')];
        for (const btn of toggles) {
          const text = btn.textContent || '';
          if (text.includes('verify') && text.includes('examine') || text.includes('go test -race') || text.includes('Verified deterministic jitter')) {
            btn.click();
          }
        }
        setTimeout(resolve, 350);
      })`,
    },
    {
      name: 'board',
      url: `${baseUrl}/tasks/${encodeURIComponent(fixtures.mainTaskId)}`,
      out: path.join(opts.outDir, 'workbench-board.png'),
      readyExpr: `(() => {
        const text = document.body.innerText;
        return text.includes('Live') && !!document.querySelector('button[aria-label="Workspace board"]');
      })()`,
      prepareExpr: `new Promise((resolve) => {
        const btn = document.querySelector('button[aria-label="Workspace board"]');
        if (btn) btn.click();
        const deadline = Date.now() + 5000;
        const wait = () => {
          const text = document.body.innerText;
          if (text.includes('Workspace board') && text.includes('Waiting review') && text.includes('checkout-service')) {
            setTimeout(resolve, 400);
          } else if (Date.now() < deadline) {
            setTimeout(wait, 100);
          } else {
            resolve();
          }
        };
        wait();
      })`,
    },
    {
      name: 'files',
      url: `${baseUrl}/tasks/${encodeURIComponent(fixtures.mainTaskId)}?panel=files`,
      out: path.join(opts.outDir, 'workbench-files.png'),
      readyExpr: `(() => {
        const text = document.body.innerText;
        return text.includes('Live') && !!document.querySelector('button[aria-label="Taskfile.yml"]') && !!document.querySelector('button[aria-label="internal"]');
      })()`,
      prepareExpr: `new Promise((resolve) => {
        const clickBtn = (name) => {
          const btn = [...document.querySelectorAll('button')].find((b) => (b.getAttribute('aria-label') || b.textContent || '').trim() === name);
          if (btn) btn.click();
          return btn;
        };
        clickBtn('internal');
        const waitWebhook = () => {
          const wh = clickBtn('webhook');
          if (!wh) {
            setTimeout(waitWebhook, 100);
            return;
          }
          const waitRetry = () => {
            const retry = clickBtn('retry.go');
            if (!retry) {
              setTimeout(waitRetry, 100);
              return;
            }
            const waitSource = () => {
              const l26 = document.querySelector('button.sf-line-select[data-line="26"]');
              const l32 = document.querySelector('button.sf-line-select[data-line="32"]');
              if (!l26 || !l32) {
                setTimeout(waitSource, 100);
                return;
              }
              l26.click();
              setTimeout(() => {
                const l32Fresh = document.querySelector('button.sf-line-select[data-line="32"]');
                if (l32Fresh) {
                  l32Fresh.dispatchEvent(new MouseEvent('click', { bubbles: true, shiftKey: true }));
                }
                setTimeout(resolve, 450);
              }, 150);
            };
            waitSource();
          };
          waitRetry();
        };
        waitWebhook();
      })`,
    },
    {
      name: 'files-panel',
      readme: false,
      url: `${baseUrl}/tasks/${encodeURIComponent(fixtures.mainTaskId)}?panel=files`,
      out: path.join(opts.outDir, 'workbench-files-panel.png'),
      readyExpr: `(() => {
        const text = document.body.innerText;
        return text.includes('Live') && !!document.querySelector('button[aria-label="Taskfile.yml"]') && !!document.querySelector('button[aria-label="internal"]');
      })()`,
      prepareExpr: `new Promise((resolve) => {
        const clickBtn = (name) => {
          const btn = [...document.querySelectorAll('button')].find((b) => (b.getAttribute('aria-label') || b.textContent || '').trim() === name);
          if (btn) btn.click();
          return btn;
        };
        clickBtn('internal');
        const waitWebhook = () => {
          if (!clickBtn('webhook')) {
            setTimeout(waitWebhook, 100);
            return;
          }
          setTimeout(resolve, 450);
        };
        waitWebhook();
      })`,
    },
    {
      name: 'changes',
      url: `${baseUrl}/tasks/${encodeURIComponent(fixtures.mainTaskId)}?panel=changes&root=${encodeURIComponent(fixtures.webhookWorktreeRoot)}&diff=${encodeURIComponent('internal/webhook/retry.go')}`,
      out: path.join(opts.outDir, 'workbench-changes.png'),
      readyExpr: `(() => {
        const text = document.body.innerText;
        const diffEl = document.querySelector('.sf-diff-body');
        const hasDiff = diffEl && (diffEl.querySelector('diffs-container') || diffEl.innerText.includes('DeliverAttempt'));
        return text.includes('Live') && text.includes('feat/webhook-retries') && !!hasDiff;
      })()`,
      prepareExpr: `new Promise((resolve) => setTimeout(resolve, 700))`,
    },
    {
      name: 'changes-panel',
      readme: false,
      url: `${baseUrl}/tasks/${encodeURIComponent(fixtures.mainTaskId)}?panel=changes`,
      out: path.join(opts.outDir, 'workbench-changes-panel.png'),
      readyExpr: `(() => {
        const text = document.body.innerText;
        return text.includes('Live') && text.includes('retry_test.go') && text.includes('webhooks.md');
      })()`,
      prepareExpr: `new Promise((resolve) => setTimeout(resolve, 450))`,
    },
    {
      name: 'new-worktree',
      url: `${baseUrl}/tasks/${encodeURIComponent(fixtures.mainTaskId)}`,
      out: path.join(opts.outDir, 'workbench-new-worktree.png'),
      readyExpr: `(() => {
        const text = document.body.innerText;
        return text.includes('Live') && !!document.querySelector('button[aria-label="New chat in checkout-service"]');
      })()`,
      prepareExpr: `new Promise((resolve) => {
        const btn = document.querySelector('button[aria-label="New chat in checkout-service"]');
        if (btn) btn.click();
        const deadline = Date.now() + 5000;
        const waitDialog = () => {
          const newWt = [...document.querySelectorAll('label, button, span')].find((el) => el.textContent?.trim() === 'New worktree');
          if (newWt) {
            newWt.click();
            setTimeout(() => {
              const dialog = document.querySelector('[role="dialog"]');
              const branchInput = dialog?.querySelector('input[placeholder*="branch" i], input[aria-label*="branch" i], input[type="text"]:not([role="combobox"])');
              if (branchInput) {
                branchInput.focus();
                const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set;
                setter.call(branchInput, 'feat/dead-letter-replay');
                branchInput.dispatchEvent(new Event('input', { bubbles: true }));
              }
              setTimeout(() => {
                // Dismiss any open base-branch popup without closing the modal.
                const header = dialog?.querySelector('header, .ant-modal-title, strong');
                if (header) header.dispatchEvent(new MouseEvent('mousedown', { bubbles: true }));
                if (header) header.click();
                setTimeout(resolve, 450);
              }, 200);
            }, 400);
          } else if (Date.now() < deadline) {
            setTimeout(waitDialog, 100);
          } else {
            resolve();
          }
        };
        waitDialog();
      })`,
    },
    {
      name: 'worktrees',
      url: `${baseUrl}/tasks/${encodeURIComponent(fixtures.mainTaskId)}`,
      out: path.join(opts.outDir, 'workbench-worktrees.png'),
      readyExpr: `(() => {
        const text = document.body.innerText;
        return text.includes('Live') && !!document.querySelector('button[aria-label="Actions for checkout-service"]');
      })()`,
      prepareExpr: `new Promise((resolve) => {
        const menuBtn = document.querySelector('button[aria-label="Actions for checkout-service"]');
        if (menuBtn) menuBtn.click();
        const deadline = Date.now() + 5000;
        const waitMenu = () => {
          const item = [...document.querySelectorAll('[role="menuitem"]')].find((el) => el.textContent?.includes('Settings') || el.textContent?.includes('Project settings'));
          if (item) {
            item.click();
            const waitModal = () => {
              const text = document.body.innerText;
              if (text.includes('Main checkout') && text.includes('hotfix/auth-token')) {
                setTimeout(resolve, 400);
              } else if (Date.now() < deadline) {
                setTimeout(waitModal, 100);
              } else {
                resolve();
              }
            };
            waitModal();
          } else if (Date.now() < deadline) {
            setTimeout(waitMenu, 100);
          } else {
            resolve();
          }
        };
        waitMenu();
      })`,
    },
    {
      name: 'search',
      url: `${baseUrl}/tasks/${encodeURIComponent(fixtures.mainTaskId)}`,
      out: path.join(opts.outDir, 'workbench-search.png'),
      readyExpr: `(() => {
        const text = document.body.innerText;
        return text.includes('Live') && !!document.querySelector('button[aria-label="Search"]');
      })()`,
      prepareExpr: `new Promise((resolve) => {
        const btn = document.querySelector('button[aria-label="Search"]');
        if (btn) btn.click();
        const deadline = Date.now() + 5000;
        const waitDialog = () => {
          const input = document.querySelector('input[aria-label="Search query"]');
          const allBtn = [...document.querySelectorAll('button')].find((b) => b.textContent?.trim() === 'All projects');
          const toolOutBtn = [...document.querySelectorAll('button')].find((b) => b.textContent?.trim() === 'Tool output');
          if (input && allBtn && toolOutBtn) {
            allBtn.click();
            toolOutBtn.click();
            const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set;
            setter.call(input, 'idempotent retry');
            input.dispatchEvent(new Event('input', { bubbles: true }));
            const waitHits = () => {
              const text = document.body.innerText;
              if (text.includes('Migrate webhook outbox') && text.includes('Semantic')) {
                input.focus();
                input.setSelectionRange(input.value.length, input.value.length);
                setTimeout(resolve, 400);
              } else if (Date.now() < deadline) {
                setTimeout(waitHits, 100);
              } else {
                resolve();
              }
            };
            waitHits();
          } else if (Date.now() < deadline) {
            setTimeout(waitDialog, 100);
          } else {
            resolve();
          }
        };
        waitDialog();
      })`,
    },
    {
      name: 'find',
      url: `${baseUrl}/tasks/${encodeURIComponent(fixtures.mainTaskId)}`,
      out: path.join(opts.outDir, 'workbench-find.png'),
      readyExpr: `(() => {
        const text = document.body.innerText;
        return text.includes('Live') &&
          text.includes('implemented the retry queue') &&
          !!document.querySelector('button[aria-label="Find in conversation"]');
      })()`,
      prepareExpr: `new Promise((resolve) => {
        const scroller = document.querySelector('.sf-timeline');
        if (scroller) scroller.scrollTop = scroller.scrollHeight;
        const btn = document.querySelector('button[aria-label="Find in conversation"]');
        if (btn) btn.click();
        const deadline = Date.now() + 5000;
        const waitFind = () => {
          const input = document.querySelector('input[aria-label="Find in full history"]');
          if (input) {
            const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set;
            setter.call(input, 'retry');
            input.dispatchEvent(new Event('input', { bubbles: true }));
            const waitCount = () => {
              const status = document.querySelector('.sf-find-count');
              if (status && status.textContent?.includes('4 / 4')) {
                setTimeout(resolve, 450);
              } else if (Date.now() < deadline) {
                setTimeout(waitCount, 100);
              } else {
                resolve();
              }
            };
            waitCount();
          } else if (Date.now() < deadline) {
            setTimeout(waitFind, 100);
          } else {
            resolve();
          }
        };
        waitFind();
      })`,
    },
    {
      name: 'memory-settings',
      url: `${baseUrl}/tasks/${encodeURIComponent(fixtures.mainTaskId)}`,
      out: path.join(opts.outDir, 'workbench-memory-settings.png'),
      readyExpr: `(() => {
        const text = document.body.innerText;
        return text.includes('Live') && !!document.querySelector('button[aria-label="Settings"]');
      })()`,
      prepareExpr: `new Promise((resolve) => {
        const scroller = document.querySelector('.sf-timeline');
        if (scroller) scroller.scrollTop = scroller.scrollHeight;
        const btn = document.querySelector('button[aria-label="Settings"]');
        if (btn) btn.click();
        const deadline = Date.now() + 5000;
        const waitSettings = () => {
          const text = document.body.innerText;
          if (text.includes('Memory & Search') && text.includes('bge-m3') && text.includes('Rebuild index')) {
            setTimeout(resolve, 400);
          } else if (Date.now() < deadline) {
            setTimeout(waitSettings, 100);
          } else {
            resolve();
          }
        };
        waitSettings();
      })`,
    },
  ];

  const selectedShots =
    opts.view === 'all'
      ? allShots.filter((s) => s.readme !== false)
      : allShots.filter((s) => s.name === opts.view);

  try {
    await captureShotsWithChrome(chromeBin, selectedShots, opts);
  } finally {
    await server.close();
  }
}

main().catch((err) => {
  console.error(err instanceof Error ? err.message : String(err));
  process.exit(1);
});
