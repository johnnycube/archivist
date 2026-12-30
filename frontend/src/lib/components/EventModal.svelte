<script>
  import { isImage, mediaUrl, externalUrl, attachmentName } from '#lib/media.js';
  import { safeHref } from '#lib/url.js';
  import { createEventDispatcher } from 'svelte';
  import { platform } from '#lib/platform.js';
  import { api } from '#lib/api.js';
  import { applyAnnotation, changed, noteProblem } from '#lib/annotations.js';
  import { hasThread } from '#lib/threads.js';
  import { tagProblem, withTag, withoutTag } from '#lib/tags.js';
  export let event;
  // The timeline already shows this event's conversation: no button to it.
  export let inThread = false;
  // The account's tags ([{tag, events}]), offered while typing one.
  export let knownTags = [];
  const dispatch = createEventDispatcher();

  // What the user adds: a star and a note. The form starts from the event
  // each time another one is opened.
  let favourite = false;
  let note = '';
  let saving = false;
  let noteError = '';
  // The form follows the event that is open, not every update of it:
  // typing must survive a re-render of the page behind.
  const shown = { id: '' };
  function sync(ev) {
    const id = ev ? ev.id : '';
    if (id === shown.id) return;
    shown.id = id;
    favourite = !!ev?.favourite;
    note = ev?.note || '';
    noteError = '';
    newTag = '';
    tagError = '';
  }
  $: sync(event);
  $: dirty = changed(event, favourite, note);

  // send(ev, change) saves one part and puts the server's answer — the whole
  // annotation, also what another tab changed meanwhile — on ev: the event
  // that was open when it started, whatever is open when the answer comes.
  async function send(ev, change, part = 'note') {
    saving = true;
    try {
      const a = await api.annotate(ev.id, change);
      applyAnnotation(ev, a);
      dispatch('annotated', ev);
      return a;
    } catch (e) {
      // Beside the field it is about.
      if (shown.id !== ev.id) return null;
      if (part === 'tags') tagError = e.message;
      else noteError = e.message;
      return null;
    } finally {
      saving = false;
    }
  }

  // The star sends the star and nothing else: the note on the server and
  // the one being typed are not its business.
  async function toggleStar() {
    const ev = event;
    const a = await send(ev, { favourite: !favourite });
    if (a && shown.id === ev.id) favourite = !!a.favourite;
  }

  // Tags are saved one change at a time, as the whole set the event then
  // has; the list shown is the event's own, which the answer updates.
  let newTag = '';
  let tagError = '';
  async function setTags(ev, tags) {
    tagError = '';
    const a = await send(ev, { tags }, 'tags');
    return !!a;
  }
  async function addTag() {
    const ev = event;
    if (saving || !newTag.trim()) return;
    tagError = tagProblem(newTag, ev.tags || []);
    if (tagError) return;
    if ((await setTags(ev, withTag(ev.tags, newTag))) && shown.id === ev.id) newTag = '';
  }
  function tagKey(e) {
    // Enter and the comma end a tag; a comma is never part of one.
    // Not while an input method composes: its Enter confirms a character.
    if (e.isComposing || (e.key !== 'Enter' && e.key !== ',')) return;
    e.preventDefault();
    addTag();
  }

  async function saveNote() {
    noteError = noteProblem(note);
    if (noteError) return;
    const ev = event;
    const a = await send(ev, { note });
    if (a && shown.id === ev.id) {
      note = a.note || '';
      favourite = !!a.favourite;
    }
  }

  // Leaving with a note that was typed and not saved asks first.
  function mayLeave() {
    return (
      !dirty ||
      (event?.note || '') === note.trim() ||
      confirm('Discard the note you have not saved?')
    );
  }
  function close() {
    if (mayLeave()) dispatch('close');
  }
  // Opens the element as a modal dialog for as long as it is in the page.
  // The browser gives the focus back only when the dialog is closed while it
  // is still in the page; here it leaves the page, so the action does it.
  let gone = false; // the dialog left the page: its late close event is no news
  function modal(node) {
    gone = false;
    const opener = document.activeElement;
    const id = event?.id;
    node.showModal();
    // Start at the title, not at the first control: that is the favourite
    // toggle, and a held Enter would switch it.
    node.querySelector('#ev-title')?.focus();
    return {
      destroy() {
        gone = true;
        if (node.open) node.close();
        // Opened with the keyboard shortcut, or the list was loaded again
        // behind the dialog: the event's own card, if it is still there.
        const back =
          opener?.isConnected && opener !== document.body
            ? opener
            : document.querySelector(`[data-eid="${CSS.escape(id || '')}"] .open`);
        back?.focus();
      }
    };
  }
  function showThread() {
    if (mayLeave()) dispatch('thread', event);
  }

  $: cat = event?.category || 'other';
  $: p = platform(event?.source_id);
  let imgBroken = false;
  $: if (event) imgBroken = false; // reset per event
  $: meta = event
    ? {
        source: event.source_id,
        external_id: event.external_id,
        thread: event.thread_external_id,
        parent: event.parent_external_id,
        metadata: event.metadata
      }
    : {};
  $: when =
    event?.occurred_at && !event.occurred_at.startsWith('0001')
      ? new Date(event.occurred_at).toLocaleString()
      : 'undated';
