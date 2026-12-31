<script>
  import { m } from '#lib/paraglide/messages.js';
  import { formatNumber, formatTime } from '#lib/i18n.js';
  // One collapsed run of repetitive events (same source, type and category,
  // consecutive in time), as the server returns it on a collapsed page:
  // "▶ 37 tracks played · Spotify · 14:02–15:10" plus up to three sample
  // titles. The members are NOT in the payload; expanding fetches them from
  // the plain endpoint, bounded by the run's own time span, and renders them
  // in place. The parent owns the expanded state and keyboard selection so
  // j/k and scroll restoration keep working across clusters.
  import { createEventDispatcher } from 'svelte';
  import { categoryName } from '#lib/categories.js';
  import EventCard from './EventCard.svelte';
  import { api } from '#lib/api.js';
  import { platform } from '#lib/platform.js';

  // {source_id, type, category, count, first_at, last_at, sample_titles,
  // first_id, last_id}; first_* is the newest member, last_* the oldest.
  export let cluster;
  export let id; // the parent's stable id for this cluster
  export let expanded = false;
  export let selectedId = ''; // keyboard selection: the cluster id or one of its member ids
  export let filterQS = ''; // the user's non-date filters (q, …): members must satisfy them too

  const dispatch = createEventDispatcher();

  // Members per fetch. The server caps a page at 500 events; a run longer than
  // this shows a "show more" step instead of thousands of cards at once.
  const PAGE = 200;

  // "37 tracks played" for the known high-volume types; anything else falls
  // back to the type's tail ("37 vote.up events"), which is still exact.
  const COUNTS = {
    'spotify.play': (n) => m.count_tracks_played(n),
    'spotify.search': (n) => m.count_searches(n),
    'google.youtube.watch': (n) => m.count_videos_watched(n),
    'google.youtube.search': (n) => m.count_searches(n),
    'tiktok.watch': (n) => m.count_videos_watched(n),
    'google.chrome.visit': (n) => m.count_pages_visited(n),
    'google.location.point': (n) => m.count_location_points(n)
  };
  function describe(type, count) {
    const n = { count, shown: formatNumber(count) };
    if (Object.hasOwn(COUNTS, type)) return COUNTS[type](n);
    return m.count_events_of_type({ ...n, type: type.split('.').slice(1).join('.') || type });
  }

  const fmtT = (iso) => formatTime(iso);
  const isUndated = (iso) => !iso || iso.startsWith('0001');

  $: p = platform(cluster.source_id);
  $: n = cluster.count;
  $: what = describe(cluster.type, n);
  $: dated = !isUndated(cluster.first_at);
  // members run newest → oldest, so the visible range is last → first
  $: span = dated
    ? n > 1 && cluster.last_at !== cluster.first_at
      ? `${fmtT(cluster.last_at)} – ${fmtT(cluster.first_at)}`
      : fmtT(cluster.first_at)
    : '';
  $: samples = (cluster.sample_titles || []).filter(Boolean);

  const toggle = () => dispatch('toggle', id);

  // ---- members ----
  let evs = []; // loaded members, newest → oldest
  let next = ''; // cursor after the last loaded member ("" = none / not started)
  let loading = false;
  let error = '';
  let loadedFor = ''; // the run (first_id..last_id) evs belong to

  $: runKey = cluster.first_id + '..' + cluster.last_id;
  $: remaining = Math.max(0, n - evs.length);
  $: if (expanded && loadedFor !== runKey && !loading) load(true);

  // A member lies within the run's span in timeline order (occurred_at desc,
  // id desc). The query is already bounded by the span; this only drops
  // neighbours that share a boundary timestamp.
  function inRun(ev) {
    if (!dated) return ev.id <= cluster.first_id && ev.id >= cluster.last_id;
    const t = Date.parse(ev.occurred_at);
    const f = Date.parse(cluster.first_at);
    const l = Date.parse(cluster.last_at);
    if (t > f || t < l) return false;
    if (t === f && ev.id > cluster.first_id) return false;
    if (t === l && ev.id < cluster.last_id) return false;
    return true;
  }

  async function load(fresh) {
    if (fresh) {
      // the run grew (a page merged into it): refetch from its top
      evs = [];
      next = '';
      loadedFor = runKey;
    }
    loading = true;
    error = '';
    try {
      const q = new URLSearchParams(filterQS);
      q.set('source', cluster.source_id);
      q.set('type', cluster.type);
      q.set('category', cluster.category);
      if (dated) {
        q.set('from', cluster.last_at); // inclusive RFC 3339 bounds
        q.set('to', cluster.first_at);
      } else if (!next) {
        // undated events form the timeline's tail; start at its top
        q.set('cursor', api.undatedCursor);
      }
      if (next) q.set('cursor', next);
      q.set('limit', String(Math.min(PAGE, Math.max(1, n - evs.length))));
      const d = await api.events(q.toString());
      const got = (d.events || []).filter(inRun);
      const seen = new Set(evs.map((e) => e.id));
      evs = evs.concat(got.filter((e) => !seen.has(e.id)));
      const atEnd = evs.length >= n || got.some((e) => e.id === cluster.last_id) || !d.next_cursor;
      next = atEnd ? '' : d.next_cursor;
      dispatch('members', { id, events: evs });
    } catch (e) {
      error = e.message || m.cluster_failed();
    } finally {
      loading = false;
    }
  }
</script>

<div
  class="cl"
  class:expanded
  class:selected={selectedId === id}
  style="--src:{p.color}"
  data-eid={id}
