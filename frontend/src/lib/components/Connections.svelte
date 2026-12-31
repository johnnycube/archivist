<script>
  import { m } from '#lib/paraglide/messages.js';
  import { formatNumber } from '#lib/i18n.js';
  // The user's connections (the accounts at the sources that imports went
  // into), each with a way to give it another label.
  import { createEventDispatcher, tick } from 'svelte';
  import { api } from '#lib/api.js';
  import { platform } from '#lib/platform.js';
  import { labelChanged, labelProblem, renameError } from '#lib/connections.js';

  export let connections = [];

  const dispatch = createEventDispatcher();
  let editing = ''; // the id of the connection whose label is being typed
  let label = '';
  let saving = false;
  let err = '';

  $: current = connections.find((c) => c.id === editing) || null;
  $: problem = current ? labelProblem(label, current, connections) : '';

  // One rename at a time: while one is on its way no other form opens, so
  // its answer is said where it belongs.
  async function edit(c) {
    if (saving) return;
    editing = c.id;
    label = c.label;
    err = '';
    await tick();
    const field = document.getElementById('conn-label-' + c.id);
    field?.focus();
    field?.select();
  }

  async function stop(id) {
    editing = '';
    err = '';
    await tick();
    document.getElementById('conn-rename-' + id)?.focus();
  }

  async function save() {
    if (!current || saving || problem) return;
    const id = current.id;
    if (!labelChanged(label, current)) return stop(id);
    saving = true;
    err = '';
    let renamed;
    try {
      renamed = await api.renameConnection(id, label.trim());
    } catch (e) {
      err = renameError(e);
      return;
    } finally {
      saving = false;
    }
    dispatch('renamed', renamed);
    await stop(id); // after saving ended: the button it focuses is enabled again
  }
</script>

<div class="card">
  <h2>{m.connections_title()}</h2>
  {#if !connections.length}
    <div class="muted">{m.connections_none()}</div>
  {:else}
    <ul>
      {#each connections as c (c.id)}
        <li>
          {#if editing === c.id}
            <form
              on:submit|preventDefault={save}
              on:keydown={(e) => e.key === 'Escape' && !e.isComposing && !saving && stop(c.id)}
            >
              <label for="conn-label-{c.id}">
                {m.connections_new_label({
                  connection: `${platform(c.source).label} / ${c.label}`
                })}
              </label>
              <div class="row">
                <input
                  id="conn-label-{c.id}"
                  bind:value={label}
                  autocomplete="off"
                  aria-invalid={problem || err ? 'true' : undefined}
                  aria-describedby={problem || err ? 'conn-problem-' + c.id : undefined}
                  on:input={() => (err = '')}
                />
                <button type="submit" disabled={saving || !!problem}>{m.action_save()}</button>
                <button type="button" disabled={saving} on:click={() => stop(c.id)}>
                  {m.action_cancel()}
                </button>
              </div>
              {#if problem || err}
                <div class="err" id="conn-problem-{c.id}" role="alert">{problem || err}</div>
              {/if}
            </form>
          {:else}
            <span class="name">
              <span class="src">{platform(c.source).label}</span>
              <span class="label">{c.label}</span>
            </span>
            <span class="muted n">
              {m.count_events({ count: c.events, shown: formatNumber(c.events) })}
            </span>
            <button
              id="conn-rename-{c.id}"
              type="button"
              aria-label={m.connections_rename({
                connection: `${platform(c.source).label} / ${c.label}`
              })}
              disabled={saving}
              on:click={() => edit(c)}
            >
              {m.action_rename()}
            </button>
          {/if}
        </li>
      {/each}
    </ul>
    <p class="muted hint">
      {m.connections_note()}
    </p>
  {/if}
</div>

<style>
  h2 {
    font-size: 13px;
    text-transform: uppercase;
    letter-spacing: 0.04em;
    color: var(--muted);
    margin: 0 0 8px;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  li {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 6px 0;
    border-bottom: 1px solid var(--border);
  }
  li:last-child {
    border-bottom: 0;
  }
  .name {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .src {
    color: var(--muted);
    margin-right: 6px;
  }
  .n {
    white-space: nowrap;
    font-size: 12px;
  }
  button {
    font-size: 12px;
    padding: 3px 9px;
  }
  form {
    flex: 1;
    min-width: 0;
  }
  label {
    display: block;
    font-size: 12px;
    color: var(--muted);
    margin-bottom: 4px;
    overflow-wrap: anywhere;
  }
  .row {
    display: flex;
    gap: 6px;
  }
  .row input {
    flex: 1;
    min-width: 0;
  }
  .hint {
    font-size: 12px;
    margin: 8px 0 0;
  }
</style>
