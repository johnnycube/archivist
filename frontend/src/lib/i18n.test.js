import { readdirSync, readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import settings from '../../project.inlang/settings.json';
import { formatDate, formatDateTime, formatNumber, formatTime, regionFor } from './i18n.js';

describe('regionFor', () => {
  it('takes the variant of the language that the browser prefers', () => {
    expect(regionFor('en', ['de-DE', 'en-GB', 'en-US'])).toBe('en-GB');
    expect(regionFor('de', ['en-US', 'de-AT'])).toBe('de-AT');
  });
  it('leaves the format to the browser when English is only the fallback', () => {
    expect(regionFor('en', ['de-DE'])).toBeUndefined();
    expect(regionFor('en')).toBeUndefined();
  });
  it('formats in the language that was chosen when the browser has no variant', () => {
    expect(regionFor('de', ['en-US'])).toBe('de');
  });
});

describe('formats', () => {
  const at = new Date(2026, 11, 31, 9, 5);
  it('writes what Intl writes', () => {
    expect(formatNumber(1234)).toBe((1234).toLocaleString(regionFor('en', navigator.languages)));
    expect(formatDate(at)).toContain('2026');
    expect(formatTime(at)).toMatch(/9.05/);
    expect(formatDateTime(at.toISOString(), { year: 'numeric' })).toBe('2026');
  });
});

// The build falls back to English without a word when a translation is missing.
describe('messages', () => {
  const read = (l) => JSON.parse(readFileSync(`messages/${l}.json`, 'utf8'));
  const names = (o) => Object.keys(o).filter((k) => k !== '$schema');
  const placeholders = (v) => [...new Set(JSON.stringify(v).match(/\{\w+\}/g) || [])].sort().join();
  const en = read(settings.baseLocale);

  it('has one file per language', () => {
    expect(readdirSync('messages').sort()).toEqual(settings.locales.map((l) => `${l}.json`).sort());
  });
  it.each(settings.locales)('%s has every text, with its placeholders, in order', (l) => {
    const own = read(l);
    expect(names(own)).toEqual(names(en).sort());
    for (const k of names(en)) expect([k, placeholders(own[k])]).toEqual([k, placeholders(en[k])]);
  });
  it('has no text that nothing uses', () => {
    const src = readdirSync('src', { recursive: true })
      .filter((f) => /\.(svelte|js)$/.test(f) && !f.includes('paraglide') && !f.includes('.test.'))
      .map((f) => readFileSync(`src/${f}`, 'utf8'))
      .join('\n');
    expect(names(en).filter((k) => !new RegExp(`\\bm\\.${k}\\(`).test(src))).toEqual([]);
  });
});
