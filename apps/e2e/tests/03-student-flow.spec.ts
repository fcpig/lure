import { test, expect } from '@playwright/test';
import { login, logout } from './helpers';

test('student can open a pre-seeded training and teacher can review class data @smoke', async ({ page }) => {
  await login(page, 'student');
  const studentNav = page.getByRole('complementary', { name: '学生工作台导航' });
  await studentNav.getByRole('button', { name: '我的班级' }).click();
  const training = page.getByRole('button', { name: /继续训练/ });
  await expect(training).toBeVisible();
  await training.click();
  await expect(page.getByRole('heading', { name: '第 1 班基础题单', exact: true })).toBeVisible();

  await logout(page);
  await login(page, 'teacher');
  const teacherNav = page.getByRole('complementary', { name: '教师工作台导航' });
  await teacherNav.getByRole('button', { name: '班级管理' }).click();
  await expect(page.getByRole('heading', { name: '课后靶场实践', exact: true })).toBeVisible();
  await page.getByRole('article').filter({ hasText: '网络安全实践 1-1 班' })
    .getByRole('button', { name: '查看班级详情' }).click();
  await page.getByRole('navigation', { name: '班级功能' })
    .getByRole('button', { name: '学生数据' }).click();

  await expect(page.getByRole('heading', { name: '最近 14 天完成题次' })).toBeVisible();
  await expect(page.getByText('student01', { exact: true })).toBeVisible();
  await page.getByRole('button', { name: '刷新数据' }).click();
  await expect(page.getByText('学生数据已刷新')).toBeVisible();
  await page.getByRole('button', { name: '训练题单', exact: true }).click();
  await page.getByRole('button', { name: '+ 新建题单', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: '新建题单' });
  await dialog.getByLabel('题单名称').fill('补充阅读');
  await dialog.getByRole('button', { name: '创建并发布题单' }).click();
  await expect(page.getByText('题单已创建并发布')).toBeVisible();
  await logout(page);
  await login(page, 'student');
  await expect(page.getByRole('heading', { name: '第 1 班基础题单' })).toBeVisible();
  await page.getByRole('button', { name: /补充阅读/ }).click();
  await expect(page.getByText(/教师还没有为这个实践题单编排/)).toBeVisible();
});

test('a subject opens its linked exercise and returns to the original list @smoke', async ({ page }) => {
  await login(page, 'student');
  await page.goto('/student/subjects/web-html/');
  await page.getByRole('link', { name: /开始练习/ }).click();
  const picker = page.getByRole('dialog', { name: '遮罩之下' });
  await picker.getByRole('button', { name: /自主解题/ }).click();
  await page.getByRole('button', { name: /返回题单/ }).click();
  await expect(page.getByRole('heading', { name: '第 1 班基础题单' })).toBeVisible();
  await expect(page.getByRole('heading', { name: '日志中的编号' })).toBeVisible();
  await expect(picker).toHaveCount(0);
});

test('a learning goal recommends a class exercise with a downloadable attachment @smoke', async ({ page }) => {
  await login(page, 'student');
  await page.getByRole('button', { name: '智能学习', exact: true }).click();
  await page.getByText(/学习轨迹 · 目标/).click();
  await page.getByLabel('当前学习目标').fill('学习日志取证');
  await page.getByRole('button', { name: '保存目标' }).click();
  const mission = page.getByRole('region', { name: '日志中的编号' });
  await mission.getByRole('button', { name: /开始练习/ }).click();
  await page.getByRole('button', { name: /自主解题/ }).click();
  await page.getByRole('button', { name: '启动题目环境' }).click();
  const link = page.getByRole('link', { name: /进入题目环境/ });
  await expect(link).toBeVisible({ timeout: 10000 });
  const opened = page.waitForEvent('popup');
  await link.click();
  const runtime = await opened;
  const download = runtime.waitForEvent('download');
  await runtime.getByRole('link', { name: '下载附件' }).click();
  const file = await download;
  expect(file.suggestedFilename()).toBe('access.log');
  expect(await file.failure()).toBeNull();
  await runtime.close();
});
