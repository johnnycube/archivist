import { readdirSync, readFileSync } from 'node:fs';
import { afterEach, describe, expect, it, vi } from 'vitest';
import settings from '../../project.inlang/settings.json';
import {
  formatDate,
  formatDateTime,
  formatNumber,
  formatTime,
  readLocale,
  regionFor
} from './i18n.js';

describe('readLocale', () => {
  afterEach(() => vi.unstubAllGlobals());
  const browser = (getItem, languages = ['tlh']) => {
    const setItem = vi.fn();
    vi.stubGlobal('localStorage', { getItem, setItem });
    vi.stubGlobal('navigator', { languages });
    return setItem;
  };

  it('falls back to English and does not store that as a choice', () => {
    const setItem = browser(() => null);
    expect(readLocale()).toBe('en');
    expect(setItem).not.toHaveBeenCalled();
  });
  it('takes a choice only when it is a language there is', () => {
    browser(() => 'EN');
    expect(readLocale()).toBe('en');
    browser(() => '<b>', []);
    expect(readLocale()).toBe('en');
  });
  it('works where storage is blocked', () => {
    browser(() => {
      throw new Error('blocked');
    });
    expect(readLocale()).toBe('en');
  });
});

describe('regionFor', () => {
  it('takes the variant of the language that the browser prefers', () => {
    expect(regionFor('en', ['en-GB', 'en-US', 'de-DE'])).toBe('en-GB');
    expect(regionFor('de', ['en-US', 'de-AT'])).toBe('de-AT');
  });
  it('leaves the format to the browser when English is only the fallback', () => {
    expect(regionFor('en', ['de-DE', 'de', 'en-US', 'en'])).toBeUndefined();
    expect(regionFor('en')).toBeUndefined();
  });
  it('formats in the language that was chosen when the browser has no variant', () => {
    expect(regionFor('de', ['en-US'])).toBe('de');
  });
});

describe('regionFor with a tag that is none', () => {
  it('does not hand it to Intl', () => {
    expect(regionFor('en', ['en-US@posix'])).toBeUndefined();
    expect(regionFor('de', ['de_DE', 'de-CH'])).toBe('de-CH');
    expect(regionFor('de', ['de-DE@euro'])).toBe('de');
  });
});

describe('formats', () => {
  const at = new Date(2026, 11, 31, 9, 5);
  it('writes what Intl writes', () => {
    expect(formatNumber(1234)).toBe(
      (1234).toLocaleString(regionFor('en', globalThis.navigator?.languages))
    );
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
  const src = readdirSync('src', { recursive: true })
    .filter((f) => /\.(svelte|js)$/.test(f) && !f.includes('paraglide') && !f.includes('.test.'))
    .map((f) => readFileSync(`src/${f}`, 'utf8'))
    .join('\n');
  const used = [...new Set([...src.matchAll(/\bm\.(\w+)\(/g)].map((x) => x[1]))].sort();
  // The build only warns about a text that does not exist, and the page breaks.
  it('has every text that is used, and none that is not', () => {
    expect(used).toEqual(names(en).sort());
  });
});
