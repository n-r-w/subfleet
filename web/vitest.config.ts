import react from '@vitejs/plugin-react';
import { defineConfig } from 'vitest/config';

/** Headroom above Testing Library's 5s asyncUtilTimeout so CI slowdowns do not abort tests mid-wait. */
const TEST_TIMEOUT_MS = 15_000;

export default defineConfig({
  plugins: [react()],
  test: {
    environment: 'jsdom',
    globals: true,
    testTimeout: TEST_TIMEOUT_MS,
    setupFiles: ['./src/test/setup.ts'],
    css: {
      include: [/\.css\?inline$/, /\.module\.css$/],
      modules: { classNameStrategy: 'scoped' },
    },
  },
});
