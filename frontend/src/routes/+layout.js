// Pure client-side SPA: no SSR, served as static assets by the Go server.
export const ssr = false;
export const prerender = false;

import { readLocale } from '#lib/i18n.js';
import { getLocale, getTextDirection, overwriteGetLocale } from '#lib/paraglide/runtime.js';

// Before anything is rendered. setLocale loads the page again, so once is enough.
let locale;
overwriteGetLocale(() => (locale ??= readLocale()));

// app.html is one file for all languages; screen readers and hyphenation go by
// what is set here.
export function load() {
  document.documentElement.lang = getLocale();
  document.documentElement.dir = getTextDirection();
}
