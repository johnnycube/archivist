// Numbers and dates as the reader writes them. Everything shown goes through
// here, so that they follow the language of the interface (docs/i18n.md).
import {
  baseLocale,
  extractLocaleFromNavigator,
  getLocale,
  localStorageKey,
  toLocale
} from '#lib/paraglide/runtime.js';

// readLocale() is the language of the interface: the one chosen in this
// browser, else the browser's, else English. It stores nothing. Paraglide's own
// getLocale would store what it found on the first visit, as if it had been
// chosen, and a language added later would never reach that browser.
export function readLocale() {
  let chosen;
  try {
    chosen = localStorage.getItem(localStorageKey);
  } catch {
    // Storage is blocked: nothing was chosen.
  }
  return toLocale(chosen) ?? extractLocaleFromNavigator() ?? baseLocale;
}

// regionFor(locale, languages) is the locale to format with: the browser's own
// variant of the interface language (en-GB writes dates otherwise than en-US),
// else the language itself. While the interface falls back to English for a
// reader whose first language is another one, undefined: their browser's own
// format, since 12/31 would be read wrong.
export function regionFor(locale, languages = []) {
  const fits = (l) => l.toLowerCase().split('-')[0] === locale.split('-')[0] && isTag(l);
  if (locale === baseLocale) return languages.slice(0, 1).find(fits);
  return languages.find(fits) ?? locale;
}

// Some systems give a browser a language that is no tag (en-US@posix), at which
// every Intl function throws.
function isTag(l) {
  try {
    return Intl.getCanonicalLocales(l).length === 1;
  } catch {
    return false;
  }
}

const region = () => regionFor(getLocale(), globalThis.navigator?.languages);

export const formatNumber = (n) => n.toLocaleString(region());

// The options are those of Intl.DateTimeFormat; none = date and time.
export const formatDateTime = (d, options) => new Date(d).toLocaleString(region(), options);
export const formatDate = (d) => new Date(d).toLocaleDateString(region());
export const formatTime = (d) =>
  new Date(d).toLocaleTimeString(region(), { hour: '2-digit', minute: '2-digit' });
