import { expect, test } from '@playwright/test';

import { login } from './helpers';

const API_BASE_URL = 'http://localhost:18080/api/v1';

async function startChallenge(page: import('@playwright/test').Page, code: string): Promise<{ contentUrl: string; instanceId: string }> {
  const catalogResponse = await page.request.get(`${API_BASE_URL}/challenges`);
  await expect(catalogResponse).toBeOK();
  const catalog = await catalogResponse.json() as { items: Array<{ id: string; code: string; currentRevisionId: string }> };
  const challenge = catalog.items.find((item) => item.code === code);
  expect(challenge, `challenge ${code} should be available`).toBeDefined();

  const instanceResponse = await page.request.post(`${API_BASE_URL}/arena/instances`, {
    data: { challengeId: challenge!.id, revisionId: challenge!.currentRevisionId },
  });
  await expect(instanceResponse).toBeOK();
  const instance = await instanceResponse.json() as { id: string };
  return { contentUrl: `${API_BASE_URL}/arena/instances/${instance.id}/content`, instanceId: instance.id };
}

test.describe('Dynamic arena same-origin form submissions', () => {
  test('review POST form works inside the protected challenge frame', async ({ page }) => {
    await login(page, 'student');

    const reviewChallenge = await startChallenge(page, '011');
    try {
      const proxyResponsePromise = page.waitForResponse((response) =>
        response.url() === `${API_BASE_URL}/arena/instances/${reviewChallenge.instanceId}/proxy/` &&
        response.request().method() === 'GET',
      );
      const wrapperResponse = await page.goto(reviewChallenge.contentUrl);
      expect(wrapperResponse).not.toBeNull();
      expect(wrapperResponse!.headers()['referrer-policy']).toBe('same-origin');
      expect(wrapperResponse!.headers()['content-security-policy']).toContain("frame-src 'self'");
      const proxyResponse = await proxyResponsePromise;
      expect(proxyResponse.headers()['referrer-policy']).toBe('same-origin');
      expect(proxyResponse.headers()['content-security-policy']).toContain("form-action 'self'");
      const frame = page.frameLocator('iframe[title="题目环境"]');
      const submitted = page.waitForResponse(response =>
        response.url().includes(`/arena/instances/${reviewChallenge.instanceId}/proxy/`) &&
        response.request().method() === 'POST');
      // The current catalog no longer has a login form. Submit an empty
      // same-origin form to the landing page to verify the browser policy.
      await frame.locator('body').evaluate((body) => {
        const form = body.ownerDocument.createElement('form');
        form.method = 'POST';
        form.action = './';
        body.appendChild(form);
        form.requestSubmit();
      });
      expect((await submitted).status()).toBe(200);
    } finally {
      await page.request.delete(`${API_BASE_URL}/arena/instances/${reviewChallenge.instanceId}`);
    }
  });
});
