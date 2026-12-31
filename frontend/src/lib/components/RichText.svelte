<script>
  // Renders a sentence with parts set apart (lib/richtext.js). Everything stays
  // plain text: no {@html}, nothing here is ever parsed as markup.
  import { richParts } from '#lib/richtext.js';

  export let text = '';
  // Where the link in the sentence leads, if it has one.
  export let href = '';
</script>

{#each richParts(text) as p}{#if p.kind === 'code'}<code>
      {p.text}
    </code>{:else if p.kind === 'strong'}<strong>{p.text}</strong>{:else if p.kind === 'em'}<em>
      {p.text}
    </em>{:else if p.kind === 'link'}<a {href}>{p.text}</a>{:else}{p.text}{/if}{/each}

<style>
  code {
    font:
      12px/1.4 ui-monospace,
      Menlo,
      monospace;
    background: var(--chip);
    border: 1px solid var(--border);
    border-radius: 5px;
    padding: 0 4px;
    overflow-wrap: anywhere;
  }
</style>
