// Which build of Archivist this is, for the footer and the About page. The
// server tells only who is logged in, so Header.svelte, which is shown exactly
// then, asks for it.
import { writable } from 'svelte/store';
import { api, onSignedOut } from '#lib/api.js';

export const REPOSITORY = 'https://github.com/johnnycube/archivist';
export const DOCS = 'https://archivist.johanneskueber.com/docs/';

// {info, error}: info as api.about() answers it, null until it is known.
const UNKNOWN = { info: null, error: '' };
export const build = writable(UNKNOWN);

let asked = null;

// Asks once per login; after a failure the next call asks again.
export function loadBuild() {
  if (asked) return asked;
  const mine = api.about().then(
    (info) => answer({ info, error: '' }),
    (e) => {
      if (answer({ info: null, error: e.message })) asked = null;
    }
  );
  // An answer that comes after a logout is not shown.
  const answer = (b) => asked === mine && (build.set(b), true);
  asked = mine;
  return mine;
}

onSignedOut(() => {
  asked = null;
  build.set(UNKNOWN);
});

// commitUrl(commit) is the commit's page, '' for what is not a full hash.
export function commitUrl(commit) {
  return /^[0-9a-f]{40}$/.test(commit || '') ? `${REPOSITORY}/commit/${commit}` : '';
}
