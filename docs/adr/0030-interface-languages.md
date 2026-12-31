# The interface's texts are messages compiled by Paraglide

- Status: accepted
- Date: 2026-12-31

## Context

The interface is in English, with its texts in the components. More languages
are wanted later, and moving the texts gets harder with every view. The
frontend is a static single-page app inside the Go binary: nothing renders on a
server, the content security policy forbids `eval`, a build must work without a
network and give the same bytes each time, and nothing may be loaded from
elsewhere.

## Decision

English stays the only language for now, but texts live in
`frontend/messages/<locale>.json` and are compiled by Paraglide
(`@inlang/paraglide-js`), which the Svelte CLI offers for this.

- **Compiled, not looked up.** Each message is a function. Unused messages are
  dropped, no parser is shipped, and the output has no `eval`.
- **The plugin comes from `node_modules`.** Paraglide's examples load it from a CDN
  during the build. Here `settings.json` names the installed, pinned package.
- **The language is not in the address.** Links and bookmarks mean the same for
  everyone. A choice kept in the browser wins, then the browser's language,
  then English. `readLocale` replaces Paraglide's own lookup, which stores what
  it finds on the first visit as if it had been chosen.
- **Formats follow the region, not only the language.** `lib/i18n.js` uses the
  browser's variant of the interface language. In English it leaves the format to
  the browser, as before: many who see English have another language.
- **A ratchet moves the old texts.** A lint rule refuses new text in the markup;
  what was there is frozen in `eslint-suppressions.json`.

## Alternatives

- `svelte-i18n`: no release since 2024, and it ships the ICU parser.
- `typesafe-i18n`: much less active, and its own message format.
- `i18next`: made for lookups at run time; the most code in the browser.
- A small module of our own: plurals and tooling for translators would be ours to
  maintain.

## Consequences

- About 60 packages more for the build. What is shipped is the compiled texts and
  a small runtime.
- The hash that makes the build reproducible covers `messages/` and the settings.
- Changing the language loads the page again.
- What the server and the importers write stays English (`docs/i18n.md`).
