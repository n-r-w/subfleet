#!/usr/bin/env node
/**
 * Generates a clean, reproducible screenshot of the Subfleet Web Monitor UI
 * using the real built SPA bundle (`internal/controller/web/dist`) backed by
 * synthetic mock API responses and headless Chromium/Chrome.
 *
 * Usage:
 *   node scripts/generate-web-screenshot.mjs [--out docs/assets/web-monitor.png] [--theme dark|light]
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

function parseArgs(argv) {
  const opts = {
    out: path.join(REPO_ROOT, 'docs', 'assets', 'web-monitor.png'),
    theme: 'dark',
    width: 1520,
    height: 860,
    scale: 1,
  };
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    if (arg === '--out' && argv[i + 1]) {
      opts.out = path.resolve(argv[++i]);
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

function localIso(daysAgo, hours, minutes, seconds) {
  const d = new Date();
  d.setDate(d.getDate() - daysAgo);
  d.setHours(hours, minutes, seconds, 0);
  return d.toISOString();
}

function buildFixtures() {
  const projectSubfleet = {
    key: 'subfleet-go',
    name: 'subfleet-go',
    path: '/workspace/subfleet-go',
    kind: 'git',
    total_count: 16,
    active_count: 1,
    error_count: 0,
    fault_count: 0,
    latest_activity_at: localIso(0, 18, 29, 43),
  };

  const projects = [
    projectSubfleet,
    {
      key: 'acme-api',
      name: 'acme-api',
      path: '/workspace/acme-api',
      kind: 'git',
      total_count: 24,
      active_count: 0,
      error_count: 0,
      fault_count: 0,
      latest_activity_at: localIso(0, 15, 7, 46),
    },
    {
      key: 'docs-portal',
      name: 'docs-portal',
      path: '/workspace/docs-portal',
      kind: 'git',
      total_count: 12,
      active_count: 0,
      error_count: 0,
      fault_count: 0,
      latest_activity_at: localIso(0, 10, 6, 50),
    },
    {
      key: 'cli-toolkit',
      name: 'cli-toolkit',
      path: '/workspace/cli-toolkit',
      kind: 'git',
      total_count: 6,
      active_count: 0,
      error_count: 0,
      fault_count: 0,
      latest_activity_at: localIso(1, 22, 56, 12),
    },
    {
      key: 'data-pipeline',
      name: 'data-pipeline',
      path: '/workspace/data-pipeline',
      kind: 'git',
      total_count: 4,
      active_count: 0,
      error_count: 0,
      fault_count: 0,
      latest_activity_at: localIso(1, 19, 14, 30),
    },
  ];

  const makeSession = ({
    id,
    orch,
    agent,
    status = 'suspended',
    outcome = 'completed',
    description,
    createdAt,
    updatedAt,
  }) => ({
    id,
    local_id: id,
    orchestrator_id: orch,
    root_orchestrator_id: orch,
    agent,
    initiator: 'orchestrator',
    cwd: '/workspace/subfleet-go',
    physical_cwd: '/workspace/subfleet-go',
    status,
    ...(outcome ? { outcome } : {}),
    description,
    has_write_fault: false,
    created_at: createdAt,
    updated_at: updatedAt,
    last_turn_at: updatedAt,
    last_activity_at: updatedAt,
    latest_activity_at: updatedAt,
  });

  const sessions = [
    // orch-201: 3 sessions (1 running, 2 completed)
    makeSession({
      id: 'sf-204',
      orch: 'orch-201',
      agent: 'coder',
      status: 'running',
      outcome: undefined,
      description: 'Implement SSE heartbeat reconnect backoff and unit tests',
      createdAt: localIso(0, 18, 22, 10),
      updatedAt: localIso(0, 18, 29, 43),
    }),
    makeSession({
      id: 'sf-203',
      orch: 'orch-201',
      agent: 'investigator',
      description: 'Trace EventSource reconnect path in web monitor client',
      createdAt: localIso(0, 18, 12, 5),
      updatedAt: localIso(0, 18, 17, 20),
    }),
    makeSession({
      id: 'sf-202',
      orch: 'orch-201',
      agent: 'arch-assessor',
      description: 'Independent architectural assessment of web monitor streaming',
      createdAt: localIso(0, 17, 50, 0),
      updatedAt: localIso(0, 18, 2, 14),
    }),

    // orch-190: 4 sessions (3 completed, 1 failed)
    makeSession({
      id: 'sf-200',
      orch: 'orch-190',
      agent: 'code-quality',
      description: 'Independent code-quality check of operator route handlers',
      createdAt: localIso(0, 14, 10, 12),
      updatedAt: localIso(0, 14, 14, 22),
    }),
    makeSession({
      id: 'sf-199',
      orch: 'orch-190',
      agent: 'behavior-assessor',
      description: 'Verify pagination and search filters on project sessions endpoint',
      createdAt: localIso(0, 14, 1, 0),
      updatedAt: localIso(0, 14, 8, 45),
    }),
    makeSession({
      id: 'sf-198',
      orch: 'orch-190',
      agent: 'coder',
      outcome: 'failed',
      description: 'Add OpenAPI schema constraints for session query parameters',
      createdAt: localIso(0, 13, 45, 0),
      updatedAt: localIso(0, 13, 52, 18),
    }),
    makeSession({
      id: 'sf-197',
      orch: 'orch-190',
      agent: 'coder',
      description: 'Add OpenAPI schema constraints and regenerate client types',
      createdAt: localIso(0, 13, 53, 0),
      updatedAt: localIso(0, 14, 0, 10),
    }),

    // orch-184: selected session sf-196
    makeSession({
      id: 'sf-196',
      orch: 'orch-184',
      agent: 'analyst',
      description:
        'Independent behavioral and code-quality check of ACP transient retry and transcript sync changes',
      createdAt: localIso(0, 13, 9, 6),
      updatedAt: localIso(0, 13, 19, 55),
    }),

    // orch-172: 3 sessions (2 completed, 1 stopped)
    makeSession({
      id: 'sf-188',
      orch: 'orch-172',
      agent: 'coder',
      description: 'Add collapsible Markdown transcript rendering and copy actions',
      createdAt: localIso(0, 9, 30, 0),
      updatedAt: localIso(0, 9, 42, 42),
    }),
    makeSession({
      id: 'sf-187',
      orch: 'orch-172',
      agent: 'coder',
      outcome: 'stopped',
      description: 'Prototype virtualized list for long session transcripts',
      createdAt: localIso(0, 9, 15, 0),
      updatedAt: localIso(0, 9, 24, 10),
    }),
    makeSession({
      id: 'sf-186',
      orch: 'orch-172',
      agent: 'analyst',
      description: 'Compare transcript rendering options for large tool outputs',
      createdAt: localIso(0, 8, 55, 0),
      updatedAt: localIso(0, 9, 10, 32),
    }),

    // orch-160: 2 sessions (2 completed)
    makeSession({
      id: 'sf-175',
      orch: 'orch-160',
      agent: 'analyst',
      description: 'Independent behavioral and code-quality check of workflow state persistence',
      createdAt: localIso(1, 23, 35, 0),
      updatedAt: localIso(1, 23, 49, 11),
    }),
    makeSession({
      id: 'sf-174',
      orch: 'orch-160',
      agent: 'coder',
      description: 'Persist workflow stage transitions in SQLite repository',
      createdAt: localIso(1, 23, 10, 0),
      updatedAt: localIso(1, 23, 31, 40),
    }),

    // orch-148: 2 sessions (2 completed)
    makeSession({
      id: 'sf-162',
      orch: 'orch-148',
      agent: 'coder-simple',
      description: 'Run full task lint and task check after driver interface cleanup',
      createdAt: localIso(1, 22, 30, 0),
      updatedAt: localIso(1, 22, 47, 5),
    }),
    makeSession({
      id: 'sf-161',
      orch: 'orch-148',
      agent: 'extractor',
      description: 'Collect test coverage summary across driver packages',
      createdAt: localIso(1, 22, 18, 0),
      updatedAt: localIso(1, 22, 26, 52),
    }),

    // orch-135: 1 session (1 completed)
    makeSession({
      id: 'sf-150',
      orch: 'orch-135',
      agent: 'investigator',
      description: 'Audit Git worktree project grouping in session visibility store',
      createdAt: localIso(1, 20, 5, 0),
      updatedAt: localIso(1, 20, 20, 14),
    }),
  ];

  const selectedDetail = {
    project_key: 'subfleet-go',
    session: {
      ...sessions.find((s) => s.id === 'sf-196'),
      backend: 'antigravity',
      driver: 'acp',
      model: 'gemini-2.5-pro',
      last_event_seq: 42,
      has_runtime: false,
    },
    last_event_seq: 42,
    subagent_roles: {},
    entries: [
      {
        index: 1,
        kind: 'prompt',
        hidden: false,
        turn_number: 1,
        created_at: localIso(0, 13, 9, 6),
        status: 'info',
        text: 'Perform an independent behavioral and code-quality review of the ACP transient retry and transcript sync changes.',
      },
      {
        index: 2,
        kind: 'workflow',
        hidden: false,
        turn_number: 1,
        created_at: localIso(0, 13, 9, 12),
        status: 'info',
        workflow: {
          run_id: 'wf-42',
          workflow_id: 'subagent-analysis',
          revision: 1,
          kind: 'activate',
          to: { id: 'scope', summary: 'Define scope and gather evidence' },
          created_at: localIso(0, 13, 9, 12),
        },
      },
      {
        index: 3,
        kind: 'tool',
        hidden: false,
        turn_number: 1,
        created_at: localIso(0, 13, 10, 4),
        status: 'success',
        tool_name: 'execute',
        tool_state: 'succeeded',
        detail: 'git diff --stat origin/main...HEAD',
        result: '6 files changed, 284 insertions(+), 41 deletions(-)',
      },
      {
        index: 4,
        kind: 'thinking',
        hidden: false,
        turn_number: 1,
        created_at: localIso(0, 13, 12, 18),
        status: 'neutral',
        text: 'Accumulated text preserves full multi-attempt history, whereas raw output resets per attempt during the preparation phase.',
      },
      {
        index: 5,
        kind: 'tool',
        hidden: false,
        turn_number: 1,
        created_at: localIso(0, 13, 15, 50),
        status: 'success',
        tool_name: 'execute',
        tool_state: 'succeeded',
        detail: 'rg -n "nolint|encoding/json\\"|retry" internal/infra/driver/acp/interfaces.go internal/infra/driver/acp/retry.go',
        result: 'No matches found.',
      },
      {
        index: 6,
        kind: 'thinking',
        hidden: false,
        turn_number: 1,
        created_at: localIso(0, 13, 16, 54),
        status: 'neutral',
        text: 'Codebase scan confirms zero package leakage and no new linter suppressions introduced across core logic files.',
      },
      {
        index: 7,
        kind: 'tool',
        hidden: false,
        turn_number: 1,
        created_at: localIso(0, 13, 16, 54),
        status: 'success',
        tool_name: 'find_symbol',
        tool_state: 'succeeded',
        detail: 'ExtractRetryDelay',
        result: 'internal/infra/driver/acp/retry.go:42-68',
      },
      {
        index: 8,
        kind: 'thinking',
        hidden: false,
        turn_number: 1,
        created_at: localIso(0, 13, 17, 33),
        status: 'neutral',
        text: 'Log tail extraction matches the status checker across modules. Both paths inspect the same structured error envelope.',
      },
      {
        index: 9,
        kind: 'tool',
        hidden: false,
        turn_number: 1,
        created_at: localIso(0, 13, 17, 33),
        status: 'success',
        tool_name: 'execute',
        tool_state: 'succeeded',
        detail: 'go test -race -count=1 ./internal/infra/driver/acp/...',
        result: 'ok  github.com/n-r-w/subfleet/internal/infra/driver/acp  1.42s',
      },
      {
        index: 10,
        kind: 'tool',
        hidden: false,
        turn_number: 1,
        created_at: localIso(0, 13, 17, 38),
        status: 'success',
        tool_name: 'execute',
        tool_state: 'succeeded',
        detail: 'rg -n "context\\.Background|time\\.Sleep" internal/infra/driver/acp/retry_integration_test.go',
        result: 'No matches found.',
      },
      {
        index: 11,
        kind: 'thinking',
        hidden: false,
        turn_number: 1,
        created_at: localIso(0, 13, 17, 44),
        status: 'neutral',
        text: 'Coverage metrics indicate complete coverage across core dispatch and retry logic, with secondary branches ranging from 78 to 96%.',
      },
      {
        index: 12,
        kind: 'tool',
        hidden: false,
        turn_number: 1,
        created_at: localIso(0, 13, 18, 12),
        status: 'success',
        tool_name: 'execute',
        tool_state: 'succeeded',
        detail: 'task lint && task check',
        result: 'Coverage: 91.4%, required: 88.0%',
      },
      {
        index: 13,
        kind: 'workflow',
        hidden: false,
        turn_number: 1,
        created_at: localIso(0, 13, 18, 42),
        status: 'info',
        workflow: {
          run_id: 'wf-42',
          workflow_id: 'subagent-analysis',
          revision: 2,
          kind: 'transition',
          from: { id: 'synthesize', summary: 'Synthesize findings' },
          to: { id: 'deliver', summary: 'Deliver final assessment' },
          basis: 'Synthesized all behavioral, concurrency, edge-case, architecture, and coding-rule checks.',
          created_at: localIso(0, 13, 18, 42),
        },
      },
      {
        index: 14,
        kind: 'thinking',
        hidden: false,
        turn_number: 1,
        created_at: localIso(0, 13, 19, 29),
        status: 'neutral',
        text: 'Preparing concise evidence-backed assessment summary with verified test and coverage results.',
      },
      {
        index: 15,
        kind: 'workflow',
        hidden: false,
        turn_number: 1,
        created_at: localIso(0, 13, 19, 36),
        status: 'info',
        workflow: {
          run_id: 'wf-42',
          workflow_id: 'subagent-analysis',
          revision: 3,
          kind: 'exit',
          from: { id: 'deliver', summary: 'Deliver final assessment' },
          reason: 'Completed independent behavioral and code-quality analysis; no blocking issues found.',
          created_at: localIso(0, 13, 19, 36),
        },
      },
      {
        index: 16,
        kind: 'answer',
        hidden: false,
        turn_number: 1,
        created_at: localIso(0, 13, 19, 55),
        status: 'success',
        text: 'All behavioral, concurrency, and code-quality checks passed. Retry backoff, SSE replay cursor, and test coverage (91.4%) meet project requirements with no blocking findings.',
      },
    ],
  };

  return {
    projectsResponse: {
      web_mode: 'local',
      web_addr: '127.0.0.1:7337',
      projects,
    },
    projectSessionsResponse: {
      project: projectSubfleet,
      summary: {
        total: sessions.length,
        active: 1,
        errored: 0,
        faulted: 0,
      },
      available_roles: ['analyst', 'arch-assessor', 'behavior-assessor', 'code-quality', 'coder', 'coder-simple', 'extractor', 'investigator'],
      sessions,
      total_matching: sessions.length,
      total_groups: 7,
      has_more: false,
    },
    selectedSessionId: 'sf-196',
    selectedDetail,
  };
}

function startMockServer(fixtures, theme) {
  const sseClients = new Set();

  const server = http.createServer((req, res) => {
    const reqUrl = new URL(req.url || '/', 'http://127.0.0.1');
    const pathname = reqUrl.pathname;

    if (pathname === '/api/v1/projects') {
      res.writeHead(200, { 'Content-Type': 'application/json; charset=utf-8' });
      res.end(JSON.stringify(fixtures.projectsResponse));
      return;
    }

    if (pathname.startsWith('/api/v1/projects/') && pathname.endsWith('/sessions')) {
      res.writeHead(200, { 'Content-Type': 'application/json; charset=utf-8' });
      res.end(JSON.stringify(fixtures.projectSessionsResponse));
      return;
    }

    if (pathname.startsWith('/api/v1/sessions/')) {
      res.writeHead(200, { 'Content-Type': 'application/json; charset=utf-8' });
      res.end(JSON.stringify(fixtures.selectedDetail));
      return;
    }

    if (pathname === '/api/v1/reload' && req.method === 'POST') {
      res.writeHead(200, { 'Content-Type': 'application/json; charset=utf-8' });
      res.end(JSON.stringify({ applied: true }));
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
      const borderColor = theme === 'light' ? '#c9d1d9' : '#3b4452';
      const frameStyle = `<style>
html, body { background: transparent !important; margin: 0 !important; padding: 0 !important; overflow: hidden !important; }
#root { box-sizing: border-box !important; width: 100vw !important; height: 100vh !important; border: 2px solid ${borderColor} !important; border-radius: 10px !important; overflow: hidden !important; }
</style>`;
      const themeScript = `<script>try{localStorage.setItem('subfleet.web.theme',${JSON.stringify(theme)});}catch(e){}</script>`;
      html = html.replace('</head>', `${themeScript}${frameStyle}</head>`);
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

async function captureWithChrome(chromeBin, targetUrl, opts) {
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

      await cdp.send('Page.navigate', { url: targetUrl }, sessionId);

      // Wait until the UI renders transcript entries and reports Live SSE status.
      const deadline = Date.now() + 15000;
      let ready = false;
      while (Date.now() < deadline) {
        const evalRes = await cdp.send(
          'Runtime.evaluate',
          {
            expression: `(() => {
              const entries = document.querySelectorAll('.sf-entry-panel').length;
              const liveText = document.body.innerText.includes('Live');
              return entries >= 10 && liveText;
            })()`,
            returnByValue: true,
          },
          sessionId,
        );
        if (evalRes?.result?.value === true) {
          ready = true;
          break;
        }
        await sleep(150);
      }

      if (!ready) {
        throw new Error('Timed out waiting for Web Monitor UI to finish rendering.');
      }

      // Let fonts and auto-scroll settle cleanly.
      await cdp.send(
        'Runtime.evaluate',
        { expression: 'document.fonts.ready', awaitPromise: true },
        sessionId,
      );
      await sleep(300);

      const { data } = await cdp.send(
        'Page.captureScreenshot',
        { format: 'png', omitBackground: true },
        sessionId,
      );

      fs.mkdirSync(path.dirname(opts.out), { recursive: true });
      fs.writeFileSync(opts.out, Buffer.from(data, 'base64'));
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
    throw new Error(
      `Built web assets not found at ${DIST_DIR}. Run "task build-web" first.`,
    );
  }

  const chromeBin = findChromeBinary();
  const fixtures = buildFixtures();
  const server = await startMockServer(fixtures, opts.theme);

  try {
    const targetUrl = `http://127.0.0.1:${server.port}/projects/subfleet-go/sessions/${fixtures.selectedSessionId}`;
    await captureWithChrome(chromeBin, targetUrl, opts);
    console.log(`Screenshot saved to ${opts.out}`);
  } finally {
    await server.close();
  }
}

main().catch((err) => {
  console.error(err instanceof Error ? err.message : String(err));
  process.exit(1);
});
