// The timeline and the event dialog, by keyboard and by mouse.
import { test, expect } from '@playwright/test';
import { ungrouped, dialog } from './helpers.js';

// The id an event has at its source: the dialog shows it, and unlike the
// title no two events share it.
async function externalId(page, id) {
  const res = await page.request.get(`/api/events/${id}`);
  return `"external_id": "${(await res.json()).external_id}"`;
}

test.beforeEach(async ({ page }) => {
  await ungrouped(page);
});

test('Enter on a card opens its event; Escape closes and the focus returns', async ({ page }) => {
  const first = page.locator('.ev').first();
  const card = first.locator('.open');
  const id = await first.getAttribute('data-eid');
  const changes = [];
  page.on('request', (r) => r.method() === 'POST' && changes.push(r.url()));
  await card.focus();
  await page.keyboard.press('Enter');
  await expect(dialog(page)).toBeVisible();
  await expect(dialog(page).locator('pre')).toContainText(await externalId(page, id));
  // It starts at the title, not at the favourite toggle: more Enters change nothing.
  await expect(page.locator('#ev-title')).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(dialog(page).getByRole('button', { name: /Favourite/ })).toHaveAttribute(
    'aria-pressed',
    'false'
  );
  // Tab stays inside the dialog (between two rounds the focus is in the
  // browser's own controls, which the page sees as its body).
  const where = [];
  for (let i = 0; i < 25; i++) {
    await page.keyboard.press('Tab');
    where.push(
      await page.evaluate(() => {
        const el = document.activeElement;
        if (el.closest('dialog[open]')) return 'dialog';
        return el === document.body ? 'body' : el.outerHTML.slice(0, 80);
      })
    );
  }
  expect(where.filter((w) => w !== 'dialog' && w !== 'body')).toEqual([]);
  expect(where.filter((w) => w === 'dialog').length).toBeGreaterThan(8);
  await page.keyboard.press('Escape');
  await expect(dialog(page)).toHaveCount(0);
  await expect(card).toBeFocused();
  expect(changes).toEqual([]);
  await expect(first.locator('.star')).toHaveCount(0);
});

test('a click on the card or on the backdrop', async ({ page }) => {
  await page.locator('.ev .body, .ev .meta').first().click();
  await expect(dialog(page)).toBeVisible();
  await page.mouse.click(5, 5);
  await expect(dialog(page)).toHaveCount(0);
});

test('j and k move the selection and the focus together; o opens it', async ({ page }) => {
  // The shortcuts are off while a form field has the focus (here: the checkbox).
  await page.evaluate(() => document.activeElement.blur());
  await page.keyboard.press('j');
  await page.keyboard.press('j');
  const selected = page.locator('.ev.selected');
  await expect(selected).toHaveCount(1);
  await expect(selected.locator('.open')).toBeFocused();
  const second = await selected.getAttribute('data-eid');
  await page.keyboard.press('k');
  await expect(page.locator('.ev.selected')).not.toHaveAttribute('data-eid', second);
  await page.keyboard.press('j');
  await expect(page.locator('.ev.selected')).toHaveAttribute('data-eid', second);
  await page.keyboard.press('o');
  await expect(dialog(page).locator('pre')).toContainText(await externalId(page, second));
});

test('a typed note is not discarded without asking', async ({ page }) => {
  await page.locator('.ev .open').first().click();
  await dialog(page).getByRole('textbox', { name: 'Your note' }).fill('not saved yet');
  let asked = 0;
  page.on('dialog', (d) => {
    asked++;
    d.dismiss();
  });
  await page.keyboard.press('Escape');
  await page.keyboard.press('Escape');
  await page.mouse.click(5, 5);
  expect(asked).toBe(3);
  await expect(dialog(page)).toBeVisible();
});

test('a star, a note and a tag stay; the tag filters the timeline', async ({ page }) => {
  const tag = 'e2e ' + Date.now().toString(36);
  const first = page.locator('.ev').first();
  const id = await first.getAttribute('data-eid');
  // Whatever an earlier, failed run left on the event goes first.
  const reset = await page.request.post(`/api/events/${id}/annotation`, {
    data: { favourite: false, note: '', tags: [] }
  });
  expect(reset.ok()).toBe(true);
  await page.reload();
  await first.locator('.open').click();
  await dialog(page)
    .getByRole('button', { name: /Favourite/ })
    .click();
  await expect(dialog(page).getByRole('button', { name: /Favourite/ })).toHaveAttribute(
    'aria-pressed',
    'true'
  );
  await dialog(page)
    .getByRole('textbox', { name: 'Your note' })
    .fill('a note from the browser test');
  await dialog(page).getByRole('button', { name: 'Save the note' }).click();
  await dialog(page)
    .locator('#ev-tag')
    .fill('  ' + tag.toUpperCase() + ' ');
  await dialog(page).getByRole('button', { name: 'Add', exact: true }).click();
  await expect(dialog(page).locator('.mytags .tag')).toContainText([tag]);
  await dialog(page).getByRole('button', { name: 'Close' }).click();

  await page.reload();
  const card = page.locator(`.ev[data-eid="${id}"]`);
  await expect(card.locator('.star')).toBeVisible();
  await expect(card.locator('.note')).toContainText('a note from the browser test');
  await expect(card.locator('.tags')).toContainText(tag);

  const facet = page.getByRole('button', { name: tag });
  await facet.click();
  await expect(facet).toHaveAttribute('aria-pressed', 'true');
  await expect(page).toHaveURL(/[?&]tag=/);
  await expect(page.locator('.ev')).toHaveCount(1);
  await expect(page.locator('.ev')).toHaveAttribute('data-eid', id);

  // Leave the event as it was found.
  await page.locator('.ev .open').click();
  await dialog(page)
    .getByRole('button', { name: /Favourite/ })
    .click();
  await dialog(page)
    .getByRole('button', { name: 'Remove the tag ' + tag })
    .click();
  await dialog(page).getByRole('textbox', { name: 'Your note' }).fill('');
  const saved = page.waitForResponse((r) => r.url().endsWith(`/api/events/${id}/annotation`));
  await dialog(page).getByRole('button', { name: 'Save the note' }).click();
  expect((await saved).ok()).toBe(true);
  // The list is empty by now (its tag filter matches nothing): ask the server.
  const left = await (await page.request.get(`/api/events/${id}`)).json();
  expect([left.favourite, left.note, left.tags]).toEqual([undefined, undefined, undefined]);
});
