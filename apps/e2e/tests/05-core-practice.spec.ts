import { expect, test } from '@playwright/test';

import { login } from './helpers';

test.describe('Core teaching and practice flows', () => {
  test('teacher can create a class and publish a training list @smoke', async ({ page }) => {
    await login(page, 'teacher');
    await expect(page.getByRole('heading', { name: '课后靶场实践', exact: true })).toBeVisible();

    const className = `E2E 班级 ${Date.now()}`;
    await page.getByRole('button', { name: '新建班级', exact: true }).first().click();
    await page.getByPlaceholder('例如：网络安全实践 1 班').fill(className);
    await page.getByPlaceholder('一句班级说明（可选）').fill('验证教师创建班级和发布题单的完整流程。');
    await page.getByRole('button', { name: '创建班级', exact: true }).click();

    await expect(page.getByRole('heading', { name: className, exact: true })).toBeVisible();
    await page.getByRole('button', { name: '训练题单', exact: true }).click();
    await page.getByRole('button', { name: '+ 新建题单', exact: true }).click();

    const dialog = page.getByRole('dialog', { name: '新建题单' });
    const trainingTitle = `E2E 训练 ${Date.now()}`;
    await dialog.getByLabel('题单名称').fill(trainingTitle);
    await dialog.getByLabel('实践说明（可选）').fill('验证题单可以创建并发布。');
    await dialog.getByRole('button', { name: '创建并发布题单', exact: true }).click();

    await expect(page.getByText('题单已创建并发布', { exact: true })).toBeVisible();
    await expect(page.getByRole('button', { name: trainingTitle, exact: true })).toBeVisible();
  });

  test('student can start a practice environment and reject a malformed flag @smoke', async ({ page }) => {
    await login(page, 'student');
    await page.getByRole('complementary', { name: '学生工作台导航' })
      .getByRole('button', { name: '自由练习', exact: true }).click();

    await expect(page.getByRole('heading', { name: '题库', exact: true })).toBeVisible();
    const challengeTitle = '遮罩之下';
    const challenge = page.getByRole('button').filter({ hasText: challengeTitle }).first();
    await expect(challenge).toBeVisible();
    await challenge.click();

    const modeDialog = page.getByRole('dialog', { name: challengeTitle });
    await expect(modeDialog).toBeVisible();
    await modeDialog.getByRole('button', { name: /自主解题/ }).click();

    await expect(page.getByRole('heading', { name: challengeTitle, exact: true })).toBeVisible();
    await page.getByRole('button', { name: '启动题目环境', exact: true }).click();
    await expect(page.getByRole('link', { name: /进入题目环境/ })).toBeVisible({ timeout: 10000 });

    const flagInput = page.getByRole('textbox', { name: '最终 Flag' });
    await expect(flagInput).toBeVisible();
    await flagInput.fill('not-a-flag');
    await page.getByRole('button', { name: '提交最终 Flag', exact: true }).click();
    await expect(page.locator('p[role="alert"]')).toContainText('Flag 格式不正确');

    page.on('dialog', (dialog) => void dialog.accept());
    await page.getByRole('button', { name: '关闭环境', exact: true }).click();
    await expect(page.getByText('题目环境已关闭。', { exact: true })).toBeVisible();
  });
});
