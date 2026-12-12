import { test, expect } from '@playwright/test';
import { login, logout } from './helpers';

test.describe('Authentication and role navigation', () => {
  for (const role of ['student', 'teacher'] as const) {
    test(`${role} reaches the correct workspace @smoke`, async ({ page }) => {
      await login(page, role);
      await expect(page).toHaveURL(new RegExp(`/${role}/?$`));
      if (role === 'teacher') {
        await expect(page.getByRole('complementary', { name: '教师工作台导航' })).toBeVisible();
      } else {
        await expect(page.getByRole('complementary', { name: '学生工作台导航' })).toBeVisible();
      }
    });
  }

  test('administrator can read the school overview @smoke', async ({ page }) => {
    await login(page, 'admin');
    await expect(page.getByRole('heading', { name: '全校做题数据' })).toBeVisible();
    await expect(page.getByRole('heading', { name: /近 14 天通关趋势/ })).toBeVisible();
  });

  test('logout invalidates the session', async ({ page }) => {
    await login(page, 'student');
    await logout(page);
    await page.goto('/student');
    await expect(page).toHaveURL(/\/login\/?$/);
  });

  test('a new login returns other open workspaces to login', async ({ page, context }) => {
    await login(page, 'student');
    const secondWindow = await context.newPage();
    await login(secondWindow, 'teacher');
    await expect(page).toHaveURL(/\/login\/?$/, { timeout: 5000 });
  });
});
