<script>
  import { formatDate, formatDateTime } from '#lib/i18n.js';
  import { onMount } from 'svelte';
  import { api } from '#lib/api.js';
  import { describeClient } from '#lib/client.js';
  import { describeActivity } from '#lib/activity.js';
  import Login from '#lib/components/Login.svelte';
  import Header from '#lib/components/Header.svelte';
  import TwoFactor from '#lib/components/TwoFactor.svelte';
  import Passkeys from '#lib/components/Passkeys.svelte';

  let user = null;
  let ready = false;

  let cur = '';
  let next = '';
  let next2 = '';
  let pwMsg = '';
  let pwErr = '';
  let pwBusy = false;

  let providers = [];
  let logins = [];
  let linkPw = '';
  let linkMsg = '';
  let linkErr = '';
  let linkBusy = '';

  let activity = [];
  let sessions = [];
  let sessFailed = false;
  let sessMsg = '';
  let sessErr = '';
  let sessBusy = '';

  // Set when the server wants a fresh login before a sensitive change: an
  // account without a password confirms by logging in through its provider
  // again (the server's 403 with code "reauth_required").
  let reauth = false;

  // Why linking a provider came back here (/account?link_error=<code>).
  const LINK_ERRORS = {
    expired: 'The link attempt expired or did not match; try again.',
    denied: 'The identity provider refused the request.',
    identity_taken: 'That login already belongs to another account.',
    failed: 'Linking failed; try again.'
  };

  let delPw = '';
  let delConfirm = '';
  let delErr = '';
  let delBusy = false;

  onMount(async () => {
    const params = new URLSearchParams(location.search);
    const linked = params.get('linked');
    const failed = params.get('link_error');
    if (linked || failed) {
      history.replaceState(null, '', location.pathname);
    }
    try {
      user = await api.me();
    } catch {
      user = null;
    } finally {
      ready = true;
    }
    try {
      providers = (await api.oidcProviders()).providers || [];
    } catch {
      providers = [];
    }
    if (user) await Promise.all([loadLogins(), loadSessions(), loadActivity()]);
    if (linked) {
      const p = providers.find((x) => x.id === linked);
      linkMsg = 'Linked ' + (p ? p.name : linked) + '. You can now log in through it.';
    } else if (failed) {
      linkErr = LINK_ERRORS[failed] || LINK_ERRORS.failed;
    }
  });

  async function loadLogins() {
    try {
      logins = (await api.logins()).logins || [];
    } catch {
      logins = [];
    }
  }

  async function loadActivity() {
    try {
      activity = (await api.activity()).activity || [];
    } catch {
      activity = [];
    }
  }

  async function loadSessions() {
    try {
      sessions = (await api.sessions()).sessions || [];
      sessFailed = false;
    } catch {
      sessions = [];
      sessFailed = true;
    }
  }

  async function authed() {
    try {
      user = await api.me();
    } catch {
      user = null;
    }
    if (user) await Promise.all([loadLogins(), loadSessions(), loadActivity()]);
  }

  const when = (iso) => {
    const d = new Date(iso);
    return isNaN(d) ? '' : formatDateTime(d, { dateStyle: 'medium', timeStyle: 'short' });
  };

  async function revokeSession(s) {
    sessMsg = '';
    sessErr = '';
    sessBusy = s.id;
    try {
      await api.revokeSession(s.id);
      sessMsg = 'Signed out ' + describeClient(s.client) + '.';
    } catch (e) {
      // Already gone is what was wanted; the reloaded list shows it.
      if (!/no such session/.test(e.message)) sessErr = e.message;
    } finally {
      sessBusy = '';
      await Promise.all([loadSessions(), loadActivity()]);
    }
  }

  async function revokeOtherSessions() {
    sessMsg = '';
    sessErr = '';
    sessBusy = 'others';
    try {
      const { revoked } = await api.revokeOtherSessions();
      sessMsg =
        revoked === 1 ? 'Signed out one other session.' : `Signed out ${revoked} other sessions.`;
    } catch (e) {
      sessErr = e.message;
    } finally {
      sessBusy = '';
      await Promise.all([loadSessions(), loadActivity()]);
    }
  }

  // The message for a failed sensitive change; it also raises the "log in
  // again" notice when that is what the server asked for.
  function refusal(e) {
    if (e.code === 'reauth_required') {
      reauth = true;
      return 'Log in again to confirm this (see below), then repeat it within 10 minutes.';
    }
    return e.message;
  }

  // The providers this account can log in through again; all of them when
  // the linked logins could not be read.
  $: linkedProviders = providers.filter((p) => logins.some((l) => l.provider === p.id));
  $: reauthProviders = linkedProviders.length ? linkedProviders : providers;

  const linkedDate = (iso) => {
    const d = new Date(iso);
    return isNaN(d) ? '' : formatDate(d);
  };

  async function link(id) {
    linkMsg = '';
    linkErr = '';
    linkBusy = id;
    try {
      const { url } = await api.linkProvider(id, linkPw);
      window.location.assign(url);
    } catch (e) {
      linkErr = refusal(e);
      linkBusy = '';
    }
  }

  async function unlink(l) {
    linkMsg = '';
    linkErr = '';
    linkBusy = l.provider + '/' + l.subject;
    try {
      await api.unlinkLogin(l.provider, l.subject, linkPw);
      linkPw = '';
      linkMsg = 'Removed the login. Other devices were signed out.';
      await authed();
    } catch (e) {
      linkErr = refusal(e);
    } finally {
      linkBusy = '';
    }
  }

  async function changePassword() {
    pwMsg = '';
    pwErr = '';
    if (next !== next2) {
      pwErr = 'New passwords do not match';
      return;
    }
    pwBusy = true;
    try {
      await api.changePassword(cur, next);
      pwMsg = 'Password changed. Other devices were signed out.';
      await Promise.all([loadSessions(), loadActivity()]);
      cur = next = next2 = '';
      user = { ...user, has_password: true };
    } catch (e) {
      pwErr = refusal(e);
    } finally {
      pwBusy = false;
    }
  }

  async function deleteAccount() {
    delErr = '';
    if (delConfirm !== 'delete my archive') {
      delErr = 'Type the confirmation phrase exactly';
      return;
    }
    delBusy = true;
    try {
      await api.deleteAccount(delPw);
      window.location.href = '/';
    } catch (e) {
      delErr = refusal(e);
      delBusy = false;
    }
  }

  async function logout() {
    await api.logout();
    user = null;
  }
