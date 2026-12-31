// Every view passes the axe audit (helpers.js says against what).
import { test, expect } from '@playwright/test';
import { expectAccessible, ungrouped, dialog } from './helpers.js';

test.describe('without a session', () => {
  test.use({ storageState: { cookies: [], origins: [] } });

  test('login', async ({ page }) => {
    await page.goto('/');
    await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
    await expectAccessible(page);
  });

  test('reset password', async ({ page }) => {
    await page.goto('/reset-password#token=none');
    await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
    await expectAccessible(page);
  });

  test('says which language it is in, also to a browser with one there is not', async ({
    browser
  }) => {
    const context = await browser.newContext({ locale: 'tlh' });
    const page = await context.newPage();
    await page.goto('/reset-password');
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('New password');
    await expect(page.locator('html')).toHaveAttribute('lang', 'en');
    await expect(page.locator('html')).toHaveAttribute('dir', 'ltr');
    // Nobody chose it, so a language added later still reaches this browser.
    expect(await page.evaluate(() => localStorage.getItem('archivist.locale'))).toBeNull();
    await context.close();
  });
});

test('timeline, grouped, with a cluster open', async ({ page }) => {
  await page.goto('/');
  await expect(page.locator('.ev, .cl').first()).toBeVisible();
  await expectAccessible(page);
  const header = page.locator('.cl .hd').first();
  await header.click();
  await expect(header).toHaveAttribute('aria-expanded', 'true');
  await expect(page.locator('.cl .kids .ev').first()).toBeVisible();
  await expectAccessible(page);
});

test('timeline, ungrouped, and the event dialog', async ({ page }) => {
  await ungrouped(page);
  await expectAccessible(page);
  await page.locator('.ev .open').first().click();
  await expect(dialog(page)).toBeVisible();
  await expectAccessible(page);
});

for (const [name, path, ready] of [
  ['import', '/import', 'Import an export'],
  ['account', '/account', 'Signed in as'],
  ['export guides', '/help/exports', 'How to get your data'],
  ['about', '/about', 'About Archivist']
]) {
  test(name, async ({ page }) => {
    await page.goto(path);
    await expect(page.getByRole('heading', { name: ready })).toBeVisible();
    await expect(page.getByRole('heading', { level: 1 })).toHaveCount(1);
    await expectAccessible(page);
  });
}

test('import, a connection being renamed', async ({ page }) => {
  await page.goto('/import');
  await page
    .getByRole('button', { name: /^Rename / })
    .first()
    .click();
  const field = page.getByLabel(/^New label of /);
  await expect(field).toBeFocused();
  await expectAccessible(page);
  // With its complaint shown, too.
  await field.fill(' ');
  await expect(page.getByRole('alert')).toHaveText(/empty/);
  await expectAccessible(page);
});
