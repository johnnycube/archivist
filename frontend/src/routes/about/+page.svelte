<script>
  // Public page, but the build only shows with a session: the server does not
  // tell anybody else (Header.svelte loads it).
  import { onMount } from 'svelte';
  import { m } from '#lib/paraglide/messages.js';
  import { formatDateTime } from '#lib/i18n.js';
  import { api } from '#lib/api.js';
  import { build, commitUrl, DOCS, REPOSITORY } from '#lib/about.js';
  import Header from '#lib/components/Header.svelte';
  import RichText from '#lib/components/RichText.svelte';

  let user = null;
  let ready = false;
  let failed = ''; // why it is not known whether somebody is logged in

  onMount(async () => {
    try {
      user = await api.me();
    } catch (e) {
      if (e.status !== 401) failed = e.message;
    } finally {
      ready = true;
    }
  });

  async function logout() {
    await api.logout();
    user = null;
  }

  $: info = $build.info;
</script>

<svelte:head><title>{m.about_title()}</title></svelte:head>

{#if user}
  <Header {user} on:logout={logout} />
{:else}
  <header class="top">
    <a class="kicker brand" href="/">
      <img src="/favicon.svg" alt="" width="22" height="22" />Archivist
    </a>
    <span style="flex:1"></span>
    {#if ready}<a href="/">{m.action_log_in()}</a>{/if}
  </header>
{/if}

<main>
  <h1>{m.about_title()}</h1>
  <p class="muted">{m.about_lead()}</p>

  <section class="card">
    <h2>{m.about_build()}</h2>
    {#if !ready}
      <p class="muted">{m.loading()}</p>
    {:else if failed}
      <p role="alert" class="err">{m.about_failed({ error: failed })}</p>
    {:else if !user}
      <p><RichText text={m.about_log_in()} href="/" /></p>
    {:else if info}
      <dl>
        <dt>{m.about_version()}</dt>
        <dd>{info.version}</dd>
        {#if info.commit}
          <dt>{m.about_commit()}</dt>
          <dd>
            {#if commitUrl(info.commit)}
              <a href={commitUrl(info.commit)} target="_blank" rel="noopener noreferrer">
                {info.commit}
              </a>
            {:else}
              {info.commit}
            {/if}
            {#if info.modified}<span class="muted">{m.about_modified()}</span>{/if}
          </dd>
        {/if}
        {#if info.commit_date}
          <dt>{m.about_commit_date()}</dt>
          <dd>
            {formatDateTime(new Date(info.commit_date), {
              dateStyle: 'medium',
              timeStyle: 'short'
            })}
          </dd>
        {/if}
        {#if info.go_version}
          <dt>{m.about_go_version()}</dt>
          <dd>{info.go_version.replace(/^go/, '')}</dd>
        {/if}
        {#if info.platform}
          <dt>{m.about_platform()}</dt>
          <dd>{info.platform}</dd>
        {/if}
      </dl>
    {:else if $build.error}
      <p role="alert" class="err">{m.about_failed({ error: $build.error })}</p>
    {:else}
      <p class="muted">{m.loading()}</p>
    {/if}
  </section>

  <section class="card">
    <h2>{m.about_links()}</h2>
    <ul>
      <li><a href={DOCS} target="_blank" rel="noopener noreferrer">{m.about_docs()}</a></li>
      <li>
        <a href="{REPOSITORY}/releases" target="_blank" rel="noopener noreferrer">
          {m.about_releases()}
        </a>
      </li>
      <li>
        <a href={REPOSITORY} target="_blank" rel="noopener noreferrer">{m.about_source()}</a>
      </li>
      <li>
        <a href="{REPOSITORY}/issues" target="_blank" rel="noopener noreferrer">
          {m.about_report()}
        </a>
      </li>
      <li><a href="/api/openapi.yaml" data-sveltekit-reload>{m.about_api()}</a></li>
    </ul>
    <p class="muted licence">{m.about_licence()}</p>
  </section>
</main>

<style>
  .top {
    display: flex;
    align-items: center;
    gap: 14px;
    padding: 12px 18px;
    border-bottom: 1px solid var(--border);
    position: sticky;
    top: 0;
    background: var(--bg);
    z-index: 5;
  }
  .brand {
    display: flex;
    align-items: center;
    gap: 8px;
    text-decoration: none;
  }
  main {
    max-width: 640px;
    margin: 0 auto;
    padding: 18px;
  }
  h1 {
    font-size: 24px;
    letter-spacing: -0.02em;
    margin: 6px 0 8px;
  }
  h2 {
    font-size: 15px;
    margin: 0 0 10px;
  }
  dl {
    display: grid;
    grid-template-columns: max-content minmax(0, 1fr);
    gap: 8px 18px;
    margin: 0;
  }
  dt {
    color: var(--muted);
  }
  dd {
    margin: 0;
    overflow-wrap: anywhere;
  }
  ul {
    margin: 0;
    padding: 0;
    list-style: none;
  }
  li {
    padding: 4px 0;
  }
  section p {
    margin: 0;
  }
  section .licence {
    margin-top: 10px;
  }
</style>
