import { defineConfig, devices } from '@playwright/test';
import path from 'node:path';

const API_PORT = 18080;
const WEB_PORT = 13000;

export default defineConfig({
  testDir: './tests',
  fullyParallel: false,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  workers: 1,
  reporter: process.env.CI ? [['dot'], ['html', { open: 'never' }]] : 'line',
  timeout: 30000,
  use: {
    baseURL: `http://localhost:${WEB_PORT}`,
    trace: 'on-first-retry',
    screenshot: 'only-on-failure',
  },

  projects: [
    {
      name: 'chromium',
      use: { ...devices['Desktop Chrome'] },
    },
  ],

  globalSetup: path.resolve(import.meta.dirname, './global-setup.ts'),
  globalTeardown: path.resolve(import.meta.dirname, './global-teardown.ts'),
});
