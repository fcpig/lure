import { expect, test } from '@playwright/test';

import { login } from './helpers';

test.describe('AI connectivity through the platform API', () => {
  test('student can send a question and receive an AI answer @smoke', async ({ page }) => {
    await login(page, 'student');
    await page.getByRole('complementary', { name: '学生工作台导航' })
      .getByRole('button', { name: 'AI对话', exact: true }).click();

    await expect(page.getByLabel('输入 AI 问题')).toBeVisible();
    await page.getByLabel('输入 AI 问题').fill('为什么参数化查询能防止 SQL 注入？');
    await page.getByRole('button', { name: /^发送/ }).click();

    await expect(page.getByText('E2E AI 已连接，模型响应正常。', { exact: true })).toBeVisible({ timeout: 10000 });
    await expect(page.getByRole('paragraph').filter({ hasText: '为什么参数化查询能防止 SQL 注入？' }).first()).toBeVisible();
  });

  test('teacher can preview a supported template before publishing @smoke', async ({ page }) => {
    await login(page, 'teacher');
    await page.getByRole('complementary', { name: '教师工作台导航' })
      .getByRole('button', { name: '题目生成', exact: true }).click();

    await page.getByLabel('输入题目生成要求').fill('生成一道调试信息泄露的入门练习');
    await page.getByRole('button', { name: '生成题目', exact: true }).click();

    await expect(page.getByRole('heading', { name: '调试状态泄露', exact: true })).toBeVisible({ timeout: 10000 });
    await expect(page.getByRole('button', { name: '下载配置', exact: true })).toBeVisible();
    await expect(page.getByRole('button', { name: '确认发布到题库', exact: true })).toBeVisible();
  });
});
