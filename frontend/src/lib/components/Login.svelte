<script>
  import { createEventDispatcher, onMount } from 'svelte';
  import { api } from '#lib/api.js';
  import { cleanCode } from '#lib/twofactor.js';
  import { getPasskey, passkeyError, passkeysSupported } from '#lib/passkeys.js';

  const dispatch = createEventDispatcher();
  let mode = 'login';
  let email = '';
  let password = '';
  // Set once the server asked for the second factor: the password was right,
  // and the same login is sent again with the code.
  let needCode = false;
  let code = '';
  let error = '';
  let busy = false;
  let providers = [];
  // Password signup is offered only where the operator opened it.
  let signup = false;
  // A login with a passkey: where the server offers it and the browser can.
  let passkeys = false;
  // "Forgot your password?": where the server sends reset mails.
  let reset = false;
  // The request was sent; the answer is the same for every address.
  let resetSent = false;

  // Why an OIDC login came back here (the callback redirects to /?auth_error=).
  const AUTH_ERRORS = {
    expired: 'The login attempt expired or did not match; try again.',
    denied: 'The identity provider refused the login.',
    no_account: 'There is no account for this login. Ask the operator to create one.',
    no_email: 'The identity provider did not supply an email address.',
    email_in_use:
      'An account with this email already exists. Log in with its password, then link the provider on the account page.',
    email_unverified:
      'The identity provider has not verified your email address, so no account can be created from it.',
    failed: 'Login with the identity provider failed; try again.'
  };

  onMount(async () => {
    const code = new URLSearchParams(location.search).get('auth_error');
    if (code) {
      error = AUTH_ERRORS[code] || AUTH_ERRORS.failed;
      history.replaceState(null, '', location.pathname);
    }
    try {
      const opts = await api.authOptions();
      providers = opts.providers || [];
      signup = !!opts.signup;
      passkeys = !!opts.passkeys && passkeysSupported();
      reset = !!opts.password_reset;
    } catch {
      providers = [];
    }
  });

  function startOver() {
    needCode = false;
    code = '';
  }

  async function withPasskey() {
    error = '';
    busy = true;
    try {
      const start = await api.passkeyLoginOptions();
      const response = await getPasskey(start.options);
      dispatch('authed', await api.passkeyLogin(start.ceremony, response));
    } catch (e) {
      // The browser's own errors have a name; the rest is the server's.
      error = e && e.name && e.name !== 'Error' ? passkeyError(e) : e.message;
    } finally {
      busy = false;
    }
  }

  async function requestReset() {
    error = '';
    busy = true;
    try {
      await api.requestPasswordReset(email);
      resetSent = true;
    } catch (e) {
      error = e.message;
    } finally {
      busy = false;
    }
  }

  function leaveReset() {
    mode = 'login';
    resetSent = false;
    error = '';
  }

  // Svelte action: put the cursor into the code field when it appears.
  const focus = (node) => node.focus();

  async function submit() {
    error = '';
    busy = true;
    try {
      const user =
        mode === 'login'
          ? await api.login(email, password, needCode ? cleanCode(code) : '')
          : await api.signup(email, password);
      dispatch('authed', user);
    } catch (e) {
      if (e.code === 'second_factor_required') {
        needCode = true; // not an error: the next step
      } else {
        error = e.message;
        // Anything but a wrong code starts over at the password.
        if (e.code !== 'second_factor_invalid') startOver();
      }
    } finally {
      busy = false;
    }
  }
</script>

