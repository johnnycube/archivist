import AxeBuilder from '@axe-core/playwright';
import { expect } from '@playwright/test';

// What the pages are held to: WCAG 2.2 AA and axe's best practices.
const TAGS = ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa', 'best-practice'];

/** Fails with the rules and the first elements that break them. */
export async function expectAccessible(page) {
  const { violations } = await new AxeBuilder({ page }).withTags(TAGS).analyze();
  const found = violations.map(
    (v) =>
      `${v.id} (${v.impact}): ${v.help}\n    ${v.nodes
        .slice(0, 3)
        .map((n) => n.target.join(' '))
        .join('\n    ')}`
  );
  expect(found, found.join('\n')).toEqual([]);
}

/** The timeline with single events, not clusters: the first cards are events. */
export async function ungrouped(page) {
  await page.goto('/');
  await expect(page.locator('.ev, .cl').first()).toBeVisible();
  const group = page.getByLabel('Group repetitive events');
  if (await group.isChecked()) await group.uncheck();
  await expect(page.locator('.cl[data-eid]')).toHaveCount(0);
  await expect(page.locator('.ev').first()).toBeVisible();
}

export const dialog = (page) => page.locator('dialog[open]');
