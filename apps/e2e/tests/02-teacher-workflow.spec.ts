import { test, expect } from '@playwright/test';
import { login } from './helpers';

test.describe('Teacher workspace smoke flow', () => {
  test('teacher can navigate the core workspace sections @smoke', async ({ page }) => {
    await login(page, 'teacher');
    const nav = page.getByRole('complementary', { name: '教师工作台导航' });

    await nav.getByRole('button', { name: '题库管理' }).click();
    await expect(page.getByRole('heading', { name: '题库', exact: true })).toBeVisible();
    await expect(page.locator('.challenge-bank-panel')).toBeVisible();

    await nav.getByRole('button', { name: '班级管理' }).click();
    await expect(page.getByRole('heading', { name: '课后靶场实践', exact: true })).toBeVisible();

    await page.getByRole('button', { name: '查看班级详情' }).first().click();
    await page.getByRole('button', { name: '学生数据', exact: true }).click();
    await expect(page.getByRole('heading', { name: '各题单完成情况' })).toBeVisible();
    await expect(page.getByRole('heading', { name: '学生明细' })).toBeVisible();

    await nav.getByRole('button', { name: '教师信息' }).click();
    await expect(page.getByRole('heading', { name: '个人信息' })).toBeVisible();

  });

});
