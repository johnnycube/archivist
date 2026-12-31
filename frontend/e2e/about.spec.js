// The version: in the footer and on the About page, for who is logged in.
import { test, expect } from '@playwright/test';
import { expectAccessible } from './helpers.js';

test('the footer names the version and leads to the About page', async ({ page }) => {
  await page.goto('/account');
  const footer = page.getByRole('contentinfo');
  await expect(footer).toContainText('Version dev');
  await footer.getByRole('link', { name: 'About' }).click();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('About Archivist');
  const build = page.locator('dl');
  await expect(build).toContainText('dev');
  await expect(build).toContainText('Go version');
  await expect(build).toContainText('Platform');
});

test('says so when the version cannot be loaded', async ({ page }) => {
  await page.route('**/api/about', (r) => r.fulfill({ status: 500, json: { error: 'broken' } }));
  await page.goto('/about');
  await expect(page.getByRole('alert')).toContainText('broken');
  await expect(page.getByRole('contentinfo')).not.toContainText('Version');
});

test.describe('without a session', () => {
  test.use({ storageState: { cookies: [], origins: [] } });

  test('no version is shown or asked for', async ({ page }) => {
    const asked = [];
    page.on('request', (r) => r.url().endsWith('/api/about') && asked.push(r.url()));
    await page.goto('/about');
    await expect(page.getByText('to see which version runs here')).toBeVisible();
    await expect(page.getByRole('contentinfo')).not.toContainText('Version');
    await expectAccessible(page);
    expect(asked).toEqual([]);
    expect((await page.request.get('/api/about')).status()).toBe(401);
  });
});
