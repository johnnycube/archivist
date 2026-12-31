// What a session's client label (the browser's User-Agent at login) says in
// words a person recognises: "Firefox on Linux". The label is the client's own
// text, so this is a hint for the account's owner and nothing else; the page
// renders it as text.

import { m } from '#lib/paraglide/messages.js';

// Order matters: Edge and Opera also say "Chrome", Chrome also says "Safari".
const BROWSERS = [
  [/\bEdg(?:e|A|iOS)?\//, 'Edge'],
  [/\bOPR\/|\bOpera\b/, 'Opera'],
  [/\bFirefox\/|\bFxiOS\//, 'Firefox'],
  [/\bChrom(?:e|ium)\/|\bCriOS\//, 'Chrome'],
  [/\bSafari\//, 'Safari'],
  [/^curl\//, 'curl']
];

// Android says "Linux" too, an iPad on desktop mode says "Macintosh".
const SYSTEMS = [
  [/\bAndroid\b/, 'Android'],
  [/\biPhone\b|\biPad\b|\biPod\b/, 'iOS'],
  [/\bWindows\b/, 'Windows'],
  [/\bMac OS X\b|\bMacintosh\b/, 'macOS'],
  [/\bCrOS\b/, 'ChromeOS'],
  [/\bLinux\b|\bX11\b/, 'Linux']
];

const first = (table, ua) => {
  const hit = table.find(([re]) => re.test(ua));
  return hit ? hit[1] : '';
};

export function describeClient(ua) {
  const s = typeof ua === 'string' ? ua.trim() : '';
  if (!s) return m.client_unknown();
  const browser = first(BROWSERS, s);
  const system = first(SYSTEMS, s);
  if (browser && system) return m.client_on({ browser, system });
  if (browser || system) return browser || system;
  // Not a browser we know: its own name, shortened.
  return s.length > 40 ? s.slice(0, 40) + '…' : s;
}
