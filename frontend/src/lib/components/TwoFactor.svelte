<script>
  import { formatDate } from '#lib/i18n.js';
  // The two-factor card of the account page: switch the second factor of the
  // password login on (password → scan → first code → recovery codes), off,
  // or get new recovery codes.
  import { createEventDispatcher, onMount } from 'svelte';
  import { api } from '#lib/api.js';
  import { cleanCode, groupSecret, qrPath, recoveryFile } from '#lib/twofactor.js';

  export let user;

  const dispatch = createEventDispatcher();

  let status = null; // {available, enabled, enabled_at, recovery_codes}
  let password = '';
  let code = '';
  let setup = null; // {secret, uri} while the authenticator is being set up
  let codes = null; // recovery codes, shown once
  let msg = '';
  let err = '';
  let busy = false;

  onMount(load);

  async function load() {
    try {
      status = await api.twoFactor();
    } catch {
      status = null;
    }
  }

  $: qr = setup ? qrPath(setup.uri) : null;
  $: codesHref = codes
    ? 'data:text/plain;charset=utf-8,' + encodeURIComponent(recoveryFile(codes, user.email))
    : '';

  const since = (iso) => {
    const d = new Date(iso);
    return isNaN(d) ? '' : ' since ' + formatDate(d);
  };

  // run(fn) is one request of the card: busy flag, messages, and afterwards
  // the fresh state for this card and the page's activity list.
  async function run(fn) {
    msg = '';
    err = '';
    busy = true;
    try {
      await fn();
    } catch (e) {
      err = e.message;
      // 409: the setup is gone on the server (it took too long), or was completed
      // elsewhere. Back to the start.
      if (setup && e.status === 409) setup = null;
    } finally {
      busy = false;
      await load();
      dispatch('changed');
    }
  }

  const start = () =>
    run(async () => {
      codes = null;
      setup = await api.twoFactorSetup(password);
      password = '';
      code = '';
    });

  const enable = () =>
    run(async () => {
      codes = (await api.twoFactorEnable(cleanCode(code))).recovery_codes || [];
      setup = null;
      code = '';
      msg = 'Two-factor login is on.';
    });

  const disable = () =>
    run(async () => {
      await api.twoFactorDisable(password);
      password = '';
      codes = null;
      msg = 'Two-factor login is off. Your password logs in alone again.';
    });

  const newCodes = () =>
    run(async () => {
      codes = (await api.twoFactorRecoveryCodes(password)).recovery_codes || [];
      password = '';
      msg = 'New recovery codes created. The old ones no longer work.';
    });

  // The pending secret goes on the server too; if that fails it expires there.
  async function cancel() {
    setup = null;
    code = '';
    err = '';
    busy = true; // no new setup before this one is gone
    try {
      await api.twoFactorCancel();
    } catch {
      /* it expires by itself */
    } finally {
      busy = false;
    }
  }
</script>

{#if status && status.available && user.has_password}
  <div class="card">
    <h2>Two-factor login</h2>
    {#if setup}
      <p class="muted note">
        Scan this with an authenticator app (or type the key into it), then enter the six-digit code
        the app shows, within 15 minutes. Nothing changes until you do.
      </p>
      <svg
        class="qr"
        viewBox={'0 0 ' + qr.size + ' ' + qr.size}
        role="img"
        aria-label="QR code for the authenticator app"
      >
        <rect width={qr.size} height={qr.size} fill="#fff" />
        <path d={qr.d} fill="#000" />
      </svg>
      <div class="key"><span class="muted">Key</span> <code>{groupSecret(setup.secret)}</code></div>
      <label for="tf-code">Code from the app</label>
      <input
        id="tf-code"
        inputmode="numeric"
        autocomplete="one-time-code"
        maxlength="12"
        bind:value={code}
        on:keydown={(e) => e.key === 'Enter' && code && !busy && enable()}
      />
      <div class="row">
        <button class="primary" disabled={busy || !code} on:click={enable}>Switch on</button>
        <button disabled={busy} on:click={cancel}>Cancel</button>
      </div>
    {:else}
      <p class="muted note">
        {#if status.enabled}
          On{since(status.enabled_at)}: logging in with your password also asks for a code from your
          authenticator app. {status.recovery_codes} recovery
          {status.recovery_codes === 1 ? 'code is' : 'codes are'} left.
        {:else}
          Off. With it on, logging in with your password also asks for a six-digit code from an
          authenticator app on your phone, so a stolen password alone does not open your archive.
          Logins through an identity provider are not asked for the code.
        {/if}
      </p>
      {#if codes}
        <p class="note">
          <strong>Save these recovery codes now.</strong> Each one logs you in once if you lose your phone;
          they are not shown again.
        </p>
        <ul class="codes">
          {#each codes as c (c)}<li><code>{c}</code></li>{/each}
        </ul>
        <a class="save" href={codesHref} download="archivist-recovery-codes.txt">
          Download as a file
        </a>
      {/if}
      <label for="tf-pw">Password (confirms the change)</label>
      <input id="tf-pw" type="password" bind:value={password} autocomplete="current-password" />
      <div class="row">
        {#if status.enabled}
          <button disabled={busy || !password} on:click={newCodes}>New recovery codes</button>
          <button disabled={busy || !password} on:click={disable}>Switch off</button>
        {:else}
          <button class="primary" disabled={busy || !password} on:click={start}>Set up</button>
        {/if}
      </div>
    {/if}
    {#if msg}<div class="ok">{msg}</div>{/if}
    {#if err}<div class="err">{err}</div>{/if}
  </div>
{/if}

<style>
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
  .qr {
    display: block;
    width: 200px;
    height: 200px;
    margin: 4px 0 10px;
    border-radius: 6px;
  }
  .key {
    font-size: 13px;
    word-break: break-all;
  }
  .row {
    display: flex;
    gap: 8px;
    margin-top: 10px;
  }
  .codes {
    list-style: none;
    padding: 0;
    margin: 0 0 8px;
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 4px 16px;
    font-size: 14px;
  }
  .save {
    display: inline-block;
    font-size: 13px;
    margin-bottom: 4px;
  }
</style>
