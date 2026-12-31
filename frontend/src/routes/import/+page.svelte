<script>
  import { m } from '#lib/paraglide/messages.js';
  import { formatDateTime, formatNumber } from '#lib/i18n.js';
  import { onMount, onDestroy } from 'svelte';
  import { api } from '#lib/api.js';
  import Login from '#lib/components/Login.svelte';
  import Header from '#lib/components/Header.svelte';
  import ImportForm from '#lib/components/ImportForm.svelte';
  import RichText from '#lib/components/RichText.svelte';
  import Connections from '#lib/components/Connections.svelte';

  let user = null;
  let ready = false;
  let jobs = [];
  let sources = [];
  let timer = null;

  onMount(async () => {
    try {
      user = await api.me();
      await Promise.all([refreshJobs(), loadSources()]);
    } catch {
      user = null;
    } finally {
      ready = true;
    }
  });
  onDestroy(() => clearTimeout(timer));

  async function loadSources() {
    const d = await api.sources();
    sources = d.sources || [];
  }

  // The connections change with the imports: one that ran created its own,
  // a deleted one may have emptied it. A list that cannot be read stays.
  // Only the answer to the latest question counts: one asked before a
  // rename may arrive after the one asked after it.
  let connections = [];
  let asked = 0;
  async function loadConnections() {
    const mine = ++asked;
    try {
      const list = (await api.connections()).connections || [];
      if (mine === asked) connections = list;
    } catch {
      /* the imports are what this page is for */
    }
  }

  async function refreshJobs() {
    const d = await api.imports();
    jobs = d.jobs || [];
    loadConnections();
    clearTimeout(timer);
    // Keep polling while the background worker is busy.
    if (jobs.some((j) => j.status === 'queued' || j.status === 'running')) {
      timer = setTimeout(refreshJobs, 1200);
    }
  }

  async function onAuthed(e) {
    user = e.detail;
    await Promise.all([refreshJobs(), loadSources()]);
  }
  async function logout() {
    await api.logout();
    user = null;
    jobs = [];
  }

  let actionErr = '';

  async function reprocess(j) {
    actionErr = '';
    try {
      await api.reprocessImport(j.id);
      await refreshJobs();
    } catch (e) {
      actionErr = e.message;
    }
  }

  // The coverage report as an issue wants it: counts, event types and the names
  // of unrecognised files — no content of the archive.
  let copied = '';
  async function copyReport(j) {
    const report = {
      source: j.source,
      status: j.status,
      error: j.error || undefined,
      parts: j.parts,
      coverage: j.coverage
    };
    try {
      await navigator.clipboard.writeText(JSON.stringify(report, null, 2));
      copied = j.id;
      setTimeout(() => (copied = copied === j.id ? '' : copied), 2000);
    } catch (e) {
      actionErr = m.import_copy_failed({ reason: e.message });
    }
  }

  async function cancel(j) {
    if (
      j.status === 'running' &&
      !confirm(m.import_stop_question({ source: j.source }) + '\n\n' + m.import_stop_note())
    )
      return;
    actionErr = '';
    try {
      await api.cancelImport(j.id);
      await refreshJobs();
    } catch (e) {
      actionErr = e.message;
    }
  }

  async function remove(j) {
    const what = j.status === 'done' ? m.import_delete_done() : m.import_delete_other();
    if (!confirm(`${m.import_delete_question({ source: j.source })}\n\n${what}`)) return;
    actionErr = '';
    try {
      await api.deleteImport(j.id);
      await refreshJobs();
    } catch (e) {
      actionErr = e.message;
    }
  }

  // A state this page does not know (a newer server) is shown as it is.
  const STATUS = {
    queued: () => m.import_status_queued(),
    running: () => m.import_status_running(),
    done: () => m.import_status_done(),
    error: () => m.import_status_error()
  };
  const statusName = (s) => (Object.hasOwn(STATUS, s) ? STATUS[s]() : s);

  const fmtDate = (s) => (s ? formatDateTime(s) : '');
  // new · already archived[ · superseded removed] · mapped, generic
  const coverageLine = (c) =>
    [
      m.import_new({ count: c.new || 0, shown: formatNumber(c.new || 0) }),
      m.import_known({ count: c.reimported || 0, shown: formatNumber(c.reimported || 0) }),
      c.superseded &&
        m.import_superseded({ count: c.superseded, shown: formatNumber(c.superseded) }),
      `${m.import_mapped({ count: c.mapped || 0, shown: formatNumber(c.mapped || 0) })}, ${m.import_generic({ count: c.generic || 0, shown: formatNumber(c.generic || 0) })}`
    ]
      .filter(Boolean)
      .join(' · ');
  const pct = (j) => (j.bytes_total ? Math.floor((j.bytes_done / j.bytes_total) * 100) : 0);
</script>