</script>

{#if !ready}
  <div class="center muted">Loading…</div>
{:else if !user}
  <Login on:authed={authed} />
{:else}
  <Header {user} on:logout={logout} />

  <main>
    <h1 class="vh">Account</h1>
    <div class="card">
      <h2>Signed in as</h2>
      <div>{user.email}</div>
    </div>

    <div class="card">
      <h2>{user.has_password ? 'Change password' : 'Set a password'}</h2>
      <p class="muted note">
        {user.has_password
          ? 'Changing your password signs out every other session.'
          : 'This account logs in through an identity provider. A password lets you log in without it; setting one signs out every other session. You must have logged in within the last 10 minutes.'}
      </p>
      {#if user.has_password}
        <label for="pw-cur">Current password</label>
        <input id="pw-cur" type="password" bind:value={cur} autocomplete="current-password" />
      {/if}
      <label for="pw-new">New password (min. 8 characters)</label>
      <input id="pw-new" type="password" bind:value={next} autocomplete="new-password" />
      <label for="pw-new2">Repeat new password</label>
      <input id="pw-new2" type="password" bind:value={next2} autocomplete="new-password" />
      <button
        class="primary"
        style="margin-top:10px"
        disabled={pwBusy || (user.has_password && !cur) || !next}
        on:click={changePassword}
      >
        Change password
      </button>
      {#if pwMsg}<div class="ok">{pwMsg}</div>{/if}
      {#if pwErr}<div class="err">{pwErr}</div>{/if}
    </div>

    <TwoFactor {user} on:changed={loadActivity} />
    <Passkeys {user} {refusal} on:changed={loadActivity} />

    {#if reauth}
      <div class="card">
        <h2>Log in again to confirm</h2>
        <p class="muted note">
          This account has no password, so changes like this one are confirmed by a recent login.
          Log in through your provider again, come back to this page and repeat the change within 10
          minutes.
        </p>
        {#each reauthProviders as p (p.id)}
          <a class="relogin" href={'/api/auth/oidc/' + encodeURIComponent(p.id) + '/start?fresh=1'}>
            Continue with {p.name}
          </a>
        {:else}
          <p class="muted note">Log out, log in again, and come back to this page.</p>
        {/each}
      </div>
    {/if}

    {#if providers.length || logins.length}
      <div class="card">
        <h2>Linked logins</h2>
        <p class="muted note">
          Each linked login can open this account, as your password does. Remove any you do not
          recognise; removing one signs out every other session. Linking takes you to the provider
          and back.
        </p>
        {#each logins as l (l.provider + '/' + l.subject)}
          <div class="provider">
            <span>
              {l.provider_name || l.provider}
              <span class="muted detail">
                {l.email || l.subject}{linkedDate(l.linked_at)
                  ? ' · linked ' + linkedDate(l.linked_at)
                  : ''}{l.provider_name ? '' : ' · provider no longer configured'}
              </span>
            </span>
            <button
              disabled={!!linkBusy || (user.has_password && !linkPw)}
              on:click={() => unlink(l)}
            >
              {linkBusy === l.provider + '/' + l.subject ? 'Removing…' : 'Remove'}
            </button>
          </div>
        {/each}
        {#each providers as p (p.id)}
          <div class="provider">
            <span>
              {logins.some((l) => l.provider === p.id) ? 'Another login at ' + p.name : p.name}
            </span>
            <button
              disabled={!!linkBusy || (user.has_password && !linkPw)}
              on:click={() => link(p.id)}
            >
              {linkBusy === p.id ? 'Opening…' : 'Link'}
            </button>
          </div>
        {/each}
        {#if user.has_password}
          <label for="link-pw">Password (confirms linking or removing a login)</label>
          <input id="link-pw" type="password" bind:value={linkPw} autocomplete="current-password" />
        {/if}
        {#if linkMsg}<div class="ok">{linkMsg}</div>{/if}
        {#if linkErr}<div class="err">{linkErr}</div>{/if}
      </div>
    {/if}

    <div class="card">
      <h2>Sessions</h2>
      <p class="muted note">
        Where this account is signed in. Sign out any you do not recognise, then change your
        password. The device name is what the browser reported at login.
      </p>
      {#each sessions as s (s.id)}
        <div class="provider">
          <span>
            {describeClient(s.client)}{s.current ? ' (this one)' : ''}
            <span class="muted detail">
              signed in {when(s.created_at)} · last used {when(s.last_seen_at)}
            </span>
          </span>
          {#if !s.current}
            <button disabled={!!sessBusy} on:click={() => revokeSession(s)}>
              {sessBusy === s.id ? 'Signing out…' : 'Sign out'}
            </button>
          {/if}
        </div>
      {/each}
      {#if sessFailed}
        <p class="muted note">The sessions could not be loaded.</p>
      {/if}
      {#if sessions.length > 1}
        <button disabled={!!sessBusy} on:click={revokeOtherSessions}>
          {sessBusy === 'others' ? 'Signing out…' : 'Sign out all other sessions'}
        </button>
      {/if}
      {#if sessMsg}<div class="ok">{sessMsg}</div>{/if}
      {#if sessErr}<div class="err">{sessErr}</div>{/if}
    </div>

    {#if activity.length}
      <div class="card">
        <h2>Recent activity</h2>
        <p class="muted note">
          Logins and changes to this account, newest first. If something here was not you, change
          your password and sign out the other sessions.
        </p>
        {#each activity.slice(0, 20) as a, i (i)}
          <div class="provider">
            <span>
              {describeActivity(a, providers)}
              <span class="muted detail">
                {when(a.at)}{a.client ? ' · ' + describeClient(a.client) : ''}{a.ip
                  ? ' · ' + a.ip
                  : ''}
              </span>
            </span>
          </div>
        {/each}
      </div>
    {/if}

    <div class="card">
      <h2>Export</h2>
      <p class="muted note">
        Every event of your archive as one file, one JSON object per line, newest first. The last
        line says that the export is complete; a file without it was cut off. Photos and other media
        are not part of it — your original archives are kept on the server.
      </p>
      <a class="relogin" href="/api/export/events" download="archivist-events.ndjson">
        Download events
      </a>
    </div>

    <div class="card danger">
      <h2>Delete account</h2>
      <p class="muted note">
        Deletes your account and your entire archive — every imported event, media file, and import
        record. There is no undo.
      </p>
      {#if user.has_password}
        <label for="del-pw">Password</label>
        <input id="del-pw" type="password" bind:value={delPw} autocomplete="current-password" />
      {/if}
      <label for="del-confirm">Type <strong>delete my archive</strong> to confirm</label>
      <input id="del-confirm" bind:value={delConfirm} placeholder="delete my archive" />
      <button
        class="del"
        disabled={delBusy || (user.has_password && !delPw)}
        on:click={deleteAccount}
      >
        Delete my account and all data
      </button>
      {#if delErr}<div class="err">{delErr}</div>{/if}
    </div>
  </main>
{/if}

<style>
  .center {
    text-align: center;
    margin-top: 20vh;
  }
  main {
    max-width: 520px;
    margin: 0 auto;
    padding: 18px;
  }
  h2 {
    font-size: 13px;
    text-transform: uppercase;
    letter-spacing: 0.04em;
    color: var(--muted);
    margin: 0 0 8px;
  }
  label {
    display: block;
    font-size: 12px;
    color: var(--muted);
    margin: 8px 0 4px;
  }
  .note {
    font-size: 13px;
    margin: 0 0 8px;
  }
  .provider {
    display: flex;
    justify-content: space-between;
    align-items: center;
    padding: 6px 0;
  }
  .detail {
    display: block;
    font-size: 12px;
  }
  .relogin {
    display: block;
    margin-top: 6px;
  }
  .card.danger {
    border-color: color-mix(in srgb, var(--danger) 40%, var(--border));
  }
  .del {
    margin-top: 10px;
    width: 100%;
    border-color: var(--danger);
    color: var(--danger);
  }
  .del:hover {
    background: color-mix(in srgb, var(--danger) 15%, var(--panel2));
  }
</style>
