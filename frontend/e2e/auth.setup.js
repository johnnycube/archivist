// Logs in once as the demo user and keeps the session for the other tests:
// the server allows ten logins a minute from one address.
import { test as setup, expect } from '@playwright/test';

setup('log in as the demo user', async ({ page }) => {
  await page.goto('/');
  await page.getByLabel('Email').fill('demo');
  await page.getByLabel('Password', { exact: true }).fill('demo');
  await page.getByRole('button', { name: 'Log in', exact: true }).click();
  await expect(page.locator('.ev').first()).toBeVisible();
  await page.context().storageState({ path: 'test-results/.auth/demo.json' });
});