{#if !ready}
  <div class="center muted">{m.loading()}</div>
{:else if !user}
  <Login on:authed={onAuthed} />
{:else}
  <Header {user} on:logout={logout} />

  <main>
    <h1 class="vh">{m.nav_import()}</h1>
    <div class="grid">
      <section>
        <ImportForm on:queued={refreshJobs} on:imported={refreshJobs} />

        <div class="card">
          <h2>{m.import_sources()}</h2>
          <ul class="srcs">
            {#each sources as s}
              <li>
                <strong>{s.display_name}</strong> <span class="type">{s.id}</span> — {m.count_event_types(
                  { count: s.event_types.length, shown: formatNumber(s.event_types.length) }
                )}
              </li>
            {/each}
          </ul>
          <p class="muted hint">
            <RichText text={m.import_note({ type: '<source>.unknown' })} />
          </p>
        </div>
      </section>

      <section>
        <Connections {connections} on:renamed={refreshJobs} />
        <div class="card">
          <h2>{m.import_recent()}</h2>
          {#if actionErr}<div class="err">{actionErr}</div>{/if}
          {#if !jobs.length}
            <div class="muted">{m.import_none()}</div>
          {:else}
            <table>
              <thead>
                <tr>
                  <th>{m.import_when()}</th><th>{m.import_source()}</th><th>
                    {m.import_label_short()}
                  </th><th>{m.import_status()}</th><th>{m.import_events()}</th><th></th>
                </tr>
              </thead>
              <tbody>
                {#each jobs as j (j.id)}
                  <tr>
                    <td class="muted">{fmtDate(j.created_at)}</td>
                    <td>
                      {j.source}{#if j.parts > 1}<div class="muted detail">
                          {m.count_parts({ count: j.parts, shown: formatNumber(j.parts) })}
                        </div>{/if}
                    </td>
                    <td class="muted">{j.label}</td>
                    <td>
                      <span class="badge st-{j.status}">{statusName(j.status)}</span>
                      {#if j.error}<div class="err">{j.error}</div>{/if}
                    </td>
                    <td>
                      {#if j.status === 'done'}
                        {formatNumber(j.saved)}
                        {#if j.coverage}
                          <div class="muted detail">
                            {coverageLine(j.coverage)}
                          </div>
                        {/if}
                      {:else if j.status === 'running'}
                        {formatNumber(j.saved)}
                        {#if j.cancel_requested}<div class="muted detail">
                            {m.import_stopping()}
                          </div>{/if}
                        <div class="bar"><div style="width:{pct(j)}%"></div></div>
                        <div class="muted detail">{m.import_read({ percent: pct(j) })}</div>
                      {:else}
                        <span class="muted">—</span>
                      {/if}
                    </td>
                    <td class="actions">
                      {#if j.coverage || j.error}
                        <button title={m.import_copy_note()} on:click={() => copyReport(j)}>
                          {copied === j.id ? m.action_copied() : m.import_copy()}
                        </button>
                      {/if}
                      {#if j.status === 'done' || j.status === 'error'}
                        <button title={m.import_reprocess_note()} on:click={() => reprocess(j)}>
                          {m.action_reprocess()}
                        </button>
                      {/if}
                      {#if (j.status === 'queued' || j.status === 'running') && !j.cancel_requested}
                        <button title={m.import_stop()} on:click={() => cancel(j)}>
                          {m.action_cancel()}
                        </button>
                      {/if}
                      {#if j.status !== 'running'}
                        <button class="del" on:click={() => remove(j)}>{m.action_delete()}</button>
                      {/if}
                    </td>
                  </tr>
                {/each}
              </tbody>
            </table>
          {/if}
        </div>
      </section>
    </div>
  </main>
{/if}

<style>
  .center {
    text-align: center;
    margin-top: 20vh;
  }
  main {
    padding: 18px;
    max-width: 1100px;
    margin: 0 auto;
  }
  .grid {
    display: grid;
    grid-template-columns: 340px 1fr;
    gap: 18px;
    align-items: start;
  }
  @media (max-width: 900px) {
    .grid {
      grid-template-columns: 1fr;
    }
  }
  h2 {
    font-size: 13px;
    text-transform: uppercase;
    letter-spacing: 0.04em;
    color: var(--muted);
    margin: 0 0 8px;
  }
  .srcs {
    margin: 0;
    padding-left: 18px;
  }
  .srcs li {
    margin: 4px 0;
  }
  .hint {
    font-size: 13px;
    margin: 10px 0 0;
  }
  table {
    width: 100%;
    border-collapse: collapse;
    font-size: 14px;
  }
  th {
    text-align: left;
    color: var(--muted);
    font-size: 12px;
    text-transform: uppercase;
    letter-spacing: 0.04em;
    padding: 6px 8px;
    border-bottom: 1px solid var(--border);
  }
  td {
    padding: 8px;
    border-bottom: 1px solid var(--border);
    vertical-align: top;
  }
  .detail {
    font-size: 12px;
    margin-top: 2px;
  }
  tbody tr:last-child td {
    border-bottom: none;
  }
  .bar {
    height: 5px;
    border-radius: 999px;
    background: var(--chip);
    margin-top: 5px;
    overflow: hidden;
    min-width: 90px;
  }
  .bar div {
    height: 100%;
    background: var(--accent);
    border-radius: 999px;
    transition: width 0.4s;
  }
  .actions {
    white-space: nowrap;
    text-align: right;
  }
  .actions button {
    font-size: 12px;
    padding: 3px 9px;
    margin-left: 4px;
  }
  .actions .del:hover {
    border-color: var(--danger);
    color: var(--danger);
  }
  .st-done {
    color: var(--accent2);
  }
  .st-error {
    color: var(--danger);
  }
  .st-running,
  .st-queued {
    color: var(--warn);
  }
</style>
