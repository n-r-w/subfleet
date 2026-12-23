#!/usr/bin/env node
/**
 * Generates clean, reproducible screenshots of the Subfleet Web Workbench UI
 * using the real built SPA bundle (`internal/controller/web/dist`) backed by
 * synthetic Operator API fixtures and headless Chrome/Chromium.
 *
 * Usage:
 *   node scripts/generate-web-screenshot.mjs [--view all|main|subagent|changes] [--theme dark|light]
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

const VALID_VIEWS = new Set(['all', 'main', 'subagent', 'changes']);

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
    throw new Error(`Invalid --view "${opts.view}". Expected one of: all, main, subagent, changes.`);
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
  const checkoutRoot = '/home/dev/workspace/checkout-service';
  const gatewayRoot = '/home/dev/workspace/edge-gateway';
  const docsRoot = '/home/dev/workspace/docs-portal';

  const projectCheckout = {
    key: 'git:/home/dev/workspace/checkout-service',
    name: 'checkout-service',
    path: checkoutRoot,
  };
  const projectGateway = {
    key: 'git:/home/dev/workspace/edge-gateway',
    name: 'edge-gateway',
    path: gatewayRoot,
  };
  const projectDocs = {
    key: 'git:/home/dev/workspace/docs-portal',
    name: 'docs-portal',
    path: docsRoot,
  };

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
    cwd: checkoutRoot,
    physical_cwd: checkoutRoot,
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
    cwd: checkoutRoot,
    physical_cwd: checkoutRoot,
  };

  const mainTask = {
    archived: false,
    waiting: true,
    id: mainTaskId,
    kind: 'managed',
    title: 'Add idempotent retry queue for outbound webhooks',
    configuration: 'architect',
    origin: 'registered',
    cwd: checkoutRoot,
    physical_cwd: checkoutRoot,
    project: projectCheckout,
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
      can_select_workflow: false,
      capability_revision: 2,
      models: [
        { model: 'gpt-6.3-astra', thinking: ['low', 'medium', 'high', 'xhigh'], images: true },
        { model: 'gpt-6.3-mini', thinking: ['low', 'medium', 'high'], images: true },
      ],
      commands: [
        { name: '/compact', description: 'Compact conversation context', kind: 'standalone', source: 'native' },
      ],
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
    root: checkoutRoot,
    branch: 'feat/webhook-retries',
    unborn: false,
    restricted: false,
    workspaces: [
      {
        physical_cwd: checkoutRoot,
        root: checkoutRoot,
        shared: true,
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

  return {
    homePath,
    mainTaskId,
    reviewerSessionId,
    checkoutRoot,
    projects: [projectCheckout, projectGateway, projectDocs],
    tasks: allTasks,
    taskSnapshots: {
      [mainTaskId]: {
        task: mainTask,
        chat: mainChat,
        cursor: 13,
        sessions,
        workflows: [mainWorkflow, reviewerWorkflow],
        timeline,
        has_before: false,
        has_after: false,
      },
    },
    sessionDetails: {
      [reviewerSessionId]: reviewerDetail,
    },
    changes,
    diffsByPath,
    fileTokens,
  };
}

function buildTasksResponse(fixtures, searchParams) {
  const archived = searchParams.get('archived') === 'true';
  const grouping = searchParams.get('grouping') || 'project';
  const tasks = archived ? [] : fixtures.tasks;

  const groupCounts = new Map();
  const cards = tasks.map((task) => {
    const groupKey = grouping === 'project' ? task.project.key : grouping === 'activity' ? task.status : 'feed';
    groupCounts.set(groupKey, (groupCounts.get(groupKey) || 0) + 1);
    return { group_key: groupKey, task };
  });

  const groups = [...groupCounts.entries()].map(([key, count]) => ({ key, count }));

  return {
    archived_count: 14,
    home_path: fixtures.homePath,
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

    if (pathname === '/api/v1/web/file-availability') {
      const requested = url.searchParams.getAll('token');
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify(requested));
      return;
    }

    // /api/v1/web/tasks/:id/changes
    const changesMatch = pathname.match(/^\/api\/v1\/web\/tasks\/([^/]+)\/changes$/);
    if (changesMatch) {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify(fixtures.changes));
      return;
    }

    // /api/v1/web/tasks/:id/diff
    const diffMatch = pathname.match(/^\/api\/v1\/web\/tasks\/([^/]+)\/diff$/);
    if (diffMatch) {
      const filePath = url.searchParams.get('path') || 'internal/webhook/retry.go';
      const diff = fixtures.diffsByPath[filePath] || Object.values(fixtures.diffsByPath)[0];
      res.writeHead(200, { 'Content-Type': 'application/json' });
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
      name: 'changes',
      url: `${baseUrl}/tasks/${encodeURIComponent(fixtures.mainTaskId)}?panel=changes&root=${encodeURIComponent(fixtures.checkoutRoot)}&diff=${encodeURIComponent('internal/webhook/retry.go')}`,
      out: path.join(opts.outDir, 'workbench-changes.png'),
      readyExpr: `(() => {
        const text = document.body.innerText;
        const diffEl = document.querySelector('.sf-diff-body');
        const hasDiff = diffEl && (diffEl.querySelector('diffs-container') || diffEl.innerText.includes('DeliverAttempt'));
        return text.includes('Live') && text.includes('feat/webhook-retries') && !!hasDiff;
      })()`,
      prepareExpr: `new Promise((resolve) => setTimeout(resolve, 700))`,
    },
  ];

  const selectedShots = opts.view === 'all' ? allShots : allShots.filter((s) => s.name === opts.view);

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
