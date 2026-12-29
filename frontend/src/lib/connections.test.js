import { describe, expect, it } from 'vitest';
import { connectionChoices, connectionName, knownConnections } from './connections.js';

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
