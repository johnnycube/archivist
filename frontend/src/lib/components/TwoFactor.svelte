<script>
  import { m } from '#lib/paraglide/messages.js';
  import { formatDate, formatNumber } from '#lib/i18n.js';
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

  const day = (iso) => {
    const d = new Date(iso);
    return isNaN(d) ? '' : formatDate(d);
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
      msg = m.twofactor_switched_on();
    });

  const disable = () =>
    run(async () => {
      await api.twoFactorDisable(password);
      password = '';
      codes = null;
      msg = m.twofactor_switched_off();
    });

  const newCodes = () =>
    run(async () => {
      codes = (await api.twoFactorRecoveryCodes(password)).recovery_codes || [];
      password = '';
      msg = m.twofactor_codes_replaced();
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
    <h2>{m.twofactor_title()}</h2>
    {#if setup}
      <p class="muted note">
        {m.twofactor_scan()}
      </p>
      <svg
        class="qr"
        viewBox={'0 0 ' + qr.size + ' ' + qr.size}
        role="img"
        aria-label={m.twofactor_qr()}
      >
        <rect width={qr.size} height={qr.size} fill="#fff" />
        <path d={qr.d} fill="#000" />
      </svg>
      <div class="key">
        <span class="muted">{m.twofactor_key()}</span> <code>{groupSecret(setup.secret)}</code>
      </div>
      <label for="tf-code">{m.twofactor_code()}</label>
      <input
        id="tf-code"
        inputmode="numeric"
        autocomplete="one-time-code"
        maxlength="12"
        bind:value={code}
        on:keydown={(e) => e.key === 'Enter' && code && !busy && enable()}
      />
      <div class="row">
        <button class="primary" disabled={busy || !code} on:click={enable}>
          {m.action_switch_on()}
        </button>
        <button disabled={busy} on:click={cancel}>{m.action_cancel()}</button>
      </div>
    {:else}
      <p class="muted note">
        {#if status.enabled}
          {day(status.enabled_at)
            ? m.twofactor_on_since({ date: day(status.enabled_at) })
            : m.twofactor_on()}
          {m.twofactor_codes_left({
            count: status.recovery_codes,
            shown: formatNumber(status.recovery_codes)
          })}
        {:else}
          {m.twofactor_off()}
        {/if}
      </p>
      {#if codes}
        <p class="note">
          <strong>{m.twofactor_save_codes()}</strong>
          {m.twofactor_save_codes_why()}
        </p>
        <ul class="codes">
          {#each codes as c (c)}<li><code>{c}</code></li>{/each}
        </ul>
        <a class="save" href={codesHref} download="archivist-recovery-codes.txt">
          {m.action_download_file()}
        </a>
      {/if}
      <label for="tf-pw">{m.password_confirms_change()}</label>
      <input id="tf-pw" type="password" bind:value={password} autocomplete="current-password" />
      <div class="row">
        {#if status.enabled}
          <button disabled={busy || !password} on:click={newCodes}>
            {m.twofactor_new_codes()}
          </button>
          <button disabled={busy || !password} on:click={disable}>{m.action_switch_off()}</button>
        {:else}
          <button class="primary" disabled={busy || !password} on:click={start}>
            {m.action_set_up()}
          </button>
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
