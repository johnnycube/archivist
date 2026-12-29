// Tags: the labels a user puts on their events (the `tags` part of
// POST /api/events/{id}/annotation, GET /api/tags, the `tag` filter).
// The rules mirror the server's (app.NormalizeTags), which decides.

export const MAX_TAG_BYTES = 64;
export const MAX_TAGS = 20;

// normalizeTag(text) is the form a tag is stored and compared in: trimmed,
// lower case, inner white space as one space.
export function normalizeTag(text) {
  return String(text ?? '')
    .split(/\s+/)
    .filter(Boolean)
    .join(' ')
    .toLowerCase();
}

// tagProblem(tag, tags) is what keeps a tag from being added to an event
// that has `tags`; '' when nothing does. A tag the event has already is no
// problem: adding it changes nothing.
export function tagProblem(tag, tags = []) {
  const t = normalizeTag(tag);
  if (!t) return 'A tag needs at least one character.';
  if (t.includes(',')) return 'A tag cannot contain a comma.';
  // eslint-disable-next-line no-control-regex
  if (/[\u0000-\u001f\u007f-\u009f]/.test(t)) return 'A tag cannot contain control characters.';
  const bytes = new TextEncoder().encode(t).length;
  if (bytes > MAX_TAG_BYTES)
    return `A tag is at most ${MAX_TAG_BYTES} bytes; this one has ${bytes}.`;
  if (!tags.includes(t) && tags.length >= MAX_TAGS) return `An event has at most ${MAX_TAGS} tags.`;
  return '';
}

// withTag(tags, tag) and withoutTag(tags, tag) are the sets after adding or
// removing a tag: new sorted arrays, as the server answers them.
export function withTag(tags, tag) {
  const t = normalizeTag(tag);
  const set = new Set(tags || []);
  if (t) set.add(t);
  return [...set].sort();
}
export function withoutTag(tags, tag) {
  const t = normalizeTag(tag);
  return (tags || []).filter((x) => x !== t);
}

// tagsParam(value) reads the `tag` filter of an address: the normalized
// tags that the server would accept, as a Set.
export function tagsParam(value) {
  const out = new Set();
  for (const part of String(value ?? '').split(',')) {
    const t = normalizeTag(part);
    if (t && !tagProblem(t)) out.add(t);
  }
  return out;
}

// tagChoices(tags, selected) is what the sidebar offers: the account's tags
// ([{tag, events}]), and every selected tag even when no event has it (any
// more), so that a filter can always be seen and taken off.
export function tagChoices(tags, selected = new Set()) {
  const list = Array.isArray(tags) ? tags.filter((t) => t && t.tag) : [];
  const known = new Set(list.map((t) => t.tag));
  const out = list.slice();
  for (const tag of selected) if (!known.has(tag)) out.push({ tag, events: 0 });
  return out;
}
