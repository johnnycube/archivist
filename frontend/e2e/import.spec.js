// An export goes in through the form and its events show on the timeline.
import { execFileSync } from 'node:child_process';
import { mkdirSync, readdirSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { test, expect } from '@playwright/test';

// The Reddit fixture of the provider's own tests, zipped as an export is
// (with the zip program; the tests run in frontend/).
function redditExport() {
  const from = resolve('..', 'providers', 'reddit', 'testdata');
  const dir = resolve('test-results', 'exports');
  mkdirSync(dir, { recursive: true });
  const out = join(dir, `reddit-${Date.now()}.zip`);
  const files = readdirSync(from).filter((f) => f.endsWith('.csv'));
  execFileSync('zip', ['-q', '-j', out, ...files.map((f) => join(from, f))]);
  return out;
}

test('import a Reddit export and find its events', async ({ page }) => {
  const label = 'e2e-' + Date.now().toString(36);
  await page.goto('/import');
  await page.getByLabel('Source').selectOption('reddit');
  await page.getByLabel('Connection label').fill(label);
  await page.getByLabel(/Archive/).setInputFiles(redditExport());
  await page.getByRole('button', { name: 'Import', exact: true }).click();

  const row = page.locator('tbody tr', { hasText: label });
  await expect(row.locator('.badge')).toHaveText('done', { timeout: 20_000 });
  await expect(row).toContainText(/[1-9]\d* new/);

  await page.goto('/');
  const connection = page.getByRole('button', { name: new RegExp(label) });
  await connection.click();
  await expect(connection).toHaveAttribute('aria-pressed', 'true');
  await expect(page).toHaveURL(/[?&]connection=/);
  // Only this import is left, and a post of the fixture is among it.
  const group = page.getByLabel('Group repetitive events');
  if (await group.isChecked()) await group.uncheck();
  await expect(page.locator('.ev .title', { hasText: 'Why I moved to Rust' })).toHaveCount(1);
  const sources = await page.locator('.ev .src').allInnerTexts();
  expect(sources.length).toBeGreaterThan(3);
  expect(sources.filter((x) => x !== 'Reddit')).toEqual([]);
  const labels = await page.request.get('/api/connections');
  const mine = (await labels.json()).connections.find((c) => c.label === label);
  expect(page.url()).toContain('connection=' + mine.id);
  expect(sources.length).toBe(mine.events);
});
