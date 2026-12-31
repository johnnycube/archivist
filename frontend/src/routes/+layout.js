// Pure client-side SPA: no SSR, served as static assets by the Go server.
export const ssr = false;
export const prerender = false;

import { getLocale, getTextDirection } from '#lib/paraglide/runtime.js';

// app.html is one file for all languages; screen readers and hyphenation go by
// what is set here.
export function load() {
  document.documentElement.lang = getLocale();
  document.documentElement.dir = getTextDirection();
}
