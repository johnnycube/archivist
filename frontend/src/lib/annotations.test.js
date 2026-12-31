import { describe, expect, it } from 'vitest';
import { formatNumber } from './i18n.js';
import { applyAnnotation, changed, MAX_NOTE_BYTES, noteBytes, noteProblem } from './annotations.js';

describe('noteBytes', () => {
  it('counts UTF-8 bytes of the trimmed note', () => {
    expect(noteBytes('')).toBe(0);
    expect(noteBytes(null)).toBe(0);
    expect(noteBytes('  abc \n')).toBe(3);
    expect(noteBytes('ä€')).toBe(5);
  });
});

describe('noteProblem', () => {
  it('accepts a note up to the limit', () => {
    expect(noteProblem('x'.repeat(MAX_NOTE_BYTES))).toBe('');
    expect(noteProblem('ä'.repeat(MAX_NOTE_BYTES / 2))).toBe('');
  });
  it('names the size of one that is too long', () => {
    expect(noteProblem('x'.repeat(MAX_NOTE_BYTES + 1))).toContain(
      `${formatNumber(4097)} of ${formatNumber(4096)} bytes`
    );
    expect(noteProblem('ä'.repeat(MAX_NOTE_BYTES / 2 + 1))).toMatch(/too long/);
  });
});

describe('changed', () => {
  it('compares the form with the event', () => {
    expect(changed({}, false, '')).toBe(false);
    expect(changed({}, false, '  ')).toBe(false);
    expect(changed({ favourite: true, note: 'a' }, true, ' a ')).toBe(false);
    expect(changed({}, true, '')).toBe(true);
    expect(changed({ favourite: true }, false, '')).toBe(true);
    expect(changed({ note: 'a' }, false, 'b')).toBe(true);
    expect(changed(null, true, 'x')).toBe(false);
  });
});

describe('applyAnnotation', () => {
  it('sets and removes the fields as the event DTO has them', () => {
    const ev = { id: '1' };
    expect(applyAnnotation(ev, { favourite: true, note: 'n' })).toEqual({
      id: '1',
      favourite: true,
      note: 'n'
    });
    expect(applyAnnotation(ev, { favourite: false, note: '' })).toEqual({ id: '1' });
    expect(applyAnnotation({ id: '2', note: 'x' }, null)).toEqual({ id: '2' });
    expect(applyAnnotation({ id: '3' }, { tags: ['a', 'b'] })).toEqual({
      id: '3',
      tags: ['a', 'b']
    });
    expect(applyAnnotation({ id: '3', tags: ['a'] }, { tags: [] })).toEqual({ id: '3' });
    expect(applyAnnotation({ id: '3', tags: ['a'] }, { tags: 'a' })).toEqual({ id: '3' });
  });
});
