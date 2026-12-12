import { expect, test } from '@playwright/test';

import { login } from './helpers';

test('teacher generates a fixed-template question', async ({ page }) => {
  await login(page, 'teacher');
  await page.getByRole('complementary', { name: '教师工作台导航' }).getByRole('button', { name: '题目生成' }).click();

  let requestBody: { requirement?: string } | undefined;
  await page.route('**/api/v1/ai/questions/generate', async (route) => {
    requestBody = route.request().postDataJSON();
    await route.fulfill({
      contentType: 'application/json',
      body: JSON.stringify({
        status: 'generated', title: '检索框 SQL 注入', fileName: 'scenario.json', language: 'json',
        summary: '基于固定 SQL 注入环境模板的入门练习，建议 10 分钟。',
        content: '{"schemaVersion":"1.0","template":"sql_injection","title":"检索框 SQL 注入","background":"资料检索页本应只展示已公开的记录。","task":"验证输入是否会改变查询条件。","hint":"比较正常检索与异常输入后页面的变化。","visibleLabel":"公开培训记录","hiddenLabel":"内部审阅记录"}',
        deployment: {
          difficulty: 'easy', accessMode: 'private', durationPreset: 'thirty_nine_minutes',
          displayDurationMinutes: 39, runtimeDurationMinutes: 39, resourceTier: 'small',
          cpuDeciCores: 1, memoryMb: 128, runtimeTemplate: 'basic_web_python', imageStatus: 'pending', deployable: false,
        },
      }),
    });
  });

  await page.getByRole('button', { name: /检索框 SQL 注入/ }).click();
  await expect(page.locator('[aria-live="polite"]')).toBeVisible();
  await expect(page.getByRole('heading', { name: '检索框 SQL 注入' })).toBeVisible({ timeout: 10_000 });
  expect(requestBody?.requirement).toContain('SQL 注入');
  await expect(page.getByRole('button', { name: '下载配置' })).toBeVisible();
  await expect(page.getByRole('button', { name: '确认发布到题库' })).toBeVisible();
});

test('teacher receives a clear message for a knowledge point without a template', async ({ page }) => {
  await login(page, 'teacher');
  await page.getByRole('complementary', { name: '教师工作台导航' }).getByRole('button', { name: '题目生成' }).click();

  await page.route('**/api/v1/ai/questions/generate', async (route) => {
    await route.fulfill({ contentType: 'application/json', body: JSON.stringify({ status: 'unsupported', message: '该考点题目暂无环境模板，暂时无法生成，正在完善中...' }) });
  });
  await page.getByLabel('输入题目生成要求').fill('生成一道 XSS 入门题');
  await page.getByRole('button', { name: '生成题目' }).click();
  await expect(page.getByText('该考点题目暂无环境模板，暂时无法生成，正在完善中...')).toBeVisible({ timeout: 9_000 });
});
