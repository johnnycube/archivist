import { describe, expect, it } from 'vitest';
import {
  MAX_LABEL_BYTES,
  connectionChoices,
  connectionName,
  knownConnections,
  labelChanged,
  labelProblem,
  renameError
} from './connections.js';

const list = [
  { id: 'a', source: 'reddit', label: 'main', events: 3 },
  { id: 'b', source: 'reddit', label: 'alt', events: 1 },
  { id: 'c', source: 'spotify', label: 'default', events: 9 }
];

describe('connectionChoices', () => {
  it('offers the connections of sources that have several', () => {
    expect(connectionChoices(list).map((c) => c.id)).toEqual(['a', 'b']);
    expect(connectionChoices([list[0], list[2]])).toEqual([]);
  });

  it('always offers a selected connection', () => {
    expect(connectionChoices([list[0], list[2]], new Set(['c'])).map((c) => c.id)).toEqual(['c']);
  });

  it('shows a selected connection that the list does not hold', () => {
    const got = connectionChoices([], new Set(['x']));
    expect(got).toEqual([{ id: 'x', source: '', label: '', unknown: true }]);
    expect(connectionName(got[0])).toBe('unknown connection');
  });

  it('survives input that is not a list of connections', () => {
    expect(connectionChoices(undefined)).toEqual([]);
    expect(connectionChoices([null, {}, list[0], list[1]]).map((c) => c.id)).toEqual(['a', 'b']);
  });
});

describe('connectionName', () => {
  it('is the label, and "default" for the unnamed one', () => {
    expect(connectionName(list[0])).toBe('main');
    expect(connectionName({ label: ' work ' })).toBe('work');
    expect(connectionName({ label: '' })).toBe('default');
    expect(connectionName({ label: 'default' })).toBe('default');
    expect(connectionName(null)).toBe('default');
  });
});

describe('knownConnections', () => {
  it('drops ids that are not connections of this account', () => {
    expect([...knownConnections(new Set(['a', 'zzz']), list)]).toEqual(['a']);
    expect(knownConnections(new Set(['a']), undefined).size).toBe(0);
    expect(knownConnections(new Set(), list).size).toBe(0);
  });
});

describe('labelProblem', () => {
  it('lets a label through that the server takes', () => {
    expect(labelProblem('work', list[0], list)).toBe('');
    expect(labelProblem('  Büro 2024 ', list[0], list)).toBe('');
    expect(labelProblem('a'.repeat(MAX_LABEL_BYTES), list[0], list)).toBe('');
    // Its own label, and the label of another source's connection.
    expect(labelProblem('main', list[0], list)).toBe('');
    expect(labelProblem('default', list[0], list)).toBe('');
  });

  it('names what the server would refuse', () => {
    expect(labelProblem('', list[0], list)).toMatch(/empty/);
    expect(labelProblem('   ', list[0], list)).toMatch(/empty/);
    expect(labelProblem(null, list[0], list)).toMatch(/empty/);
    expect(labelProblem('a'.repeat(201), list[0], list)).toMatch(/201 of 200 bytes/);
    expect(labelProblem('ü'.repeat(101), list[0], list)).toMatch(/202 of 200 bytes/);
    expect(labelProblem('a\nb', list[0], list)).toMatch(/control/);
    expect(labelProblem('a\u0085b', list[0], list)).toMatch(/control/);
    expect(labelProblem('a\u200bb', list[0], list)).toMatch(/invisible/);
    expect(labelProblem('a\u2028b', list[0], list)).toMatch(/invisible/);
    expect(labelProblem(' alt ', list[0], list)).toMatch(/Another connection/);
  });

  it('does without a list', () => {
    expect(labelProblem('alt', list[0], undefined)).toBe('');
    expect(labelProblem('alt', null, list)).toBe('');
  });
});

describe('labelChanged', () => {
  it('compares the trimmed label', () => {
    expect(labelChanged(' main ', list[0])).toBe(false);
    expect(labelChanged('Main', list[0])).toBe(true);
    expect(labelChanged('x', null)).toBe(false);
  });
});

describe('renameError', () => {
  it('says what was refused', () => {
    expect(renameError({ code: 'label_taken', message: 'x' })).toMatch(/Another connection/);
    expect(renameError(new Error('an import of this connection is queued or running'))).toMatch(
      /queued/
    );
    expect(renameError(null)).toBe('The connection could not be renamed.');
  });
});
