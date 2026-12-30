// The timeline and the event dialog, by keyboard and by mouse.
import { test, expect } from '@playwright/test';
import { ungrouped, dialog } from './helpers.js';

test.beforeEach(async ({ page }) => {
  await ungrouped(page);
});

test('Enter on a card opens its event; Escape closes and the focus returns', async ({ page }) => {
  const card = page.locator('.ev .open').first();
  const title = (await card.innerText()).trim();
  await card.focus();
  await page.keyboard.press('Enter');
  await expect(dialog(page)).toBeVisible();
  await expect(dialog(page).getByRole('heading', { level: 2 })).toHaveText(title);
  // It starts at the title, not at the favourite toggle: more Enters change nothing.
  await expect(page.locator('#ev-title')).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(dialog(page).getByRole('button', { name: /Favourite/ })).toHaveAttribute(
    'aria-pressed',
    'false'
  );
  // Tab stays inside the dialog.
  for (let i = 0; i < 25; i++) {
    await page.keyboard.press('Tab');
    expect(await page.evaluate(() => !document.activeElement.closest('.ev'))).toBe(true);
  }
  await page.keyboard.press('Escape');
  await expect(dialog(page)).toHaveCount(0);
  await expect(card).toBeFocused();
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
  const title = (await selected.locator('.open').innerText()).trim();
  await page.keyboard.press('o');
  await expect(dialog(page).getByRole('heading', { level: 2 })).toHaveText(title || '(no title)');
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
  await dialog(page).getByRole('button', { name: 'Save the note' }).click();
});
