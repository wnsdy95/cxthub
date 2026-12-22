import { defineConfig, devices } from '@playwright/test';

const port = 4174;
const sourcePort = 4175;
const backendPort = 18_907;
const mcpPort = 18_908;
const fullStack = Boolean(process.env.CXT_E2E_FULLSTACK);

/** Tests that load a module of `src` by itself, or put something in place of one. A build has no such modules. */
const SOURCE = /@source/;
/** Files with tests that write to the one real server (`fullStack`). They run one after another. */
const SERVER = /(collaboration-\w+|enterprise-\w+|ownership|profile-repositories-fullstack|ui-regressions)\.spec\.ts$/;

export default defineConfig({
  testDir: './e2e',
  fullyParallel: false,
  forbidOnly: Boolean(process.env.CI),
  retries: process.env.CI ? 1 : 0,
  workers: process.env.CI ? 2 : undefined,
  reporter: process.env.CI
    ? [['line'], ['html', { open: 'never' }]]
    : [['list']],
  use: {
    screenshot: 'only-on-failure',
    trace: 'on-first-retry',
    video: 'retain-on-failure',
  },
  projects: [
    // What people get is the build, and it is not the dev server's page: it writes `800ms` as `.8s`, for one, and the
    // scrollbar that read this was gone at once, on the live site alone.
    {
      name: 'chromium',
      testIgnore: SERVER,
      grepInvert: SOURCE,
      use: { ...devices['Desktop Chrome'], baseURL: `http://127.0.0.1:${port}` },
    },
    {
      name: 'server',
      testMatch: SERVER,
      workers: 1,
      use: { ...devices['Desktop Chrome'], baseURL: `http://127.0.0.1:${port}` },
    },
    {
      name: 'source',
      grep: SOURCE,
      use: { ...devices['Desktop Chrome'], baseURL: `http://127.0.0.1:${sourcePort}` },
    },
  ],
  webServer: [
    ...(fullStack
      ? [
          {
            name: 'cxtd',
            command: 'bash e2e/run-cxtd.sh',
            url: `http://127.0.0.1:${backendPort}/api/v1/health`,
            reuseExistingServer: false,
            timeout: 120_000,
            stdout: 'ignore' as const,
            stderr: 'pipe' as const,
          },
        ]
      : []),
    {
      name: 'web',
      command: `npx vite build --logLevel warn && ${fullStack ? `VITE_DEV_PROXY=http://127.0.0.1:${backendPort} VITE_DEV_MCP_PROXY=http://127.0.0.1:${mcpPort} ` : ''}npx vite preview --host 127.0.0.1 --port ${port} --strictPort`,
      url: `http://127.0.0.1:${port}`,
      // A server that is already there may show an older build, or stand before another backend.
      reuseExistingServer: false,
      timeout: 120_000,
      stdout: 'ignore',
      stderr: 'pipe',
    },
    {
      name: 'source',
      command: `npm run dev -- --host 127.0.0.1 --port ${sourcePort} --strictPort`,
      url: `http://127.0.0.1:${sourcePort}`,
      reuseExistingServer: !process.env.CI,
      timeout: 60_000,
      stdout: 'ignore',
      stderr: 'pipe',
    },
  ],
});