</script>

<!-- Escape is taken at the window, wherever the focus is: a key press that is
     cancelled here never becomes the browser's own request to close, which a
     second time would not ask before a typed note is discarded. -->
<svelte:window
  on:keydown={(e) => e.key === 'Escape' && !e.isComposing && event && (e.preventDefault(), close())}
/>

{#if event}
  <!-- A native modal dialog: the browser keeps the focus inside it, makes the
       page behind it inert and gives the focus back to the card on close.
       A click on the backdrop lands on the dialog element itself. Should the
       browser close it all the same, on:close keeps the page in step. -->
  <dialog
    class="modal"
    use:modal
    aria-labelledby="ev-title"
    style="--src:{p.color}"
    on:cancel={(e) => (e.preventDefault(), close())}
    on:close={() => gone || dispatch('close')}
    on:click|self={() => close()}
  >
    <div class="card inner">
      <div class="row" style="gap:8px">
        <span class="chip">{p.label}</span>
        <span class="badge cat-{cat}">{cat}</span>
        <span class="type">{event.type}</span>
        <span style="flex:1"></span>
        <button
          class="starbtn"
          class:on={favourite}
          disabled={saving}
          aria-pressed={favourite}
          title={favourite ? 'Remove from your favourites' : 'Mark as a favourite'}
          on:click={toggleStar}
        >
          {favourite ? '★' : '☆'} Favourite
        </button>
      </div>
      <h2 id="ev-title" tabindex="-1">{event.title || '(no title)'}</h2>
      <div class="muted">{event.actor ? 'by ' + event.actor + ' · ' : ''}{when}</div>
      {#if event.media && event.media.length}
        {#if isImage(event.media[0]) && mediaUrl(event, 0) && !imgBroken}
          <img
            class="mimg"
            src={mediaUrl(event, 0)}
            alt="attached media"
            on:error={() => (imgBroken = true)}
          />
        {/if}
        <ul class="files">
          {#each event.media as m, i}
            {#if !isImage(m) || i > 0 || !mediaUrl(event, 0) || imgBroken}
              <li>
                {#if mediaUrl(event, i) || externalUrl(event, i)}
                  <a
                    href={mediaUrl(event, i) || externalUrl(event, i)}
                    target="_blank"
                    rel="noopener noreferrer"
                  >
                    📎 {attachmentName(m)}
                  </a>{#if !mediaUrl(event, i)}
                    <span class="muted">(external link)</span>{/if}
                {:else}
                  📎 {attachmentName(m)} <span class="muted">(not stored)</span>
                {/if}{#if m.mime}
                  <span class="muted">({m.mime})</span>{/if}
              </li>
            {/if}
          {/each}
        </ul>
      {/if}
      {#if event.body}<div class="body">{event.body}</div>{/if}
      {#if event.targets && event.targets.length}
        <div class="tgt">
          → {event.targets[0].relation}
          {#if event.targets[0].target_url}
            {#if safeHref(event.targets[0].target_url)}
              <a
                href={safeHref(event.targets[0].target_url)}
                target="_blank"
                rel="noopener noreferrer"
              >
                {event.targets[0].target_url}
              </a>
            {:else}
              <span>{event.targets[0].target_url}</span>
            {/if}
          {:else}
            {event.targets[0].target_external_id || ''}
          {/if}
        </div>
      {/if}
      <div class="mytags">
        <label for="ev-tag">Your tags</label>
        <div class="taglist">
          {#each event.tags || [] as tag (tag)}
            <span class="tag">
              {tag}<button
                class="x"
                disabled={saving}
                aria-label={'Remove the tag ' + tag}
                title="Remove this tag"
                on:click={() => setTags(event, withoutTag(event.tags, tag))}
              >
                ×
              </button>
            </span>
          {/each}
          <input
            id="ev-tag"
            list="ev-known-tags"
            bind:value={newTag}
            on:keydown={tagKey}
            placeholder="Add a tag, then Enter"
            autocomplete="off"
          />
          <datalist id="ev-known-tags">
            {#each knownTags as t (t.tag)}<option value={t.tag}></option>{/each}
          </datalist>
          <button disabled={saving || !newTag.trim()} on:click={addTag}>Add</button>
        </div>
        {#if tagError}<div class="err" style="margin:4px 0 0">{tagError}</div>{/if}
      </div>
      <div class="mynote">
        <label for="ev-note">Your note</label>
        <textarea
          id="ev-note"
          rows="3"
          bind:value={note}
          disabled={saving}
          placeholder="Only you see this. It is not part of the imported data."></textarea>
        <div class="row" style="gap:8px">
          <button class="primary" disabled={saving || !dirty} on:click={saveNote}>
            Save the note
          </button>
          {#if noteError}<span class="err" style="margin:0">{noteError}</span>{/if}
        </div>
      </div>
      <pre>{JSON.stringify(meta, null, 2)}</pre>
      <div class="row" style="justify-content:flex-end">
        {#if hasThread(event) && !inThread}
          <button on:click={showThread} title="Show only the events of this conversation">
            Show the conversation
          </button>
        {/if}
        <button on:click={() => close()}>Close</button>
      </div>
    </div>
  </dialog>
{/if}

<style>
  .starbtn {
    font-size: 12px;
    padding: 3px 10px;
  }
  .starbtn.on {
    color: #f5c451;
    border-color: #f5c451;
  }
  .mytags {
    margin: 14px 0 0;
  }
  .taglist {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
  }
  .taglist input {
    flex: 1 1 140px;
    min-width: 120px;
    font: inherit;
  }
  .tag {
    display: inline-flex;
    align-items: center;
    gap: 2px;
    padding: 2px 4px 2px 9px;
    border-radius: 999px;
    background: var(--chip);
    border: 1px solid var(--border);
    font-size: 12.5px;
    overflow-wrap: anywhere;
  }
  .tag .x {
    border: 0;
    background: none;
    color: var(--muted);
    padding: 0 5px;
    font-size: 14px;
    line-height: 1;
    cursor: pointer;
  }
  .tag .x:hover {
    color: var(--danger);
  }
  .mynote {
    margin: 14px 0 10px;
  }
  .mytags label,
  .mynote label {
    display: block;
    font-size: 12px;
    color: var(--muted);
    margin-bottom: 4px;
  }
  .mynote textarea {
    width: 100%;
    box-sizing: border-box;
    resize: vertical;
    font: inherit;
    margin-bottom: 6px;
  }
  .modal {
    max-width: min(640px, calc(100vw - 40px));
    width: 100%;
    padding: 0;
    border: 0;
    border-radius: 14px;
    background: none;
    color: var(--ink);
    overflow: visible;
  }
  .modal::backdrop {
    background: rgba(0, 0, 0, 0.55);
  }
  /* The card scrolls, not the dialog: a click on the scrollbar is then no
     click on the backdrop. */
  .inner {
    max-height: 82vh;
    overflow: auto;
    margin: 0;
    border-top: 3px solid var(--src);
  }
  /* The source's colour is picked for marks, not for text: lighten it for
     the label so that it reads on its own tint (LinkedIn's blue did not). */
  .chip {
    font-size: 11px;
    font-weight: 600;
    padding: 2px 8px;
    border-radius: 999px;
    color: color-mix(in srgb, var(--src) 55%, white);
    border: 1px solid color-mix(in srgb, var(--src) 45%, transparent);
    background: color-mix(in srgb, var(--src) 14%, transparent);
  }
  h2 {
    margin: 8px 0;
    font-size: 18px;
  }
  h2:focus {
    outline: none; /* focused by the dialog on opening, never by Tab */
  }
  .body {
    white-space: pre-wrap;
    margin: 12px 0;
  }
  .files {
    list-style: none;
    padding: 0;
    margin: 6px 0 0;
    font-size: 13px;
  }
  .files li {
    margin: 2px 0;
  }
  .files a {
    color: inherit;
  }
  .mimg {
    width: 100%;
    max-height: 280px;
    object-fit: cover;
    border-radius: 10px;
    margin: 10px 0 2px;
    border: 1px solid var(--border);
  }
  .tgt {
    color: var(--accent2);
    word-break: break-all;
    margin-bottom: 8px;
  }
  .tgt a {
    color: inherit;
  }
</style>
