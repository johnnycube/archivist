import { readdirSync, readFileSync } from 'node:fs';
import { afterEach, describe, expect, it, vi } from 'vitest';
import settings from '../../project.inlang/settings.json';
import {
  calendarCaps,
  calendarName,
  formatDate,
  formatDateTime,
  formatNumber,
  formatShortNumber,
  formatTime,
  readLocale,
  regionFor
} from './i18n.js';

// The runtime as it would be with a second language; the real one knows only
// English, and every choice would come out the same.
let shown = 'en';
vi.mock('#lib/paraglide/runtime.js', () => {
  const toLocale = (v) => ['en', 'de'].find((l) => l === String(v).toLowerCase());
  return {
    baseLocale: 'en',
    localStorageKey: 'archivist.locale',
    getLocale: () => shown,
    toLocale,
    extractLocaleFromNavigator: () =>
      navigator.languages.map((l) => toLocale(l.split('-')[0])).find(Boolean)
  };
});

const setItem = vi.fn();
function browser(chosen, languages) {
  vi.stubGlobal('localStorage', { getItem: () => chosen, setItem });
  vi.stubGlobal('navigator', { languages });
}
afterEach(() => {
  vi.unstubAllGlobals();
  shown = 'en';
});

describe('readLocale', () => {
  it('takes the choice before the language of the browser', () => {
    browser('en', ['de-DE']);
    expect(readLocale()).toBe('en');
    browser('de', ['en-US']);
    expect(readLocale()).toBe('de');
  });
  it('takes the language of the browser before English, and does not store it', () => {
    browser(null, ['fr-FR', 'de-AT', 'en-US']);
    expect(readLocale()).toBe('de');
    expect(setItem).not.toHaveBeenCalled();
  });
  it('passes over a choice that is no language there is', () => {
    browser('<b>', ['de-DE']);
    expect(readLocale()).toBe('de');
  });
  it('is English when nothing fits', () => {
    browser(null, ['fr-FR']);
    expect(readLocale()).toBe('en');
  });
  it('works where storage is blocked', () => {
    browser(null, ['de-DE']);
    vi.stubGlobal('localStorage', {
      getItem() {
        throw new Error('blocked');
      }
    });
    expect(readLocale()).toBe('de');
  });
});

describe('regionFor', () => {
  it('leaves the format of English to the browser', () => {
    expect(regionFor('en', ['en-US', 'en'])).toBeUndefined();
    expect(regionFor('en', ['de-DE', 'en-US'])).toBeUndefined();
  });
  it("takes the browser's variant of another language, else the language", () => {
    expect(regionFor('de', ['en-US', 'de-AT', 'de-DE'])).toBe('de-AT');
    expect(regionFor('de', ['en-US'])).toBe('de');
    expect(regionFor('de')).toBe('de');
  });
  it('does not take another region for the one of the language', () => {
    expect(regionFor('pt-BR', ['pt-PT', 'pt', 'pt-BR'])).toBe('pt-BR');
    expect(regionFor('zh-Hant', ['zh-CN', 'zh-Hant-TW'])).toBe('zh-Hant-TW');
  });
  it('passes over a tag that Intl would throw at', () => {
    expect(regionFor('de', ['de_DE', 'de-DE@euro', 'de-CH'])).toBe('de-CH');
  });
});

describe('formats', () => {
  const at = new Date(2026, 11, 31, 21, 5);
  it('follow the region of the language shown', () => {
    shown = 'de';
    browser(null, ['de-DE']);
    expect(formatNumber(1234567)).toBe('1.234.567');
    expect(formatDate(at)).toBe('31.12.2026');
    expect(formatTime(at.toISOString())).toBe('21:05');
    expect(formatDateTime(at)).toBe('31.12.2026, 21:05:00');
    expect(formatDateTime(at, { month: 'long' })).toBe('Dezember');
  });
  it('name months and shorten numbers in the language shown, not the browser’s', () => {
    browser(null, ['de-DE']);
    expect(calendarName(at, { month: 'long', year: 'numeric' })).toBe('December 2026');
    expect(calendarCaps(at, { month: 'short', year: '2-digit' })).toBe('DEC 26');
    expect([950, 1234, 12345, 1234567].map(formatShortNumber)).toEqual([
      '950',
      '1.2K',
      '12K',
      '1.2M'
    ]);
    shown = 'de';
    browser(null, ['de-AT']);
    expect(calendarName(new Date(2026, 0, 5), { month: 'long' })).toBe('Jänner');
    expect(formatShortNumber(1234567)).toMatch(/^1,2\sMio\.$/);
  });
  it('are those of the browser in English', () => {
    browser(null, ['de-DE']);
    expect(formatNumber(1234567)).toBe((1234567).toLocaleString());
    expect(formatDate(at)).toBe(at.toLocaleDateString());
  });
});

// The build falls back to English without a word when a translation is missing.
describe('messages', () => {
  const read = (l) => JSON.parse(readFileSync(`messages/${l}.json`, 'utf8'));
  const names = (o) => Object.keys(o).filter((k) => k !== '$schema');
  const placeholders = (v) => [...new Set(JSON.stringify(v).match(/\{\w+\}/g) || [])].sort().join();
  // The plural forms a message lacks in a language: without one, the page shows
  // the name of the message.
  const missingForms = (l, message) =>
    [message].flat().flatMap(({ declarations = [], match = {} }) =>
      declarations
        .map((d) => /^local (\w+) = \w+: plural( type=ordinal)?/.exec(d))
        .filter(Boolean)
        .flatMap(([, name, ordinal]) =>
          new Intl.PluralRules(l, { type: ordinal ? 'ordinal' : 'cardinal' })
            .resolvedOptions()
            .pluralCategories.map((c) => `${name}=${c}`)
        )
        .filter((f) => !Object.keys(match).some((k) => k.split(/,\s*/).includes(f)))
    );
  const en = read(settings.baseLocale);

  it('knows which plural forms a language has', () => {
    const plural = (...forms) => [
      {
        declarations: ['input n', 'local form = n: plural'],
        selectors: ['form'],
        match: Object.fromEntries(forms.map((f) => [`form=${f}`, 'x']))
      }
    ];
    expect(missingForms('en', plural('one', 'other'))).toEqual([]);
    expect(missingForms('de', plural('one', 'few'))).toEqual(['form=other']);
    expect(missingForms('pl', plural('one', 'other'))).toEqual(['form=few', 'form=many']);
    expect(missingForms('en', 'plain')).toEqual([]);
  });

  it('has one file per language', () => {
    expect(readdirSync('messages').sort()).toEqual(settings.locales.map((l) => `${l}.json`).sort());
  });
  it.each(settings.locales)('%s has every text, with its placeholders, in order', (l) => {
    const own = read(l);
    expect(names(own)).toEqual(names(en).sort());
    for (const k of names(en)) {
      expect([k, placeholders(own[k])]).toEqual([k, placeholders(en[k])]);
      expect([k, missingForms(l, own[k])]).toEqual([k, []]);
    }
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
