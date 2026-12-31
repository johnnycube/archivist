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

// importReddit puts the fixture in under a label and waits for it; it returns
// the import's row of the table.
async function importReddit(page, label) {
  await page.goto('/import');
  await page.getByLabel('Source').selectOption('reddit');
  await page.getByLabel('Connection label').fill(label);
  await page.getByLabel(/Archive/).setInputFiles(redditExport());
  await page.getByRole('button', { name: 'Import', exact: true }).click();
  const row = page.locator('tbody tr', { hasText: label });
  await expect(row.locator('.badge')).toHaveText('done', { timeout: 20_000 });
  return row;
}

test('import a Reddit export and find its events', async ({ page }) => {
  const label = 'e2e-' + Date.now().toString(36);
  const row = await importReddit(page, label);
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

test('a connection is renamed, and its import with it', async ({ page }) => {
  const label = 'e2e-old-' + Date.now().toString(36);
  const renamed = label.replace('old', 'new');
  await importReddit(page, label);
  const before = (await (await page.request.get('/api/connections')).json()).connections.find(
    (c) => c.label === label
  );

  const rename = page.getByRole('button', { name: 'Rename Reddit / ' + label });
  await rename.click();
  const field = page.getByLabel('New label of Reddit / ' + label);
  await expect(field).toBeFocused();
  await expect(field).toHaveValue(label);
  // The label of the demo's Reddit connection is taken; nothing is sent.
  const sent = [];
  page.on('request', (r) => r.url().endsWith('/rename') && sent.push(r.url()));
  await field.fill('demo');
  await expect(page.getByRole('alert')).toHaveText(/Another connection of this source/);
  await expect(page.getByRole('button', { name: 'Save' })).toBeDisabled();
  await page.keyboard.press('Enter');
  expect(sent).toEqual([]);

  await field.fill('  ' + renamed + ' ');
  await page.keyboard.press('Enter');
  const again = page.getByRole('button', { name: 'Rename Reddit / ' + renamed });
  await expect(again).toBeFocused();
  expect(sent.length).toBe(1);
  await expect(page.locator('tbody tr', { hasText: renamed })).toHaveCount(1);
  await expect(page.locator('tbody tr', { hasText: label })).toHaveCount(0);

  // The same connection, with its events, under the new name.
  const after = (await (await page.request.get('/api/connections')).json()).connections;
  expect(after.find((c) => c.id === before.id)).toMatchObject({
    label: renamed,
    events: before.events
  });
  expect(after.find((c) => c.label === label)).toBeUndefined();

  // Escape leaves the label alone and gives the focus back.
  await again.click();
  await page.getByLabel('New label of Reddit / ' + renamed).fill('something else');
  await page.keyboard.press('Escape');
  await expect(again).toBeFocused();
  expect(sent.length).toBe(1);
});
