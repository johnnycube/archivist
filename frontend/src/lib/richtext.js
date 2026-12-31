// A sentence with something set apart in it, as one text that a translator can
// reorder: `code`, **strong**, *stressed* and [the words of a link]. Where the
// link leads is up to the page. RichText.svelte renders the parts as text;
// nothing is ever parsed as HTML.
const MARKS = /`([^`]+)`|\*\*(.+?)\*\*|\*(.+?)\*|\[(.+?)\]/g;
const KINDS = ['code', 'strong', 'em', 'link'];

export function richParts(value) {
  const text = String(value ?? '');
  const parts = [];
  let end = 0;
  for (const found of text.matchAll(MARKS)) {
    if (found.index > end) parts.push({ kind: 'text', text: text.slice(end, found.index) });
    const i = found.slice(1).findIndex((t) => t !== undefined);
    parts.push({ kind: KINDS[i], text: found[i + 1] });
    end = found.index + found[0].length;
  }
  if (end < text.length) parts.push({ kind: 'text', text: text.slice(end) });
  return parts;
}
