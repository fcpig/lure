import { Page } from '@playwright/test';

export const DEMO_ACCOUNTS = {
  admin: { username: 'lure', get password() {
    if (!process.env.E2E_ADMIN_PASSWORD) throw new Error('Missing E2E admin password');
    return process.env.E2E_ADMIN_PASSWORD;
  } },
  student: { username: 'student01', password: 'lure123456' },
  teacher: { username: 'teacher01', password: 'lure123456' },
};

export async function login(page: Page, role: keyof typeof DEMO_ACCOUNTS) {
  const { username, password } = DEMO_ACCOUNTS[role];

  await page.goto('/login');
  await page.fill('input[autocomplete="username"]', username);
  await page.fill('input[autocomplete="current-password"]', password);
  await page.click('button[type="submit"]');

  // Wait for redirect after successful login
  await page.waitForURL(new RegExp(`/${role}/?$`), { timeout: 5000 });
}

export async function logout(page: Page) {
  await page.getByRole('button', { name: '退出登录' }).click();
  await page.waitForURL(/\/login\/?/, { timeout: 5000 });
}
