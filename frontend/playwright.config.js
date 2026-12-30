// Browser tests (`make e2e`): Playwright drives the real server — the Go
// binary with the embedded UI, the in-memory store and the demo data — in
// Chromium. They are not part of `make check`: they need a browser.
import { defineConfig, devices } from '@playwright/test';

const port = Number(process.env.E2E_PORT || 18180);
const baseURL = `http://127.0.0.1:${port}`;

export default defineConfig({
  testDir: 'e2e',
  outputDir: 'test-results',
  // One server with one user's data behind every test: no two at once.
  workers: 1,
  fullyParallel: false,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  reporter: process.env.CI ? [['github'], ['list']] : 'list',
  timeout: 30_000,
  use: {
    baseURL,
    trace: 'retain-on-failure',
    // A browser of the machine instead of Playwright's download (E2E_CHROMIUM=/usr/bin/chromium).
    launchOptions: process.env.E2E_CHROMIUM ? { executablePath: process.env.E2E_CHROMIUM } : {}
  },
  projects: [
    { name: 'setup', testMatch: /.*\.setup\.js/ },
    {
      name: 'chromium',
      dependencies: ['setup'],
      use: { ...devices['Desktop Chrome'], storageState: 'test-results/.auth/demo.json' }
    }
  ],
  webServer: {
    // The UI the binary embeds is internal/webui/dist: `make e2e` builds it first.
    command: 'go run ./cmd/server',
    cwd: '..',
    url: baseURL + '/readyz',
    reuseExistingServer: false,
    timeout: 120_000,
    // The variables below are laid over the shell's; what is not named here
    // comes from there.
    env: {
      DATABASE_URL: 'memory',
      ALLOW_SIGNUP: '0',
      PUBLIC_URL: '',
      // Never a store, a login provider or a mail server of the shell's.
      BLOB_S3_ENDPOINT: '',
      ARCHIVIST_OIDC_PROVIDERS: '',
      SMTP_HOST: '',
      SEED_DEMO: '1',
      COOKIE_SECURE: '0',
      ADDR: `127.0.0.1:${port}`,
      DATA_DIR: 'frontend/.e2e-data'
    }
  }
});
