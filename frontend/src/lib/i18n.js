// Numbers and dates as the reader writes them. Everything shown goes through
// here, so that they follow the language of the interface (docs/i18n.md).
import { baseLocale, getLocale } from '#lib/paraglide/runtime.js';

// regionFor(locale, languages) is the locale to format with: the browser's own
// variant of the interface language (en-GB writes dates otherwise than en-US),
// else the language itself. While the interface falls back to English for a
// reader of another language, undefined: their browser's own format, since
// 12/31 would be read wrong.
export function regionFor(locale, languages = []) {
  const same = languages.find((l) => l.toLowerCase().split('-')[0] === locale.split('-')[0]);
  if (same) return same;
  return locale === baseLocale ? undefined : locale;
}

const region = () => regionFor(getLocale(), globalThis.navigator?.languages);

export const formatNumber = (n) => n.toLocaleString(region());

// The options are those of Intl.DateTimeFormat; none = date and time.
export const formatDateTime = (d, options) => new Date(d).toLocaleString(region(), options);
export const formatDate = (d) => new Date(d).toLocaleDateString(region());
export const formatTime = (d) =>
  new Date(d).toLocaleTimeString(region(), { hour: '2-digit', minute: '2-digit' });
