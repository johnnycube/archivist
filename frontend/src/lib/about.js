// Which build of Archivist this is, for the footer and the About page. The
// server tells only who is logged in, so Header.svelte, which is shown exactly
// then, asks for it.
import { writable } from 'svelte/store';
import { api } from '#lib/api.js';

export const REPOSITORY = 'https://github.com/johnnycube/archivist';
export const DOCS = 'https://archivist.johanneskueber.com/docs/';

// {info, error}: info as api.about() answers it, null until it is known.
export const build = writable({ info: null, error: '' });

let asked;

// Asks once per page load; after a failure the next call asks again.
export function loadBuild() {
  asked ??= api.about().then(
    (info) => build.set({ info, error: '' }),
    (e) => {
      asked = undefined;
      build.set({ info: null, error: e.message });
    }
  );
  return asked;
}

// commitUrl(commit) is the commit's page, '' for what is not a full hash.
export function commitUrl(commit) {
  return /^[0-9a-f]{40}$/.test(commit || '') ? `${REPOSITORY}/commit/${commit}` : '';
}

// shortVersion(version) shortens a version that is or ends in a commit hash,
// as the images between releases have, for the footer.
export function shortVersion(version) {
  return String(version || '').replace(/[0-9a-f]{40}/, (hash) => hash.slice(0, 12));
}
