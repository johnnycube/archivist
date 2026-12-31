<script>
  import { m } from '#lib/paraglide/messages.js';
  import { formatDate, formatDateTime, formatNumber } from '#lib/i18n.js';
  import { onMount } from 'svelte';
  import { api } from '#lib/api.js';
  import { describeClient } from '#lib/client.js';
  import { MIN_PASSWORD } from '#lib/passwordreset.js';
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
    expired: () => m.logins_error_expired(),
    denied: () => m.logins_error_denied(),
    identity_taken: () => m.logins_error_identity_taken(),
    failed: () => m.logins_error_failed()
  };

  let delPw = '';
  let delConfirm = '';
  let delErr = '';
  // The phrase is set in bold, wherever a language puts it in the sentence.
  const deleteLabel = m.account_delete_type({ phrase: '\n' }).split('\n');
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
      linkMsg = p ? m.logins_linked({ provider: p.name }) : m.logins_linked_unnamed();
    } else if (failed) {
      linkErr = (Object.hasOwn(LINK_ERRORS, failed) ? LINK_ERRORS[failed] : LINK_ERRORS.failed)();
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
      sessMsg = m.sessions_signed_out({ device: describeClient(s.client) });
    } catch (e) {
      // Already gone is what was wanted; the reloaded list shows it.
      if (e.status !== 404) sessErr = e.message;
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
      sessMsg = m.sessions_others_signed_out({ count: revoked, shown: formatNumber(revoked) });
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
      return m.reauth_needed();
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
      linkMsg = m.logins_removed();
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
      pwErr = m.password_not_repeated();
      return;
    }
    pwBusy = true;
    try {
      await api.changePassword(cur, next);
      pwMsg = m.password_changed();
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
    if (delConfirm !== m.account_delete_phrase()) {
      delErr = m.account_delete_mistyped();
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
  <div class="center muted">{m.loading()}</div>
{:else if !user}
  <Login on:authed={authed} />
{:else}
  <Header {user} on:logout={logout} />

  <main>
    <h1 class="vh">{m.nav_account()}</h1>
    <div class="card">
      <h2>{m.account_signed_in_as()}</h2>
      <div>{user.email}</div>
    </div>

    <div class="card">
      <h2>{user.has_password ? m.password_change() : m.password_set_one()}</h2>
      <p class="muted note">
        {user.has_password ? m.password_change_note() : m.password_set_note()}
      </p>
      {#if user.has_password}
        <label for="pw-cur">{m.password_current()}</label>
        <input id="pw-cur" type="password" bind:value={cur} autocomplete="current-password" />
      {/if}
      <label for="pw-new">{m.password_new_long({ min: MIN_PASSWORD })}</label>
      <input id="pw-new" type="password" bind:value={next} autocomplete="new-password" />
      <label for="pw-new2">{m.password_repeat_new()}</label>
      <input id="pw-new2" type="password" bind:value={next2} autocomplete="new-password" />
      <button
        class="primary"
        style="margin-top:10px"
        disabled={pwBusy || (user.has_password && !cur) || !next}
        on:click={changePassword}
      >
        {m.password_change()}
      </button>
      {#if pwMsg}<div class="ok">{pwMsg}</div>{/if}
      {#if pwErr}<div class="err">{pwErr}</div>{/if}
    </div>

    <TwoFactor {user} on:changed={loadActivity} />
    <Passkeys {user} {refusal} on:changed={loadActivity} />

    {#if reauth}
      <div class="card">
        <h2>{m.reauth_title()}</h2>
        <p class="muted note">
          {m.reauth_note()}
        </p>
        {#each reauthProviders as p (p.id)}
          <a class="relogin" href={'/api/auth/oidc/' + encodeURIComponent(p.id) + '/start?fresh=1'}>
            {m.login_continue_with({ provider: p.name })}
          </a>
        {:else}
          <p class="muted note">{m.reauth_no_provider()}</p>
        {/each}
      </div>
    {/if}

    {#if providers.length || logins.length}
      <div class="card">
        <h2>{m.logins_title()}</h2>
        <p class="muted note">
          {m.logins_note()}
        </p>
        {#each logins as l (l.provider + '/' + l.subject)}
          <div class="provider">
            <span>
              {l.provider_name || l.provider}
              <span class="muted detail">
                {l.email || l.subject}{linkedDate(l.linked_at)
                  ? ' · ' + m.logins_linked_on({ date: linkedDate(l.linked_at) })
                  : ''}{l.provider_name ? '' : ' · ' + m.logins_provider_gone()}
              </span>
            </span>
            <button
              disabled={!!linkBusy || (user.has_password && !linkPw)}
              on:click={() => unlink(l)}
            >
              {linkBusy === l.provider + '/' + l.subject ? m.action_removing() : m.action_remove()}
            </button>
          </div>
        {/each}
        {#each providers as p (p.id)}
          <div class="provider">
            <span>
              {logins.some((l) => l.provider === p.id)
                ? m.logins_another({ provider: p.name })
                : p.name}
            </span>
            <button
              disabled={!!linkBusy || (user.has_password && !linkPw)}
              on:click={() => link(p.id)}
            >
              {linkBusy === p.id ? m.action_opening() : m.action_link()}
            </button>
          </div>
        {/each}
        {#if user.has_password}
          <label for="link-pw">{m.logins_password()}</label>
          <input id="link-pw" type="password" bind:value={linkPw} autocomplete="current-password" />
        {/if}
        {#if linkMsg}<div class="ok">{linkMsg}</div>{/if}
        {#if linkErr}<div class="err">{linkErr}</div>{/if}
      </div>
    {/if}

    <div class="card">
      <h2>{m.sessions_title()}</h2>
      <p class="muted note">
        {m.sessions_note()}
      </p>
      {#each sessions as s (s.id)}
        <div class="provider">
          <span>
            {s.current
              ? m.sessions_this_one({ device: describeClient(s.client) })
              : describeClient(s.client)}
            <span class="muted detail">
              {m.sessions_since({ date: when(s.created_at) })} · {m.sessions_last_used({
                date: when(s.last_seen_at)
              })}
            </span>
          </span>
          {#if !s.current}
            <button disabled={!!sessBusy} on:click={() => revokeSession(s)}>
              {sessBusy === s.id ? m.action_signing_out() : m.action_sign_out()}
            </button>
          {/if}
        </div>
      {/each}
      {#if sessFailed}
        <p class="muted note">{m.sessions_unavailable()}</p>
      {/if}
      {#if sessions.length > 1}
        <button disabled={!!sessBusy} on:click={revokeOtherSessions}>
          {sessBusy === 'others' ? m.action_signing_out() : m.sessions_sign_out_others()}
        </button>
      {/if}
      {#if sessMsg}<div class="ok">{sessMsg}</div>{/if}
      {#if sessErr}<div class="err">{sessErr}</div>{/if}
    </div>

    {#if activity.length}
      <div class="card">
        <h2>{m.activity_title()}</h2>
        <p class="muted note">
          {m.activity_note()}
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
      <h2>{m.export_title()}</h2>
      <p class="muted note">
        {m.export_note()}
      </p>
      <a class="relogin" href="/api/export/events" download="archivist-events.ndjson">
        {m.export_download()}
      </a>
    </div>

    <div class="card danger">
      <h2>{m.account_delete_title()}</h2>
      <p class="muted note">
        {m.account_delete_note()}
      </p>
      {#if user.has_password}
        <label for="del-pw">{m.password()}</label>
        <input id="del-pw" type="password" bind:value={delPw} autocomplete="current-password" />
      {/if}
      <label for="del-confirm">
        {deleteLabel[0]}<strong>{m.account_delete_phrase()}</strong>{deleteLabel[1]}
      </label>
      <input id="del-confirm" bind:value={delConfirm} placeholder={m.account_delete_phrase()} />
      <button
        class="del"
        disabled={delBusy || (user.has_password && !delPw)}
        on:click={deleteAccount}
      >
        {m.account_delete_button()}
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
