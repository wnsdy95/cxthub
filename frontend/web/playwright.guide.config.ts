import { defineConfig, devices } from '@playwright/test';

const port = 4176;

/** Makes the pictures of the guide from the production build: `npm run guide:shots`. It is not a test, and CI does not run it. */
export default defineConfig({
  testDir: './guide-shots',
  outputDir: './test-results/guide-shots',
  fullyParallel: true,
  workers: 2,
  reporter: [['line']],
  use: { ...devices['Desktop Chrome'], baseURL: `http://127.0.0.1:${port}`, deviceScaleFactor: 2, timezoneId: 'UTC', trace: 'off' },
  webServer: {
    command: `npx vite build --logLevel warn && npx vite preview --host 127.0.0.1 --port ${port} --strictPort`,
    url: `http://127.0.0.1:${port}`,
    reuseExistingServer: false,
    timeout: 120_000,
  },
});
