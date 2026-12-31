// Helpers of what a user adds to an event: a favourite mark and a note
// (POST /api/events/{id}/annotation). Its tags: tags.js.
import { m } from '#lib/paraglide/messages.js';
import { formatNumber } from './i18n.js';

// The server's limit for a note, in bytes of UTF-8 (app.MaxNoteBytes).
export const MAX_NOTE_BYTES = 4096;

// noteBytes(note) is the size the server counts: the trimmed note in UTF-8.
export function noteBytes(note) {
  return new TextEncoder().encode(String(note || '').trim()).length;
}

// noteProblem(note) is what keeps a note from being saved, '' when nothing
// does.
export function noteProblem(note) {
  const n = noteBytes(note);
  return n > MAX_NOTE_BYTES
    ? m.note_too_long({ bytes: formatNumber(n), max: formatNumber(MAX_NOTE_BYTES) })
    : '';
}

// changed(event, favourite, note) says whether the form differs from what
// the event has.
export function changed(event, favourite, note) {
  return (
    !!event &&
    (!!event.favourite !== !!favourite || (event.note || '') !== String(note || '').trim())
  );
}

// applyAnnotation(event, a) puts the server's answer on the event object
// the lists hold, in the form the event DTO has (absent when empty).
export function applyAnnotation(event, a) {
  if (a && a.favourite) event.favourite = true;
  else delete event.favourite;
  if (a && a.note) event.note = a.note;
  else delete event.note;
  if (a && Array.isArray(a.tags) && a.tags.length) event.tags = a.tags;
  else delete event.tags;
  return event;
}
