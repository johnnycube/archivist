<script>
  import { formatDate } from '#lib/i18n.js';
  // The passkeys card of the account page: the list, adding one (confirmed
  // with the password, or a recent login for an account without one) and
  // removing one.
  import { createEventDispatcher, onMount } from 'svelte';
  import { api } from '#lib/api.js';
  import { describeClient } from '#lib/client.js';
  import { createPasskey, passkeyError, passkeysSupported } from '#lib/passkeys.js';

  export let user;
  // refusal(e) is the page's wording of a refused sensitive change; it also
  // raises the page's "log in again" notice.
  export let refusal = (e) => e.message;

  const dispatch = createEventDispatcher();
  let status = null; // {available, passkeys: [{id, name, created_at, last_used_at}]}
  let password = '';
  let name = '';
  let msg = '';
  let err = '';
  let busy = false;
  const supported = passkeysSupported();

  onMount(load);

  async function load() {
    try {
      status = await api.passkeys();
    } catch {
      status = null;
    }
  }

  const day = (iso) => {
    const d = new Date(iso);
    return isNaN(d) ? '' : formatDate(d);
  };

  // run(fn) is one change of the card: busy flag, messages, and afterwards
  // the fresh list for this card and the page's activity list.
  async function run(fn) {
    msg = '';
    err = '';
    busy = true;
    try {
      await fn();
    } catch (e) {
      // The browser's own errors have a name; the rest is the server's.
      err = e && e.name && e.name !== 'Error' ? passkeyError(e) : refusal(e);
    } finally {
      busy = false;
      await load();
      dispatch('changed');
    }
  }

  const add = () =>
    run(async () => {
      // Before the device makes anything: a passkey the server then refuses
      // for its name would stay on the device, known nowhere.
      const label = name.trim() || describeClient(navigator.userAgent);
      if (new TextEncoder().encode(label).length > 100)
        throw new Error('That name is too long; use a shorter one.');
      const start = await api.passkeyRegisterOptions(password);
      const response = await createPasskey(start.options);
      await api.passkeyRegister(start.ceremony, label, response);
      password = '';
      name = '';
      msg = 'Passkey added. You can log in with it from the login page.';
    });

  const remove = (p) =>
    run(async () => {
      await api.passkeyRemove(p.id, password);
      password = '';
      msg = 'Passkey removed.';
    });
</script>

{#if status && status.available}
  <div class="card">
    <h2>Passkeys</h2>
    <p class="muted note">
      A passkey logs you in with your fingerprint, face or device PIN instead of the password. It
      lives on your device or in your password manager, and works only at this server's address.
      Your password{user.has_password ? '' : ' or provider login'} stays as another way in.
    </p>
    {#if status.passkeys.length}
      <ul class="keys">
        {#each status.passkeys as p (p.id)}
          <li>
            <span class="name">{p.name}</span>
            <span class="muted when">
              added {day(p.created_at)}{p.last_used_at
                ? ', last used ' + day(p.last_used_at)
                : ', not used yet'}
            </span>
            <button
              disabled={busy || (user.has_password && !password)}
              on:click={() => remove(p)}
              title={user.has_password && !password ? 'Enter your password below first' : ''}
            >
              Remove
            </button>
          </li>
        {/each}
      </ul>
    {/if}
    {#if user.has_password}
      <label for="pk-pw">Password (confirms adding or removing)</label>
      <input id="pk-pw" type="password" bind:value={password} autocomplete="current-password" />
    {/if}
    {#if supported}
      <label for="pk-name">Name for a new passkey (optional)</label>
      <input id="pk-name" bind:value={name} maxlength="60" placeholder="e.g. Laptop" />
      <div class="row">
        <button class="primary" disabled={busy || (user.has_password && !password)} on:click={add}>
          Add a passkey
        </button>
      </div>
    {:else}
      <p class="muted note">This browser cannot create passkeys.</p>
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
  .keys {
    list-style: none;
    padding: 0;
    margin: 0 0 8px;
  }
  .keys li {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 6px 0;
    border-top: 1px solid var(--border);
  }
  .keys li:first-child {
    border-top: 0;
  }
  .name {
    font-weight: 600;
    overflow-wrap: anywhere;
  }
  .when {
    font-size: 12px;
    flex: 1;
  }
  .row {
    display: flex;
    gap: 8px;
    margin-top: 10px;
  }
  .ok {
    color: var(--ok, #7ee2a8);
    font-size: 13px;
    margin-top: 8px;
  }
</style>
