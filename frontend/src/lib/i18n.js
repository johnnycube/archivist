// The language of the interface, and numbers and dates to go with it. What does
// not go through here yet is listed in docs/i18n.md.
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

// regionFor(locale, languages) is the locale to format with. English is also
// what readers of other languages get as long as theirs is missing, and 12/31
// would be read wrong: undefined, the browser's own format. Another language is
// formatted as the browser's variant of it (de-AT), else as the language itself.
export function regionFor(locale, languages = []) {
  if (locale === baseLocale) return undefined;
  // A variant of pt-BR is not pt-PT.
  const isVariant = (l) => `${l}-`.toLowerCase().startsWith(`${locale}-`.toLowerCase());
  return languages.find((l) => isVariant(l) && isTag(l)) ?? locale;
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

// Names of months and weekdays, and short numbers with their words (12K), in
// the language of the interface: a page in English does not say "Dez" or "Mio.",
// whatever the browser formats dates with.
const words = () => region() ?? baseLocale;

// A formatter is slow to make, and the timeline names every day it shows.
const formatters = new Map();
export function calendarName(d, options) {
  const key = words() + JSON.stringify(options);
  if (!formatters.has(key)) formatters.set(key, new Intl.DateTimeFormat(words(), options));
  return formatters.get(key).format(new Date(d));
}
export const calendarCaps = (d, options) => calendarName(d, options).toLocaleUpperCase(words());
export const formatShortNumber = (n) => n.toLocaleString(words(), { notation: 'compact' });