<main class="wrap">
  <img class="logo" src="/favicon.svg" alt="" width="56" height="56" />
  <div class="kicker" style="text-align:center">Archivist</div>
  <h1>Your personal archive</h1>
  <div class="card">
    {#if signup && mode !== 'forgot'}
      <div class="tabs">
        <button class:sel={mode === 'login'} on:click={() => (mode = 'login')}>Log in</button>
        <button class:sel={mode === 'signup'} on:click={() => (mode = 'signup')}>Sign up</button>
      </div>
    {/if}
    {#if needCode}
      <p class="muted step">
        Enter the six-digit code from your authenticator app for {email}, or one of your recovery
        codes.
      </p>
      <label for="auth-code">Code</label>
      <input
        id="auth-code"
        inputmode="numeric"
        autocomplete="one-time-code"
        maxlength="24"
        bind:value={code}
        use:focus
        on:keydown={(e) => e.key === 'Enter' && code && submit()}
      />
      <button
        class="primary"
        style="width:100%;margin-top:10px"
        disabled={busy || !code}
        on:click={submit}
      >
        Log in
      </button>
      <button
        style="width:100%;margin-top:8px"
        on:click={() => {
          startOver();
          error = '';
        }}
      >
        Back
      </button>
      {#if error}<div class="err">{error}</div>{/if}
    {:else if mode === 'forgot'}
      {#if resetSent}
        <p class="muted step">
          If an account has the address {email}, a mail with a link is on its way. The link works
          once, for 30 minutes. Look in the spam folder too.
        </p>
      {:else}
        <p class="muted step">Enter the email address of your account to get a link by mail.</p>
        <label for="reset-email">Email</label>
        <input
          id="reset-email"
          type="email"
          autocomplete="username"
          bind:value={email}
          placeholder="you@example.com"
          use:focus
          on:keydown={(e) => e.key === 'Enter' && email && requestReset()}
        />
        <button
          class="primary"
          style="width:100%;margin-top:10px"
          disabled={busy || !email}
          on:click={requestReset}
        >
          Send the link
        </button>
        {#if error}<div class="err">{error}</div>{/if}
      {/if}
      <button style="width:100%;margin-top:8px" on:click={leaveReset}>Back to the login</button>
    {:else}
      <label for="auth-email">Email</label>
      <input
        id="auth-email"
        type="email"
        autocomplete="username"
        bind:value={email}
        placeholder="you@example.com"
        on:keydown={(e) => e.key === 'Enter' && submit()}
      />
      <label for="auth-password">
        Password {#if mode === 'signup'}<span class="muted">(min 8 chars)</span>{/if}
      </label>
      <input
        id="auth-password"
        type="password"
        autocomplete={mode === 'signup' ? 'new-password' : 'current-password'}
        bind:value={password}
        placeholder="••••••••"
        on:keydown={(e) => e.key === 'Enter' && submit()}
      />
      <button class="primary" style="width:100%;margin-top:10px" disabled={busy} on:click={submit}>
        {mode === 'login' ? 'Log in' : 'Create account'}
      </button>
      {#if error}<div class="err">{error}</div>{/if}
      {#if reset && mode === 'login'}
        <button
          class="link"
          on:click={() => {
            mode = 'forgot';
            error = '';
          }}
        >
          Forgot your password?
        </button>
      {/if}
      {#if !signup}
        <p class="muted hint">New accounts are created by the operator of this server.</p>
      {/if}
      {#if providers.length || (passkeys && mode === 'login')}
        <div class="or"><span>or</span></div>
      {/if}
      {#if passkeys && mode === 'login'}
        <button class="provider" style="width:100%" disabled={busy} on:click={withPasskey}>
          Log in with a passkey
        </button>
      {/if}
      {#if providers.length}
        {#each providers as p (p.id)}
          <a class="btn provider" href={'/api/auth/oidc/' + encodeURIComponent(p.id) + '/start'}>
            Continue with {p.name}
          </a>
        {/each}
      {/if}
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
  .tabs {
    display: flex;
    gap: 8px;
    margin-bottom: 14px;
  }
  .tabs button {
    flex: 1;
  }
  .tabs button.sel {
    background: var(--accent);
    border-color: var(--accent);
    color: #08111f;
    font-weight: 600;
  }
  label {
    display: block;
    font-size: 12px;
    color: var(--muted);
    margin: 8px 0 4px;
  }
  .step {
    font-size: 13px;
    margin: 0 0 4px;
  }
  .hint {
    font-size: 12px;
    margin: 10px 0 0;
    text-align: center;
  }
  .link {
    display: block;
    margin: 10px auto 0;
    padding: 0;
    border: 0;
    background: none;
    color: var(--muted);
    font-size: 12px;
    text-decoration: underline;
    cursor: pointer;
  }
  .link:hover {
    color: var(--accent);
  }
  .or {
    display: flex;
    align-items: center;
    gap: 10px;
    margin: 14px 0 10px;
    color: var(--muted);
    font-size: 12px;
  }
  .or::before,
  .or::after {
    content: '';
    flex: 1;
    border-top: 1px solid var(--border, #2a3142);
  }
  .provider {
    display: block;
    width: 100%;
    box-sizing: border-box;
    margin-top: 8px;
    padding: 9px 12px;
    text-align: center;
    text-decoration: none;
    border: 1px solid var(--border, #2a3142);
    border-radius: 8px;
    color: inherit;
  }
  .provider:hover {
    border-color: var(--accent);
  }
</style>
