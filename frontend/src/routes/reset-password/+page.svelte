<script>
  // Where the link of a password reset mail leads: /reset-password#token=….
  // The page works without a session and starts none: after the change the
  // new password logs in, with the second factor if the account has one.
  import { onMount } from 'svelte';
  import { api } from '#lib/api.js';
  import { m } from '#lib/paraglide/messages.js';
  import { MIN_PASSWORD, passwordProblem, resetToken } from '#lib/passwordreset.js';

  let token = '';
  let ready = false;
  let password = '';
  let repeat = '';
  let error = '';
  let busy = false;
  // 'form' | 'done' | 'expired'
  let step = 'form';

  // Also on hashchange: a link opened in a tab that shows this page already
  // does not load it again.
  function read() {
    if (!location.hash) return;
    token = resetToken(location.hash);
    // Out of the address bar and the history: the link works until it is used.
    history.replaceState(null, '', location.pathname);
    password = repeat = error = '';
    step = token ? 'form' : 'expired';
  }

  onMount(() => {
    read();
    if (!token) step = 'expired';
    ready = true;
  });

  async function submit() {
    error = passwordProblem(password, repeat);
    if (error) return;
    busy = true;
    try {
      await api.resetPassword(token, password);
      token = '';
      password = repeat = '';
      step = 'done';
    } catch (e) {
      if (e.code === 'reset_expired') step = 'expired';
      else error = e.message;
    } finally {
      busy = false;
    }
  }
</script>

<svelte:window on:hashchange={read} />

<svelte:head><title>{m.password_new()} · Archivist</title></svelte:head>

<main class="wrap">
  <img class="logo" src="/favicon.svg" alt="" width="56" height="56" />
  <div class="kicker" style="text-align:center">Archivist</div>
  <h1>{m.password_new()}</h1>
  <div class="card">
    {#if !ready}
      <p class="muted">…</p>
    {:else if step === 'done'}
      <p>{m.reset_done()}</p>
      <a class="btn primary go" href="/">{m.action_log_in()}</a>
    {:else if step === 'expired'}
      <p>
        {m.reset_expired()}
      </p>
      <a class="btn go" href="/">{m.action_back_to_login()}</a>
    {:else}
      <label for="reset-password">
        {m.password_new()} <span class="muted">{m.password_new_hint({ min: MIN_PASSWORD })}</span>
      </label>
      <input
        id="reset-password"
        type="password"
        autocomplete="new-password"
        bind:value={password}
        on:keydown={(e) => e.key === 'Enter' && submit()}
      />
      <label for="reset-repeat">{m.password_repeat()}</label>
      <input
        id="reset-repeat"
        type="password"
        autocomplete="new-password"
        bind:value={repeat}
        on:keydown={(e) => e.key === 'Enter' && submit()}
      />
      <button class="primary" style="width:100%;margin-top:10px" disabled={busy} on:click={submit}>
        {m.password_set()}
      </button>
      {#if error}<div class="err">{error}</div>{/if}
    {/if}
  </div>
</main>

<style>
  .wrap {
    max-width: 380px;
    margin: 8vh auto;
    padding: 0 16px;
  }
  .logo {
    display: block;
    margin: 0 auto 10px;
  }
  h1 {
    text-align: center;
    margin: 6px 0 18px;
    font-size: 26px;
    letter-spacing: -0.02em;
  }
  label {
    display: block;
    font-size: 12px;
    color: var(--muted);
    margin: 8px 0 4px;
  }
  p {
    margin: 0 0 12px;
    font-size: 14px;
  }
  .go {
    display: block;
    text-align: center;
    text-decoration: none;
  }
</style>
