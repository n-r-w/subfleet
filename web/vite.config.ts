import { readdir, readFile, writeFile } from 'node:fs/promises';
import { extname, resolve } from 'node:path';
import { brotliCompressSync, constants, gzipSync } from 'node:zlib';
import react from '@vitejs/plugin-react';
import { defineConfig, type Plugin } from 'vite';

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

// Pre-compresses written production assets without touching development or no-write builds.
function compressedAssets(): Plugin {
  return {
    name: 'subfleet-precompressed-assets',
    apply: 'build',
    async writeBundle(options, bundle) {
      if (!options.dir) throw new Error('Cannot compress web assets without an output directory');
      const directory = resolve(options.dir);
      const files = new Set(Object.keys(bundle).map((name) => resolve(directory, name)));
      // Vite copies public assets directly to disk, outside the Rolldown bundle.
      for (const entry of await readdir(directory, { recursive: true, withFileTypes: true })) {
        if (entry.isFile()) files.add(resolve(entry.parentPath, entry.name));
      }
      await Promise.all(
        Array.from(files, async (filename) => {
          if (!COMPRESSIBLE_EXTENSIONS.has(extname(filename))) return;
          const original = await readFile(filename);
          if (original.length < MIN_COMPRESS_BYTES) return;

          const gzip = gzipSync(original, { level: GZIP_LEVEL });
          gzip.fill(0, GZIP_MTIME_START, GZIP_MTIME_END);
          gzip[GZIP_OS] = 0;
          const brotli = brotliCompressSync(original, {
            params: {
              [constants.BROTLI_PARAM_QUALITY]: BROTLI_QUALITY,
              [constants.BROTLI_PARAM_MODE]: constants.BROTLI_MODE_TEXT,
            },
          });
          await Promise.all([
            gzip.length < original.length && writeFile(filename + GZIP_SUFFIX, gzip),
            brotli.length < original.length && writeFile(filename + BROTLI_SUFFIX, brotli),
          ]);
        }),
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
