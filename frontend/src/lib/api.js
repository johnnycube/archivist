// Thin API client. Same-origin in production (served by Go); proxied in dev.
import { m } from '#lib/paraglide/messages.js';

const ME = '/api/auth/me';

const signedOut = [];
// Calls fn whenever this page learns that nobody is logged in any more: what a
// module remembers of the server for a user has to go then.
export const onSignedOut = (fn) => signedOut.push(fn);

async function req(path, opts = {}) {
  const r = await fetch(path, { credentials: 'same-origin', ...opts });
  const data = await r.json().catch(() => ({}));
  if (!r.ok) {
    // Session expired or was revoked mid-use: reload to land on the login view.
    if (r.status === 401 && !path.startsWith('/api/auth/')) {
      window.location.reload();
    }
    if (r.status === 401 && path === ME) signedOut.forEach((fn) => fn());
    const err = new Error(data.error || `HTTP ${r.status}`);
    // A machine-readable reason, where the server gives one ("reauth_required").
    err.code = data.code || '';
    err.status = r.status;
    throw err;
  }
  return data;
}

const jsonPost = (path, body) =>
  req(path, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body)
  });

const b64url = (s) => btoa(s).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');

export const api = {
  // Timeline cursor positioned at the top of the undated tail (the events with
  // no date come after every dated one, ordered by id desc). Cursors are
  // "U|<id>" base64url-encoded (app.Cursor.Encode); the all-f id sorts above
  // every real one, so this admits every undated event. Used to list the
  // members of an undated cluster, which no from/to bound can reach.
  undatedCursor: b64url('U|ffffffff-ffff-ffff-ffff-ffffffffffff'),
  me: () => req(ME),
  // Identity providers to log in through: [{id, name}]; the login starts with a
  // full navigation to /api/auth/oidc/<id>/start.
  oidcProviders: () => req('/api/auth/oidc'),
  // What the login page offers: {signup: bool, providers: [{id, name}],
  // passkeys: bool, password_reset: bool}.
  authOptions: () => req('/api/auth/options'),
  // Starts linking provider `id` to the signed-in account, confirmed with the
  // account's password: answers {url}, the provider page to navigate to; it
  // returns to /account?linked=<id> or /account?link_error=<code>.
  linkProvider: (id, password) =>
    jsonPost('/api/auth/oidc/' + encodeURIComponent(id) + '/link', { password }),
  // The account's linked logins: {logins: [{provider, provider_name, subject,
  // email, linked_at}]}.
  logins: () => req('/api/auth/logins'),
  // Removes one linked login; every other session of the account ends.
  unlinkLogin: (provider, subject, password) =>
    jsonPost('/api/auth/logins/unlink', { provider, subject, password }),
  // What recently happened to the account, newest first: {activity: [{at,
  // action, detail, ip, client}]} (lib/activity.js puts it in words).
  activity: () => req('/api/auth/activity'),
  // The account's live sessions, most recently used first: {sessions: [{id,
  // client, created_at, last_seen_at, current}]}. client is the browser's
  // User-Agent at login (lib/client.js puts it in words).
  sessions: () => req('/api/auth/sessions'),
  // Ends one session of the account (404 when it is already gone).
  revokeSession: (id) => jsonPost('/api/auth/sessions/revoke', { id }),
  // Ends every session of the account but this one: {revoked: n}.
  revokeOtherSessions: () => jsonPost('/api/auth/sessions/revoke-others', {}),
  // The account's tags: {tags: [{tag, events}]}; a tag is what the timeline's
  // `tag` filter takes.
  tags: () => req('/api/tags'),
  // Changes what the user added to an event: change is {favourite}, {note},
  // {tags} (the whole set) or several, and what is left out stays as it is
  // on the server. Answers what the event has then: {favourite, note, tags,
  // updated_at?}.
  annotate: (id, change) =>
    jsonPost('/api/events/' + encodeURIComponent(id) + '/annotation', change),
  signup: (email, password) => jsonPost('/api/auth/signup', { email, password }),
  // Password reset by email. The request is answered the same whether or
  // not an account has the address; the link in the mail carries `token`.
  // A link that does not work any more is err.code "reset_expired".
  requestPasswordReset: (email) => jsonPost('/api/auth/password-reset/request', { email }),
  resetPassword: (token, password) => jsonPost('/api/auth/password-reset', { token, password }),
  // code is the second factor of an account that has one: without it such
  // an account answers 401 with err.code "second_factor_required", and
  // "second_factor_invalid" for a wrong one.
  login: (email, password, code) =>
    jsonPost('/api/auth/login', code ? { email, password, code } : { email, password }),
  // Two-factor login of the account: {available, enabled, enabled_at,
  // recovery_codes} (recovery_codes = how many are unused).
  // Passkeys. A ceremony is two requests: the first answers {ceremony,
  // options}, the second sends the browser's answer back with `ceremony`.
  passkeyLoginOptions: () => jsonPost('/api/auth/passkey/login/options', {}),
  passkeyLogin: (ceremony, response) => jsonPost('/api/auth/passkey/login', { ceremony, response }),
  // {available, passkeys: [{id, name, created_at, last_used_at?}]}
  passkeys: () => req('/api/auth/passkeys'),
  passkeyRegisterOptions: (password) => jsonPost('/api/auth/passkeys/options', { password }),
  passkeyRegister: (ceremony, name, response) =>
    jsonPost('/api/auth/passkeys', { ceremony, name, response }),
  passkeyRemove: (id, password) => jsonPost('/api/auth/passkeys/remove', { id, password }),
  twoFactor: () => req('/api/auth/two-factor'),
  // Starts the setup: {secret, uri} for the authenticator app, shown once.
  twoFactorSetup: (password) => jsonPost('/api/auth/two-factor/setup', { password }),
  // Completes it with a first code: {recovery_codes: [...]}, shown once.
  twoFactorEnable: (code) => jsonPost('/api/auth/two-factor/enable', { code }),
  // Drops a setup that was started and not completed.
  twoFactorCancel: () => jsonPost('/api/auth/two-factor/cancel', {}),
  twoFactorDisable: (password) => jsonPost('/api/auth/two-factor/disable', { password }),
  // Replaces the recovery codes: {recovery_codes: [...]}.
  twoFactorRecoveryCodes: (password) =>
    jsonPost('/api/auth/two-factor/recovery-codes', { password }),
  // Which build this is: {version, commit?, commit_date?, modified?,
  // go_version?, platform?}.
  about: () => req('/api/about'),
  logout: async () => {
    const answer = await req('/api/auth/logout', { method: 'POST' });
    signedOut.forEach((fn) => fn());
    return answer;
  },
  changePassword: (current, newPassword) =>
    jsonPost('/api/auth/password', { current, new: newPassword }),
  deleteAccount: (password) => jsonPost('/api/auth/delete', { password }),
  sources: () => req('/api/sources'),
  // The accounts at the sources that imports went into: {connections: [{id,
  // source, label, created_at, events}]}. An id is what the timeline's
  // `connection` filter takes.
  connections: () => req('/api/connections'),
  // Gives a connection another label; answers with the connection. A label
  // another connection of the source has is err.code "label_taken".
  renameConnection: (id, label) =>
    jsonPost('/api/connections/' + encodeURIComponent(id) + '/rename', { label }),
  events: (qs) => req('/api/events?' + qs),
  event: (id) => req('/api/events/' + encodeURIComponent(id)),
  // Collapsed timeline: runs of repetitive events arrive as one {kind:"cluster"}
  // item each; `limit` counts items and the page is `items`, not `events`.
  eventsCollapsed: (qs) => req('/api/events?collapse=1&' + qs),
  histogram: (qs) => req('/api/events/histogram?' + qs),
  // by = 'source' (buckets carry by_source) or 'category' (by_category).
  histogramBy: (by, qs) =>
    req('/api/events/histogram?by=' + encodeURIComponent(by) + (qs ? '&' + qs : '')),
  // Uploads every file as one part of a single import. XHR rather than fetch:
  // it reports upload progress, which matters for multi-GB archives.
  importZips: (source, label, files, onProgress) =>
    new Promise((resolve, reject) => {
      const fd = new FormData();
      for (const f of files) fd.append('archive', f);
      const q =
        'source=' +
        encodeURIComponent(source) +
        '&account=' +
        encodeURIComponent(label || 'default');
      const xhr = new XMLHttpRequest();
      xhr.open('POST', '/api/import?' + q);
      xhr.upload.onprogress = (e) => {
        if (onProgress && e.lengthComputable) onProgress(e.loaded, e.total);
      };
      xhr.onerror = () => reject(new Error(m.upload_failed()));
      xhr.onload = () => {
        let data = {};
        try {
          data = JSON.parse(xhr.responseText);
        } catch {
          /* non-JSON error body */
        }
        if (xhr.status >= 200 && xhr.status < 300) return resolve(data);
        if (xhr.status === 401) window.location.reload();
        reject(new Error(data.error || `HTTP ${xhr.status}`));
      };
      xhr.send(fd);
    }),
  importStatus: (id) => req('/api/imports/' + id),
  imports: () => req('/api/imports'),
  reprocessImport: (id) => req('/api/imports/' + id + '/reprocess', { method: 'POST' }),
  // Cancels a queued import at once; a running one stops within seconds.
  cancelImport: (id) => req('/api/imports/' + id + '/cancel', { method: 'POST' }),
  deleteImport: (id) => req('/api/imports/' + id, { method: 'DELETE' })
};
