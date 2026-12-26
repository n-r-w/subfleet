import { readdir, readFile, writeFile } from 'node:fs/promises';
import { extname, relative, resolve } from 'node:path';
import { brotliCompressSync, constants, gzipSync } from 'node:zlib';
import react from '@vitejs/plugin-react';
import { defineConfig, type Plugin } from 'vite';
import {
  type StartupBundlePolicy,
  verifyStartupBundle,
  type WrittenAssetSize,
} from './build/startupBudget.ts';

// Only write sidecars when transfer savings justify adding them to the binary.
const MIN_COMPRESS_BYTES = 1024;
const COMPRESSIBLE_EXTENSIONS = new Set(['.js', '.css', '.html', '.svg', '.json']);
const GZIP_LEVEL = 9;
const BROTLI_QUALITY = 6;

// RFC 1952 byte offsets for metadata that must not vary between builds.
const GZIP_MTIME_START = 4;
const GZIP_MTIME_END = 8;
const GZIP_OS = 9;

// Sidecars are written alongside, never instead of, their logical asset.
const GZIP_SUFFIX = '.gz';
const BROTLI_SUFFIX = '.br';

// Cold-load transfer limits and lazy-load boundaries enforced on every production build.
const STARTUP_BUNDLE_POLICY: StartupBundlePolicy = {
  minCompressBytes: MIN_COMPRESS_BYTES,
  maxEntryBrotliBytes: 140 * 1024,
  maxTotalStartupBrotliBytes: 550 * 1024,
  deferredCssSelectors: ['.sf-board-grid', '.sf-swimlane', '.sf-board-card', '.sf-manage-stages'],
  deferredModules: [
    {
      label: 'Workspace board and stage manager',
      pattern:
        /(^|\/)src\/components\/workstages\/(WorkspaceBoardOverlay|BoardCard|DropStagePicker|ManageStagesModal)\.tsx(\?|$)/,
    },
    { label: 'highlight.js', pattern: /(^|\/)node_modules\/highlight\.js\// },
    { label: '@pierre/diffs', pattern: /(^|\/)node_modules\/@pierre\/diffs\// },
    { label: 'shiki', pattern: /(^|\/)node_modules\/(@shikijs|shiki)\// },
    { label: 'FileViewer', pattern: /(^|\/)src\/components\/fileviewer\/FileViewer\.tsx(\?|$)/ },
    {
      label: 'Project dialogs',
      pattern: /(^|\/)src\/components\/projects\/(AddProjectModal|ProjectSettingsModal)\.tsx(\?|$)/,
    },
    {
      label: 'FileViewerPage',
      pattern: /(^|\/)src\/components\/fileviewer\/FileViewerPage\.tsx(\?|$)/,
    },
  ],
};

// Cache third-party code separately without grouping the viewer or diff dependencies.
const VENDOR_GROUPS = [
  { name: 'vendor-react', test: /node_modules\/(react|react-dom|scheduler)\// },
  {
    name: 'vendor-router-query',
    test: /node_modules\/(react-router|@tanstack\/(react-query|query-core))\//,
  },
  { name: 'vendor-antd', test: /node_modules\/(antd|@ant-design|@rc-component|@emotion|stylis)\// },
  {
    name: 'vendor-editor',
    test: /node_modules\/(@codemirror|@lezer|@marijn|style-mod|w3c-keyname)\//,
  },
  { name: 'vendor-markdown', test: /node_modules\/(marked|dompurify)\// },
];

// Pre-compresses written production assets and enforces cold-load transfer budgets without touching dev builds.
function compressedAssets(): Plugin {
  return {
    name: 'subfleet-precompressed-assets',
    apply: 'build',
    async writeBundle(options, bundle) {
      if (!options.dir) throw new Error('Cannot compress web assets without an output directory');
      const directory = resolve(options.dir);
      // Listing the written output includes Vite's copied public assets.
      const entries = await readdir(directory, { recursive: true, withFileTypes: true });
      const assetSizes = new Map<string, WrittenAssetSize>();
      await Promise.all(
        entries.map(async (entry) => {
          if (!entry.isFile() || !COMPRESSIBLE_EXTENSIONS.has(extname(entry.name))) return;
          const filename = resolve(entry.parentPath, entry.name);
          const relPath = relative(directory, filename).replaceAll('\\', '/');
          const original = await readFile(filename);
          if (original.length < MIN_COMPRESS_BYTES) {
            assetSizes.set(relPath, { rawBytes: original.length });
            return;
          }

          const gzip = gzipSync(original, { level: GZIP_LEVEL });
          gzip.fill(0, GZIP_MTIME_START, GZIP_MTIME_END);
          gzip[GZIP_OS] = 0;
          const brotli = brotliCompressSync(original, {
            params: {
              [constants.BROTLI_PARAM_QUALITY]: BROTLI_QUALITY,
              [constants.BROTLI_PARAM_MODE]: constants.BROTLI_MODE_TEXT,
            },
          });
          const wroteGzip = gzip.length < original.length;
          const wroteBrotli = brotli.length < original.length;
          await Promise.all([
            wroteGzip && writeFile(filename + GZIP_SUFFIX, gzip),
            wroteBrotli && writeFile(filename + BROTLI_SUFFIX, brotli),
          ]);
          assetSizes.set(relPath, {
            rawBytes: original.length,
            gzipBytes: wroteGzip ? gzip.length : undefined,
            brotliBytes: wroteBrotli ? brotli.length : undefined,
          });
        }),
      );
      const report = verifyStartupBundle(bundle, assetSizes, STARTUP_BUNDLE_POLICY);
      const entryKiB = Math.max(...Object.values(report.entryWireBytes)) / 1024;
      this.info(
        `Startup: ${entryKiB.toFixed(1)} KiB entry, ${(report.totalWireBytes / 1024).toFixed(1)} KiB total (Brotli); lazy CSS isolation passed.`,
      );
    },
  };
}

export default defineConfig({
  base: '/',
  plugins: [react(), compressedAssets()],
  build: {
    outDir: '../internal/controller/web/dist',
    emptyOutDir: true,
    sourcemap: false,
    rolldownOptions: {
      output: { codeSplitting: { groups: VENDOR_GROUPS } },
    },
  },
  server: {
    proxy: {
      '/api': {
        target: 'http://127.0.0.1:7337',
        changeOrigin: false,
      },
    },
  },
});