>
  <button class="hd" type="button" aria-expanded={expanded} on:click={toggle}>
    <span class="caret" aria-hidden="true">{expanded ? '▼' : '▶'}</span>
    <span class="glyph" aria-hidden="true">{p.glyph}</span>
    <span class="count">{what}</span>
    <span class="sep">·</span>
    <span class="src">{p.label}</span>
    {#if span}<span class="sep">·</span><span class="mono">{span}</span>{/if}
    <span class="mono dim">{cluster.type}</span>
    <span class="grow"></span>
    <span class="badge cat-{cluster.category || 'other'}">
      {categoryName(cluster.category || 'other')}
    </span>
  </button>
  {#if !expanded && samples.length}
    <div class="samples">
      {#each samples as t, i (i)}<span class="smp">{t}</span>{/each}
      {#if n > samples.length}<span class="more mono">…</span>{/if}
    </div>
  {/if}
  {#if expanded}
    <div class="kids">
      {#each evs as ev (ev.id)}
        <EventCard event={ev} selected={selectedId === ev.id} on:open />
      {/each}
      {#if loading}
        <div class="state mono" role="status">
          {evs.length
            ? m.cluster_loading_more({ count: remaining, shown: formatNumber(remaining) })
            : m.cluster_loading({ events: what })}
        </div>
      {:else if error}
        <div class="state mono err" role="alert">
          {m.cluster_members_failed({ reason: error })} ·
          <button class="lnk" on:click={() => load(!evs.length)}>{m.cluster_retry()}</button>
        </div>
      {:else if next && remaining > 0}
        <button class="fold" on:click={() => load(false)}>
          ▼ {m.cluster_show_more({
            count: Math.min(PAGE, remaining),
            shown: formatNumber(Math.min(PAGE, remaining))
          })} · {m.cluster_remaining({ count: remaining, shown: formatNumber(remaining) })}
        </button>
      {:else if !evs.length}
        <div class="state mono">{m.cluster_no_match()}</div>
      {/if}
      <button class="fold" on:click={toggle}>
        ▲ {m.cluster_collapse({ events: what })}
      </button>
    </div>
  {/if}
</div>

<style>
  .cl {
    position: relative;
    background: color-mix(in srgb, var(--panel) 72%, var(--bg));
    border: 1px solid var(--border);
    border-left: 3px solid var(--src);
    border-radius: 12px;
    margin-bottom: 8px;
    /* two offset shadow edges: a stack of cards */
    box-shadow:
      0 3px 0 -1px var(--border),
      0 6px 0 -2px color-mix(in srgb, var(--border) 60%, var(--bg));
  }
  .cl.expanded {
    background: transparent;
    box-shadow: none;
  }
  .cl.selected .hd,
  .hd:focus-visible {
    border-radius: 10px;
    box-shadow: 0 0 0 2px color-mix(in srgb, var(--src) 35%, transparent);
  }
  .hd:focus-visible {
    outline: 2px solid color-mix(in srgb, var(--src) 60%, white);
    outline-offset: 1px;
  }
  .hd {
    width: 100%;
    border: 0;
    background: none;
    color: inherit;
    text-align: left;
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
    padding: 9px 14px;
    cursor: pointer;
    min-width: 0;
    user-select: none;
  }
  .hd:hover {
    background: color-mix(in srgb, var(--src) 6%, transparent);
    border-radius: 10px;
  }
  .caret {
    color: var(--muted);
    font-size: 10px;
    width: 10px;
    flex-shrink: 0;
  }
  .glyph {
    flex-shrink: 0;
    width: 20px;
    height: 20px;
    border-radius: 50%;
    text-align: center;
    font:
      700 10.5px/18px ui-monospace,
      Menlo,
      monospace;
    color: var(--src);
    background: color-mix(in srgb, var(--src) 16%, var(--panel2));
    border: 1px solid color-mix(in srgb, var(--src) 45%, transparent);
  }
  .count {
    font-weight: 600;
  }
  .src {
    color: color-mix(in srgb, var(--src) 60%, white);
    font-weight: 600;
    font-size: 12.5px;
  }
  .sep {
    color: var(--muted);
  }
  .mono {
    font-family: ui-monospace, Menlo, monospace;
    font-size: 11.5px;
    color: var(--muted);
  }
  .dim {
    opacity: 0.75;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .grow {
    flex: 1;
  }
  .samples {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 10px;
    padding: 0 14px 10px 46px;
    color: var(--muted);
    font-size: 12.5px;
    min-width: 0;
  }
  .smp {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    max-width: 100%;
  }
  .smp + .smp::before {
    content: '· ';
    opacity: 0.6;
  }
  .more {
    opacity: 0.8;
  }
  .kids {
    padding: 6px 0 2px 18px;
    border-left: 1px dashed color-mix(in srgb, var(--src) 40%, var(--border));
    margin-left: 18px;
  }
  .state {
    padding: 8px 12px 10px;
    letter-spacing: 0.06em;
  }
  .state.err {
    color: var(--danger);
  }
  .lnk {
    border: 0;
    background: transparent;
    padding: 0;
    color: var(--accent);
    font: inherit;
    text-decoration: underline;
    cursor: pointer;
  }
  .fold {
    width: 100%;
    font-family: ui-monospace, Menlo, monospace;
    font-size: 11px;
    letter-spacing: 0.06em;
    color: var(--muted);
    background: transparent;
    padding: 6px 10px;
    margin-bottom: 6px;
  }
  .fold:hover {
    color: var(--ink);
  }
  @media (max-width: 900px) {
    .dim {
      display: none;
    }
    .samples {
      padding-left: 14px;
    }
  }
</style>
