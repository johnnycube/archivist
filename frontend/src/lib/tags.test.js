import { describe, expect, it } from 'vitest';
import {
  MAX_FILTER_TAGS,
  MAX_TAGS,
  MAX_TAG_BYTES,
  normalizeTag,
  tagChoices,
  tagProblem,
  tagsParam,
  withTag,
  withoutTag
} from './tags.js';

describe('normalizeTag', () => {
  it('trims, lower-cases and joins white space', () => {
    expect(normalizeTag('  To   READ\n ')).toBe('to read');
    expect(normalizeTag('Ärger')).toBe('ärger');
    expect(normalizeTag('')).toBe('');
    expect(normalizeTag(null)).toBe('');
    expect(normalizeTag(undefined)).toBe('');
  });
});

describe('tagProblem', () => {
  it('accepts what the server accepts', () => {
    for (const t of [
      'holiday',
      'to read',
      '旅行',
      'c++',
      '👨\u200d👩\u200d👧',
      'می\u200cخواهم',
      '🏴\u{e0067}\u{e0062}\u{e0065}\u{e006e}\u{e0067}\u{e007f}',
      'a'.repeat(MAX_TAG_BYTES)
    ])
      expect(tagProblem(t)).toBe('');
  });
  it('names what is wrong', () => {
    expect(tagProblem('   ')).toMatch(/at least one/);
    expect(tagProblem('a,b')).toMatch(/comma/);
    expect(tagProblem('a\u0007b')).toMatch(/control/);
    expect(tagProblem('a\u200bb')).toMatch(/invisible/);
    expect(tagProblem('co\u00adop')).toMatch(/invisible/);
    expect(tagProblem('x\u202ey')).toMatch(/invisible/);
    expect(tagProblem('a'.repeat(MAX_TAG_BYTES + 1))).toMatch(/at most 64 bytes; this one has 65/);
    expect(tagProblem('ä'.repeat(33))).toMatch(/66/);
  });
  it('counts the tags of the event, but not one it has', () => {
    const full = Array.from({ length: MAX_TAGS }, (_, i) => 't' + i);
    expect(tagProblem('one more', full)).toMatch(/at most 20/);
    expect(tagProblem('T0', full)).toBe('');
    expect(tagProblem('one more', full.slice(1))).toBe('');
  });
});

describe('withTag and withoutTag', () => {
  it('add once, as typed but for white space, without changing the input', () => {
    const tags = ['travel', 'books'];
    expect(withTag(tags, '  Fine   Art ')).toEqual(['travel', 'books', 'Fine Art']);
    expect(withTag(tags, 'BOOKS')).toEqual(['travel', 'books']);
    expect(withTag(undefined, 'x')).toEqual(['x']);
    expect(withTag(tags, '  ')).toEqual(['travel', 'books']);
    expect(tags).toEqual(['travel', 'books']);
  });
  it('remove a tag as it is stored', () => {
    expect(withoutTag(['books', 'travel'], 'books')).toEqual(['travel']);
    expect(withoutTag(['\ufeffwork', 'work'], '\ufeffwork')).toEqual(['work']);
    expect(withoutTag(['books'], 'nope')).toEqual(['books']);
    expect(withoutTag(undefined, 'x')).toEqual([]);
  });
});

describe('tagsParam', () => {
  it('reads a list and drops what the server would refuse', () => {
    expect([...tagsParam('Holiday, to  read,,holiday')]).toEqual(['holiday', 'to read']);
    expect([...tagsParam('ok,' + 'a'.repeat(65) + ',a\u0007b')]).toEqual(['ok']);
    expect(tagsParam('').size).toBe(0);
    expect(tagsParam(null).size).toBe(0);
    const many = Array.from({ length: MAX_FILTER_TAGS + 5 }, (_, i) => 't' + i).join(',');
    expect(tagsParam(many).size).toBe(MAX_FILTER_TAGS);
  });
});

describe('tagChoices', () => {
  it('offers the known tags and every selected one', () => {
    const tags = [
      { tag: 'books', events: 3 },
      { tag: 'travel', events: 1 }
    ];
    expect(tagChoices(tags)).toEqual(tags);
    expect(tagChoices(tags, new Set(['travel', 'gone']))).toEqual([
      ...tags,
      { tag: 'gone', events: 0 }
    ]);
    expect(tagChoices(null, new Set(['x']))).toEqual([{ tag: 'x', events: 0 }]);
    expect(tagChoices([null, { events: 2 }, { tag: 'a', events: 1 }])).toEqual([
      { tag: 'a', events: 1 }
    ]);
  });
});
